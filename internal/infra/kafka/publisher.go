package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/freyliee/template/internal/domain/trip"
	"github.com/freyliee/template/internal/infra/telemetry"
)

const completedType = "trip.completed"

type Publisher struct {
	client   *kgo.Client
	tel      *telemetry.Telemetry
	timeout  time.Duration
	duration metric.Float64Histogram
	events   metric.Int64Counter
}

func NewPublisher(client *kgo.Client, tel *telemetry.Telemetry, timeout time.Duration) (*Publisher, error) {
	meter := tel.Metrics.Meter("tripgo.messaging")
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	events, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}

	return &Publisher{client: client, tel: tel, timeout: timeout, duration: duration, events: events}, nil
}

func (p *Publisher) Publish(ctx context.Context, record *kgo.Record) error {
	destination := attribute.String("messaging.destination.name", record.Topic)

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	started := time.Now()
	err := p.client.ProduceSync(ctx, record).FirstErr()
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(destination))
	return err
}

type completedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func completedRecord(topic string, entity trip.Trip, now time.Time) (*kgo.Record, error) {
	if entity.FinishedAt == nil {
		return nil, fmt.Errorf("completed trip has no finish time")
	}
	event := completedEvent{
		EventID: uuid.New(), EventType: completedType,
		TripID: entity.ID, UserID: entity.UserID, DriverID: entity.DriverID, Price: entity.Price,
		StartedAt: entity.StartedAt.UTC(), FinishedAt: entity.FinishedAt.UTC(), OccurredAt: now.UTC(),
	}
	body, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}

	return &kgo.Record{Topic: topic, Key: []byte(entity.ID.String()), Value: body, Headers: []kgo.RecordHeader{
		{Key: "event_type", Value: []byte(completedType)},
		{Key: "event_id", Value: []byte(event.EventID.String())},
		{Key: "content-type", Value: []byte("application/json")},
	}}, nil
}

func (p *Publisher) TripCompleted(ctx context.Context, entity trip.Trip, topic string, logger *slog.Logger) {
	ctx = context.WithoutCancel(ctx)
	record, err := completedRecord(topic, entity, time.Now())
	if err == nil {
		err = p.Publish(ctx, record)
	}

	result := "ok"
	if err != nil {
		result = "error"
		logger.ErrorContext(ctx, "trip completion event failed", "trip_id", entity.ID, "error", err)
	}
	p.events.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", completedType), attribute.String("result", result)))
}
