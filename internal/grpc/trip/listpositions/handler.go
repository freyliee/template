package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/convert"
)

type Execute func(context.Context, uuid.UUID) ([]trip.Position, error)

func Handle(ctx context.Context, req *tripv1.ListPositionsRequest, execute Execute) (*tripv1.ListPositionsResponse, error) {
	id, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	from, err := convert.Time(req.GetFrom(), "from")
	if err != nil {
		return nil, err
	}
	to, err := convert.Time(req.GetTo(), "to")
	if err != nil {
		return nil, err
	}
	limit := int(req.GetLimit())
	if limit < 0 {
		return nil, &trip.ValidationError{Field: "limit", Message: "must be non-negative"}
	}
	if req.GetFrom() != nil && req.GetTo() != nil && from.After(to) {
		return nil, &trip.ValidationError{Field: "from", Message: "must be before or equal to to"}
	}
	entities, err := execute(ctx, id)
	if err != nil {
		return nil, err
	}
	positions := make([]*tripv1.Position, 0, len(entities))
	for _, entity := range entities {
		if (req.GetFrom() != nil && entity.RecordedAt.Before(from)) || (req.GetTo() != nil && entity.RecordedAt.After(to)) {
			continue
		}
		positions = append(positions, convert.Position(entity))
		if limit > 0 && len(positions) == limit {
			break
		}
	}
	return &tripv1.ListPositionsResponse{Positions: positions}, nil
}
