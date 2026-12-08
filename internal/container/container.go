package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jonboulle/clockwork"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"github.com/freyliee/template/internal/config"
	"github.com/freyliee/template/internal/domain/trip"
	"github.com/freyliee/template/internal/gateway/push"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	grpctrip "github.com/freyliee/template/internal/grpc/trip"
	"github.com/freyliee/template/internal/http/health"
	"github.com/freyliee/template/internal/http/middleware"
	"github.com/freyliee/template/internal/http/respond"
	createhandler "github.com/freyliee/template/internal/http/trip/create"
	finishhandler "github.com/freyliee/template/internal/http/trip/finish"
	gethandler "github.com/freyliee/template/internal/http/trip/get"
	listpositionshandler "github.com/freyliee/template/internal/http/trip/listpositions"
	savepositionhandler "github.com/freyliee/template/internal/http/trip/saveposition"
	"github.com/freyliee/template/internal/infra/clock"
	"github.com/freyliee/template/internal/infra/kafka"
	"github.com/freyliee/template/internal/infra/postgres"
	"github.com/freyliee/template/internal/infra/postgres/transaction"
	"github.com/freyliee/template/internal/infra/telemetry"
	repository "github.com/freyliee/template/internal/repository/trip"
	createcase "github.com/freyliee/template/internal/usecase/trip/create"
	finishcase "github.com/freyliee/template/internal/usecase/trip/finish"
	getcase "github.com/freyliee/template/internal/usecase/trip/get"
	listpositionscase "github.com/freyliee/template/internal/usecase/trip/listpositions"
	savepositioncase "github.com/freyliee/template/internal/usecase/trip/saveposition"
	positionworker "github.com/freyliee/template/internal/worker/positions"
)

type App struct {
	Server     *http.Server
	GRPC       *grpc.Server
	GRPCHealth *grpchealth.Server
	Logger     *slog.Logger

	pool            *pgxpool.Pool
	telemetry       *telemetry.Telemetry
	active          metric.Registration
	positions       *positionworker.Pool
	closePush       func() error
	producer        *kgo.Client
	consumerClient  *kgo.Client
	consumer        *kafka.Consumer
	stopConsumer    context.CancelFunc
	consumerDone    chan struct{}
	positionMetrics metric.Registration
	started         bool
}

