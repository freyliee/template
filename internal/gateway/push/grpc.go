package push

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/freyliee/template/internal/generated/push/v1"
	"github.com/freyliee/template/internal/infra/telemetry"
)

type GRPCClient struct {
	conn      *grpc.ClientConn
	client    pushv1.PushServiceClient
	timeout   time.Duration
	telemetry *telemetry.Telemetry
	duration  metric.Float64Histogram
}

func NewGRPC(address string, timeout time.Duration, tel *telemetry.Telemetry) (*GRPCClient, error) {
	duration, err := tel.Metrics.Meter("tripgo.grpc").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	if host, port, err := net.SplitHostPort(address); err == nil && host == "localhost" {
		address = net.JoinHostPort("127.0.0.1", port)
	}

	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}

	return &GRPCClient{conn: conn, client: pushv1.NewPushServiceClient(conn), timeout: timeout, telemetry: tel, duration: duration}, nil
}

func (c *GRPCClient) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	const method = pushv1.PushService_SendPush_FullMethodName
	ctx, span := c.telemetry.Traces.Tracer("tripgo.push").Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	started := time.Now()
	_, err := c.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(),
		Kind: pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	attrs := telemetry.RPCAttributes(method, code)
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if err != nil {
		span.SetStatus(codes.Error, code.String())

		return fmt.Errorf("push service gRPC %s: %w", code, err)
	}

	return nil
}

func (c *GRPCClient) Close() error { return c.conn.Close() }
