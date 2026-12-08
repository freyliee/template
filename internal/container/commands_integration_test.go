//go:build integration

package container

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/freyliee/template/internal/config"
	"github.com/freyliee/template/internal/gateway/push"
)

func TestKafkaCommands(t *testing.T) {
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}

	name := "tripgo-test-" + uuid.NewString()
	cfg.TripCommandsTopic, cfg.TripCommandsDLQTopic, cfg.ConsumerGroup = name, name+"-dlq", name
	cfg.TripEventsTopic = name + "-events"
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	broker, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...))
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	admin := kadm.NewClient(broker)
	for _, topic := range []string{cfg.TripCommandsTopic, cfg.TripCommandsDLQTopic, cfg.TripEventsTopic} {
		if _, err := admin.CreateTopic(ctx, 1, 1, nil, topic); err != nil {
			t.Fatal(err)
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := admin.DeleteTopic(cleanup, topic); err != nil {
				t.Error(err)
			}
		}()
	}

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	user := uuid.New()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE user_id = $1", user); err != nil {
			t.Error(err)
		}
	}()

	app, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	app.Start(ctx)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.Close(cleanup); err != nil {
			t.Error(err)
		}
	}()

	driver := uuid.New()
	id := uuid.New()
	first := commandRecord(t, name, id, user, driver)
	duplicate := &kgo.Record{Topic: name, Key: first.Key, Value: first.Value}
	invalid := &kgo.Record{Topic: name, Key: first.Key, Value: []byte("{broken")}
	after := commandRecord(t, name, uuid.New(), user, uuid.New())
	if err := broker.ProduceSync(ctx, first, duplicate, invalid, after).FirstErr(); err != nil {
		t.Fatal(err)
	}
	waitOffset(t, ctx, admin, name, after.Offset+1)

	var trips, processed int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE user_id = $1", user).Scan(&trips); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands p JOIN trips t ON p.trip_id = t.id WHERE t.user_id = $1", user).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if trips != 2 || processed != 2 {
		t.Fatalf("trips = %d, processed commands = %d", trips, processed)
	}

	checkDLQ(t, ctx, admin, cfg, invalid)

	var tripID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT trip_id FROM processed_commands WHERE command_id = $1", id).Scan(&tripID); err != nil {
		t.Fatal(err)
	}
	checkCompletionEvent(t, ctx, app, cfg, tripID)

	gateway, err := push.NewGRPC(cfg.PushGRPCAddr, cfg.PushRequestTimeout, app.telemetry)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := gateway.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := gateway.RequestPosition(ctx, uuid.New(), driver); err != nil {
		t.Fatal(err)
	}
}

func commandRecord(t *testing.T, topic string, id, user, driver uuid.UUID) *kgo.Record {
	t.Helper()
	point := map[string]float64{"latitude": 59.9, "longitude": 30.3}
	value, err := json.Marshal(map[string]any{
		"command_id": id, "user_id": user, "driver_id": driver, "price": 100,
		"issued_at": time.Now().UTC(), "start_point": point, "end_point": point,
	})
	if err != nil {
		t.Fatal(err)
	}

	return &kgo.Record{Topic: topic, Key: []byte(driver.String()), Value: value}
}

func waitOffset(t *testing.T, ctx context.Context, admin *kadm.Client, name string, want int64) {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	for {
		offsets, err := admin.FetchOffsets(ctx, name)
		if err == nil {
			if got, ok := offsets.Lookup(name, 0); ok && got.At == want {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("consumer did not commit offset %d: %v", want, ctx.Err())
		case <-tick.C:
		}
	}
}

func checkDLQ(t *testing.T, ctx context.Context, admin *kadm.Client, cfg config.Config, invalid *kgo.Record) {
	t.Helper()
	ends, err := admin.ListEndOffsets(ctx, cfg.TripCommandsDLQTopic)
	if err != nil {
		t.Fatal(err)
	}
	end, ok := ends.Lookup(cfg.TripCommandsDLQTopic, 0)
	if !ok || end.Err != nil || end.Offset != 1 {
		t.Fatalf("expected exactly one DLQ record: %+v", end)
	}

	reader, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ConsumeTopics(cfg.TripCommandsDLQTopic))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	fetch := reader.PollRecords(ctx, 1)
	if err := fetch.Err(); err != nil {
		t.Fatal(err)
	}
	record := fetch.Records()[0]
	if string(record.Value) != string(invalid.Value) || string(record.Key) != string(invalid.Key) {
		t.Fatalf("DLQ did not preserve original record: %q, %q", record.Key, record.Value)
	}

	headers := make(map[string]string)
	for _, h := range record.Headers {
		headers[h.Key] = string(h.Value)
	}
	for key, want := range map[string]string{
		"dlq.reason": "invalid_command", "dlq.original_topic": cfg.TripCommandsTopic,
		"dlq.original_partition": "0", "dlq.original_offset": strconv.FormatInt(invalid.Offset, 10),
	} {
		if headers[key] != want {
			t.Fatalf("%s = %q, want %q", key, headers[key], want)
		}
	}
	if !strings.Contains(headers["dlq.error"], "decode create trip command") {
		t.Fatal(headers)
	}
	if _, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"]); err != nil {
		t.Fatal(err)
	}
}

func checkCompletionEvent(t *testing.T, ctx context.Context, app *App, cfg config.Config, id uuid.UUID) {
	t.Helper()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/trips/"+id.String()+"/finish", nil)
	response := httptest.NewRecorder()
	app.Server.Handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("finish returned %d: %s", response.Code, response.Body)
	}

	reader, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ConsumeTopics(cfg.TripEventsTopic))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	fetch := reader.PollRecords(ctx, 1)
	if err := fetch.Err(); err != nil {
		t.Fatal(err)
	}
	record := fetch.Records()[0]
	var event struct {
		TripID uuid.UUID `json:"trip_id"`
		Type   string    `json:"event_type"`
	}
	if err := json.Unmarshal(record.Value, &event); err != nil {
		t.Fatal(err)
	}
	if string(record.Key) != id.String() || event.TripID != id || event.Type != "trip.completed" {
		t.Fatal(string(record.Value))
	}
}
