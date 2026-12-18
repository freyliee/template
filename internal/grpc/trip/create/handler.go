package create

import (
	"context"

	"github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/convert"
)

type Execute func(context.Context, trip.Data) (trip.Trip, error)

func Handle(ctx context.Context, req *tripv1.CreateTripRequest, execute Execute) (*tripv1.Trip, error) {
	userID, err := convert.ID(req.GetUserId(), "user_id")
	if err != nil {
		return nil, err
	}
	driverID, err := convert.ID(req.GetDriverId(), "driver_id")
	if err != nil {
		return nil, err
	}
	start, err := convert.Coordinates(req.GetStartPoint(), "start_point")
	if err != nil {
		return nil, err
	}
	end, err := convert.Coordinates(req.GetEndPoint(), "end_point")
	if err != nil {
		return nil, err
	}
	entity, err := execute(ctx, trip.Data{UserID: userID, DriverID: driverID, StartPoint: start, EndPoint: end, Price: req.GetPrice()})
	if err != nil {
		return nil, err
	}
	return convert.Trip(entity), nil
}