func New(ctx context.Context, cfg config.Config) (*App, error) {
	var level slog.Level

	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, fmt.Errorf("log level: %w", err)
	}

	logger := telemetry.NewLogger(os.Stdout, level)
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { logger.WarnContext(ctx, "telemetry export failed", "error", err) }))

	tel, err := telemetry.New(ctx, cfg)
	if err != nil {
		return nil, err
	}

	app := &App{Logger: logger, telemetry: tel}
	ready := false

	defer func() {
		if !ready {
			if err := app.Close(ctx); err != nil {
				logger.ErrorContext(ctx, "initialization cleanup failed", "error", err)
			}
		}
	}()

	tracer, err := postgres.NewTracer(tel.Traces, tel.Metrics)
	if err != nil {
		return nil, err
	}

	connectCtx, cancel := context.WithTimeout(ctx, cfg.DatabaseConnectTimeout)

	pool, err := postgres.NewPool(connectCtx, cfg, tracer)
	cancel()

	if err != nil {
		return nil, err
	}

	app.pool = pool

	repo := repository.NewTripRepository(pool)
	tx := transaction.NewTxManager(pool, cfg.DatabaseQueryTimeout, logger)

	business, err := telemetry.NewBusiness(tel.Metrics)
	if err != nil {
		return nil, err
	}

	meter := tel.Metrics.Meter("tripgo.business")

	gauge, err := meter.Int64ObservableGauge("tripgo.trips.active")
	if err != nil {
		return nil, fmt.Errorf("active trips gauge: %w", err)
	}

	app.active, err = meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		queryCtx, cancel := context.WithTimeout(ctx, cfg.DatabaseQueryTimeout)
		defer cancel()

		count, err := repo.CountActive(queryCtx)
		if err != nil {
			return err
		}

		observer.ObserveInt64(gauge, count)

		return nil
	}, gauge)
	if err != nil {
		return nil, fmt.Errorf("active trips callback: %w", err)
	}

	positionMetrics, err := telemetry.NewPositions(tel.Metrics)
	if err != nil {
		return nil, err
	}

	var gateway interface {
		RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
	}
	if cfg.PushGRPCAddr != "" {
		client, err := push.NewGRPC(cfg.PushGRPCAddr, cfg.PushRequestTimeout, tel)
		if err != nil {
			return nil, err
		}
		gateway, app.closePush = client, client.Close
	} else {
		client := push.New(cfg.PushHTTPURL, cfg.PushRequestTimeout, tel.Traces.Tracer("tripgo.push"), tel.Propagator)
		gateway = client
		app.closePush = func() error { client.Close(); return nil }
	}
	app.positions = positionworker.New(
		positionworker.Config{
			Interval:       cfg.PositionCheckInterval,
			StaleAfter:     cfg.PositionStaleAfter,
			Workers:        cfg.PositionWorkers,
			QueueSize:      cfg.PositionQueueSize,
			RequestTimeout: cfg.PushRequestTimeout,
			QueryTimeout:   cfg.DatabaseQueryTimeout,
		},
		repo,
		gateway,
		clockwork.NewRealClock(),
		positionMetrics,
		logger,
		tel.Traces.Tracer("tripgo.positions"),
	)
	app.positionMetrics, err = positionMetrics.ObservePool(app.positions.Snapshot)
	if err != nil {
		return nil, err
	}

	clock := clock.Clock{}
	saveCase := savepositioncase.New(repo, tx, clock, app.positions, positionMetrics)
	listCase := listpositionscase.New(repo)
	createCase := createcase.New(repo, tx, clock, business, logger)
	getCase := getcase.New(repo)
	finishCase := finishcase.New(repo, tx, clock, business, logger)

	publisher, err := app.messaging(cfg, func(ctx context.Context, data trip.Data, id uuid.UUID) (bool, error) {
		return createCase.ExecuteCommand(ctx, data, id, repo)
	})
	if err != nil {
		return nil, err
	}

	finishTrip := finishWithEvents{execute: finishCase.Execute, publish: func(ctx context.Context, entity trip.Trip) {
		publisher.TripCompleted(ctx, entity, cfg.TripEventsTopic, logger)
	}}

	rpc, err := tel.RPC(logger)
	if err != nil {
		return nil, err
	}
	app.GRPC = grpc.NewServer(grpc.UnaryInterceptor(rpc.Unary(cfg.DatabaseQueryTimeout)))
	tripv1.RegisterTripServiceServer(app.GRPC, &grpctrip.Server{
		CreateTripUsecase: createCase.Execute, GetTripUsecase: getCase.Execute, FinishTripUsecase: finishTrip.Execute,
		AddPositionUsecase: saveCase.Execute, ListPositionsUsecase: listCase.Execute,
	})
	app.GRPCHealth = grpchealth.NewServer()
	app.GRPCHealth.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(app.GRPC, app.GRPCHealth)
	reflection.Register(app.GRPC)

	saveposition := savepositionhandler.New(saveCase, logger)
	listpositions := listpositionshandler.New(listCase, logger)
	create := createhandler.New(createCase, logger)
	get := gethandler.New(getCase, logger)
	finish := finishhandler.New(finishTrip, logger)
	health := health.New(pool, cfg.DatabaseQueryTimeout, logger)

	router := chi.NewRouter()
	router.Get("/health", health.Health)
	router.Get("/ready", health.Ready)
	router.Post("/api/v1/trips", create.ServeHTTP)
	router.Get("/api/v1/trips/{tripId}", get.ServeHTTP)
	router.Post("/api/v1/trips/{tripId}/finish", finish.ServeHTTP)
	router.Post("/api/v1/trips/{tripId}/positions", saveposition.ServeHTTP)
	router.Get("/api/v1/trips/{tripId}/positions", listpositions.ServeHTTP)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, r, logger, http.StatusNotFound, "application/problem+json", map[string]any{"type": "about:blank", "title": "Not Found", "status": http.StatusNotFound, "code": "not_found"})
	})

	mw, err := middleware.New(logger, tel.Metrics, tel.Traces, tel.Propagator, cfg.DatabaseQueryTimeout)
	if err != nil {
		return nil, err
	}

	app.Server = &http.Server{Addr: cfg.HTTPAddr, Handler: mw.Wrap(router), ReadTimeout: cfg.HTTPReadTimeout, ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout, WriteTimeout: cfg.HTTPWriteTimeout, IdleTimeout: cfg.HTTPIdleTimeout}
	ready = true

	return app, nil
}

