package convert

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
)

func Error(err error) error {
	var validation *trip.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, trip.ErrTripNotFound.Error())
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, trip.ErrTripCompleted.Error())
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, trip.ErrDriverBusy.Error())
	default:
		return status.Error(codes.Internal, "internal error")
	}
}

func ID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &trip.ValidationError{Field: field, Message: "must be a non-zero UUID"}
	}

	return id, nil
}

func Coordinates(point *tripv1.Coordinates, field string) (trip.Coordinates, error) {
	if point == nil {
		return trip.Coordinates{}, &trip.ValidationError{Field: field, Message: "is required"}
	}

	return trip.Coordinates{Latitude: point.GetLatitude(), Longitude: point.GetLongitude()}, nil
}

func Time(value *timestamppb.Timestamp, field string) (time.Time, error) {
	if value == nil {
		return time.Time{}, nil
	}
	if err := value.CheckValid(); err != nil {
		return time.Time{}, &trip.ValidationError{Field: field, Message: "is not a valid timestamp"}
	}

	return value.AsTime(), nil
}

func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}

	return timestamppb.New(value)
}

func optionalTimestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}

	return timestamp(*value)
}

func point(value trip.Coordinates) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}
}

func Trip(value trip.Trip) *tripv1.Trip {
	state := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case trip.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}

	return &tripv1.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		StartPoint: point(value.StartPoint), EndPoint: point(value.EndPoint), Price: value.Price,
		Status: state, StartedAt: timestamp(value.StartedAt), FinishedAt: optionalTimestamp(value.FinishedAt),
		LastPositionAt: optionalTimestamp(value.LastPositionAt),
	}
}

func Position(value trip.Position) *tripv1.Position {
	return &tripv1.Position{
		Id: value.ID, TripId: value.TripID.String(), Coordinates: point(value.Coordinates),
		RecordedAt: timestamp(value.RecordedAt),
	}
}
