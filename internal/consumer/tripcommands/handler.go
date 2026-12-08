package tripcommands

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
)

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (p *point) coordinates() (trip.Coordinates, bool) {
	if p == nil || p.Latitude == nil || p.Longitude == nil {
		return trip.Coordinates{}, false
	}

	return trip.Coordinates{Latitude: *p.Latitude, Longitude: *p.Longitude}, true
}

func Decode(body []byte) (uuid.UUID, trip.Data, error) {
	var message struct {
		CommandID  uuid.UUID `json:"command_id"`
		UserID     uuid.UUID `json:"user_id"`
		DriverID   uuid.UUID `json:"driver_id"`
		StartPoint *point    `json:"start_point"`
		EndPoint   *point    `json:"end_point"`
		Price      *int64    `json:"price"`
		IssuedAt   time.Time `json:"issued_at"`
	}

	if err := json.Unmarshal(body, &message); err != nil {
		return uuid.Nil, trip.Data{}, fmt.Errorf("decode create trip command: %w", err)
	}

	start, hasStart := message.StartPoint.coordinates()
	end, hasEnd := message.EndPoint.coordinates()
	if message.CommandID == uuid.Nil || message.IssuedAt.IsZero() || message.Price == nil || !hasStart || !hasEnd {
		return uuid.Nil, trip.Data{}, fmt.Errorf("command_id, issued_at, price and both complete points are required")
	}

	return message.CommandID, trip.Data{
		UserID: message.UserID, DriverID: message.DriverID, StartPoint: start, EndPoint: end, Price: *message.Price,
	}, nil
}