func (a *App) Start(ctx context.Context) {
	a.positions.Start(ctx)
	consumerCtx, cancel := context.WithCancel(ctx)
	a.stopConsumer = cancel
	a.consumerDone = make(chan struct{})
	go func() {
		defer close(a.consumerDone)
		a.consumer.Run(consumerCtx)
	}()
	a.started = true
}

func (a *App) Close(ctx context.Context) error {
	var result error

	if a.started {
		a.stopConsumer()
		select {
		case <-a.consumerDone:
		case <-ctx.Done():
			return ctx.Err()
		}
		result = errors.Join(result, a.positions.Stop(ctx))
	}

	if a.positionMetrics != nil {
		result = errors.Join(result, a.positionMetrics.Unregister())
	}

	if a.closePush != nil {
		result = errors.Join(result, a.closePush())
	}

	if a.consumer != nil {
		result = errors.Join(result, a.consumer.Close())
	} else if a.consumerClient != nil {
		a.consumerClient.Close()
	}

	if a.active != nil {
		result = errors.Join(result, a.active.Unregister())
	}

	if a.telemetry != nil {
		if err := a.telemetry.Shutdown(ctx); err != nil {
			a.Logger.WarnContext(ctx, "telemetry shutdown failed", "error", err)
		}
	}

	if a.producer != nil {
		a.producer.Close()
	}

	if a.pool != nil {
		a.pool.Close()
	}

	return result
}

type finishWithEvents struct {
	execute func(context.Context, uuid.UUID) (trip.Trip, error)
	publish func(context.Context, trip.Trip)
}

func (f finishWithEvents) Execute(ctx context.Context, id uuid.UUID) (trip.Trip, error) {
	entity, err := f.execute(ctx, id)
	if err == nil {
		f.publish(ctx, entity)
	}

	return entity, err
}

func (a *App) messaging(cfg config.Config, execute kafka.ExecuteCommand) (*kafka.Publisher, error) {
	var err error
	a.producer, err = kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.RequestTimeoutOverhead(cfg.BrokerTimeout),
		kgo.ProduceRequestTimeout(cfg.BrokerTimeout),
		kgo.RecordDeliveryTimeout(max(cfg.BrokerTimeout, time.Second)),
	)
	if err != nil {
		return nil, fmt.Errorf("create Kafka producer: %w", err)
	}

	publisher, err := kafka.NewPublisher(a.producer, a.telemetry, cfg.BrokerTimeout)
	if err != nil {
		return nil, err
	}

	a.consumerClient, err = kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.RequestTimeoutOverhead(cfg.BrokerTimeout),
		kgo.ConsumerGroup(cfg.ConsumerGroup),
		kgo.ConsumeTopics(cfg.TripCommandsTopic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	)
	if err != nil {
		return nil, fmt.Errorf("create Kafka consumer: %w", err)
	}
	a.consumer, err = kafka.NewConsumer(a.consumerClient, publisher, execute, a.Logger, cfg.ConsumerGroup, cfg.TripCommandsTopic, cfg.TripCommandsDLQTopic)
	if err != nil {
		return nil, err
	}

	return publisher, nil
}
