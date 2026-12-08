package convert

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
)

func TestTimeConversion(t *testing.T) {
	zero := time.Time{}
	if got := Trip(trip.Trip{FinishedAt: &zero}); got.StartedAt != nil || got.FinishedAt != nil || got.LastPositionAt != nil {
		t.Fatalf("zero time must be absent: %v", got)
	}
	if got := Position(trip.Position{}); got.RecordedAt != nil {
		t.Fatal(got)
	}
	now := time.Now().UTC()
	for _, value := range []*timestamppb.Timestamp{nil, timestamppb.New(zero), timestamppb.New(now)} {
		got, err := Time(value, "time")
		if err != nil {
			t.Fatal(err)
		}
		want := zero
		if value != nil {
			want = value.AsTime()
		}
		if !got.Equal(want) {
			t.Fatalf("time %v, want %v", got, want)
		}
	}
	if _, err := Time(&timestamppb.Timestamp{Nanos: -1}, "time"); err == nil {
		t.Fatal("accepted invalid timestamp")
	}
	if _, err := Coordinates(nil, "point"); err == nil {
		t.Fatal("accepted missing point")
	}

	point, err := Coordinates(&tripv1.Coordinates{Latitude: 30, Longitude: -20}, "point")
	if err != nil {
		t.Fatal(err)
	}
	wire := Trip(trip.Trip{Data: trip.Data{StartPoint: point, Price: 125}, Status: trip.StatusCompleted, StartedAt: now, FinishedAt: &now})
	if !wire.GetStartedAt().AsTime().Equal(now) || !wire.GetFinishedAt().AsTime().Equal(now) ||
		wire.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED || wire.GetPrice() != 125 ||
		wire.GetStartPoint().GetLatitude() != 30 || wire.GetStartPoint().GetLongitude() != -20 {
		t.Fatal(wire)
	}
}
