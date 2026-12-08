package finish

import (
	"context"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/convert"
)

type Execute func(context.Context, uuid.UUID) (trip.Trip, error)

func Handle(ctx context.Context, req *tripv1.FinishTripRequest, execute Execute) (*tripv1.Trip, error) {
	id, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	entity, err := execute(ctx, id)
	if err != nil {
		return nil, err
	}
	return convert.Trip(entity), nil
}
