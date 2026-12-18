package telemetry

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/freyliee/template/internal/grpc/trip/convert"
)

type rpcObserver struct {
	logger   *slog.Logger
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func (t *Telemetry) RPC(logger *slog.Logger) (*rpcObserver, error) {
	duration, err := t.Metrics.Meter("tripgo.grpc").Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	return &rpcObserver{logger: logger, tracer: t.Traces.Tracer("tripgo.grpc"), duration: duration}, nil
}

func (o *rpcObserver) observe(ctx context.Context, method string, call func(context.Context) error) (result error) {
	ctx, span := o.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()

	started := time.Now()
	defer func() {
		if value := recover(); value != nil {
			o.logger.ErrorContext(ctx, "panic in gRPC handler", "method", method, "panic", value, "stack", string(debug.Stack()))
			result = status.Error(grpccodes.Internal, "internal error")
		}
		code := status.Code(result)
		attrs := RPCAttributes(method, code)
		span.SetAttributes(attrs...)
		if result != nil {
			span.SetStatus(codes.Error, code.String())
		}
		o.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
		o.logger.InfoContext(ctx, "gRPC request", "method", method, "grpc_code", code.String(), "duration", time.Since(started))
	}()

	return call(ctx)
}

func (o *rpcObserver) Unary(timeout time.Duration) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (response any, result error) {
		result = o.observe(ctx, info.FullMethod, func(ctx context.Context) error {
			requestCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			var err error
			response, err = handler(requestCtx, req)
			mapped := convert.Error(err)
			if status.Code(mapped) == grpccodes.Internal {
				o.logger.ErrorContext(ctx, "gRPC request failed", "method", info.FullMethod, "error", err)
			}

			return mapped
		})

		return response, result
	}
}

func RPCAttributes(method string, code grpccodes.Code) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("rpc.method", method), attribute.Int64("rpc.grpc.status_code", int64(code))}
}
