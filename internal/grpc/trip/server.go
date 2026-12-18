package trip

import (
	"context"

	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/addposition"
	"github.com/freyliee/template/internal/grpc/trip/create"
	"github.com/freyliee/template/internal/grpc/trip/finish"
	"github.com/freyliee/template/internal/grpc/trip/get"
	"github.com/freyliee/template/internal/grpc/trip/listpositions"
)

type Server struct {
	tripv1.UnimplementedTripServiceServer
	CreateTripUsecase    create.Execute
	GetTripUsecase       get.Execute
	FinishTripUsecase    finish.Execute
	AddPositionUsecase   addposition.Execute
	ListPositionsUsecase listpositions.Execute
}

func (s *Server) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return create.Handle(ctx, req, s.CreateTripUsecase)
}

func (s *Server) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return get.Handle(ctx, req, s.GetTripUsecase)
}

func (s *Server) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return finish.Handle(ctx, req, s.FinishTripUsecase)
}

func (s *Server) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return addposition.Handle(ctx, req, s.AddPositionUsecase)
}

func (s *Server) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return listpositions.Handle(ctx, req, s.ListPositionsUsecase)
}
