package kafka

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
)

func TestCompletedRecord(t *testing.T) {
	now := time.Now().UTC()
	entity := trip.Trip{
		ID: uuid.New(), Data: trip.Data{UserID: uuid.New(), DriverID: uuid.New(), Price: 250},
		StartedAt: now.Add(-time.Hour), FinishedAt: &now,
	}
	record, err := completedRecord("trip.events.v1", entity, now)
	if err != nil {
		t.Fatal(err)
	}
	var event completedEvent
	if err := json.Unmarshal(record.Value, &event); err != nil {
		t.Fatal(err)
	}
	if record.Topic != "trip.events.v1" || string(record.Key) != entity.ID.String() || event.EventID == uuid.Nil ||
		event.EventType != completedType || event.TripID != entity.ID || event.UserID != entity.UserID ||
		event.DriverID != entity.DriverID || event.Price != entity.Price || !event.StartedAt.Equal(entity.StartedAt) ||
		!event.FinishedAt.Equal(now) || !event.OccurredAt.Equal(now) {
		t.Fatalf("invalid record: %s", record.Value)
	}
	carrier := headers{record}
	for key, want := range map[string]string{"event_id": event.EventID.String(), "event_type": completedType, "content-type": "application/json"} {
		if got := carrier.Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}
