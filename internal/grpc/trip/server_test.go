package trip

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/freyliee/template/internal/domain/trip"
	tripv1 "github.com/freyliee/template/internal/generated/trip/v1"
	"github.com/freyliee/template/internal/grpc/trip/convert"
)

func TestTripRPCs(t *testing.T) {
	id := uuid.New()
	point := &tripv1.Coordinates{}
	now := time.Now().UTC()
	entity := domain.Trip{ID: id, StartedAt: now, Status: domain.StatusActive}
	position := domain.Position{ID: 1, TripID: id, PositionData: domain.PositionData{RecordedAt: now}}
	cases := []struct {
		cause error
		code  codes.Code
	}{
		{nil, codes.OK},
		{&domain.ValidationError{Field: "price", Message: "bad"}, codes.InvalidArgument},
		{domain.ErrTripNotFound, codes.NotFound},
		{domain.ErrTripCompleted, codes.FailedPrecondition},
		{domain.ErrDriverBusy, codes.AlreadyExists},
		{errors.New("private database error"), codes.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.code.String(), func(t *testing.T) {
			byID := func(context.Context, uuid.UUID) (domain.Trip, error) { return entity, tc.cause }
			service := &Server{
				CreateTripUsecase: func(context.Context, domain.Data) (domain.Trip, error) { return entity, tc.cause },
				GetTripUsecase:    byID, FinishTripUsecase: byID,
				AddPositionUsecase: func(context.Context, uuid.UUID, domain.PositionData) (domain.Position, error) {
					return position, tc.cause
				},
				ListPositionsUsecase: func(context.Context, uuid.UUID) ([]domain.Position, error) {
					return []domain.Position{position}, tc.cause
				},
			}
			client := dialTest(t, service)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			want := id.String()

			created, err := client.CreateTrip(ctx, &tripv1.CreateTripRequest{UserId: want, DriverId: want, StartPoint: point, EndPoint: point})
			checkRPC(t, "create", created.GetId(), err, want, tc.code)
			found, err := client.GetTrip(ctx, &tripv1.GetTripRequest{TripId: want})
			checkRPC(t, "get", found.GetId(), err, want, tc.code)
			finished, err := client.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: want})
			checkRPC(t, "finish", finished.GetId(), err, want, tc.code)
			saved, err := client.AddPosition(ctx, &tripv1.AddPositionRequest{TripId: want, Coordinates: point, RecordedAt: timestamppb.New(now)})
			checkRPC(t, "add", saved.GetTripId(), err, want, tc.code)
			listed, err := client.ListPositions(ctx, &tripv1.ListPositionsRequest{TripId: want, From: timestamppb.New(now), Limit: 1})
			var listedID string
			if len(listed.GetPositions()) == 1 {
				listedID = listed.GetPositions()[0].GetTripId()
			}
			checkRPC(t, "list", listedID, err, want, tc.code)
		})
	}
}

func checkRPC(t *testing.T, name, got string, err error, want string, code codes.Code) {
	t.Helper()
	if status.Code(err) != code || (code == codes.OK && got != want) {
		t.Fatalf("%s: id %q, error %v, want %s", name, got, err, code)
	}
	if code == codes.Internal && status.Convert(err).Message() != "internal error" {
		t.Fatal(err)
	}
}

func dialTest(t *testing.T, service *Server) tripv1.TripServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		response, err := handler(ctx, req)

		return response, convert.Error(err)
	}))
	tripv1.RegisterTripServiceServer(server, service)
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); <-done })

	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})

	return tripv1.NewTripServiceClient(conn)
}
