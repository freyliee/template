package addposition

import (
	"context"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/convert"
)

type Execute func(context.Context, uuid.UUID, trip.PositionData) (trip.Position, error)

func Handle(ctx context.Context, req *tripv1.AddPositionRequest, execute Execute) (*tripv1.Position, error) {
	id, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	point, err := convert.Coordinates(req.GetCoordinates(), "coordinates")
	if err != nil {
		return nil, err
	}
	recorded, err := convert.Time(req.GetRecordedAt(), "recorded_at")
	if err != nil {
		return nil, err
	}
	entity, err := execute(ctx, id, trip.PositionData{Coordinates: point, RecordedAt: recorded})
	if err != nil {
		return nil, err
	}
	return convert.Position(entity), nil
}
