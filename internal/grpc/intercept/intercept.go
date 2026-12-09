package intercept

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func Recover(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if failure := recover(); failure != nil {
				logger.ErrorContext(ctx, "panic in gRPC request", "method", info.FullMethod, "stack", string(debug.Stack()))
				err = status.Error(codes.Internal, "internal error")
			}
		}()
		return handler(ctx, req)
	}
}

func RecoverStream(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if failure := recover(); failure != nil {
				logger.ErrorContext(stream.Context(), "panic in gRPC stream", "method", info.FullMethod, "stack", string(debug.Stack()))
				err = status.Error(codes.Internal, "internal error")
			}
		}()
		return handler(srv, stream)
	}
}

func Logging(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		logCall(ctx, logger, info.FullMethod, err, time.Since(start))
		return resp, err
	}
}

func LoggingStream(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, stream)
		logCall(stream.Context(), logger, info.FullMethod, err, time.Since(start))
		return err
	}
}

func logCall(ctx context.Context, logger *slog.Logger, method string, err error, duration time.Duration) {
	code := status.Code(err)
	level := slog.LevelInfo
	if code == codes.Internal {
		level = slog.LevelError
	}
	logger.Log(ctx, level, "grpc request handled",
		"method", methodName(method),
		"grpc_code", code.String(),
		"duration_ms", duration.Milliseconds(),
		"error", err,
	)
}

func Metrics(meter metric.Meter) (grpc.UnaryServerInterceptor, grpc.StreamServerInterceptor, error) {
	duration, err := meter.Float64Histogram(
		"rpc.server.duration",
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		return nil, nil, err
	}
	record := func(ctx context.Context, method string, err error, elapsed time.Duration) {
		duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", methodName(method)),
			attribute.String("rpc.grpc.status_code", strconv.Itoa(int(status.Code(err)))),
		))
	}
	unary := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		record(ctx, info.FullMethod, err, time.Since(start))
		return resp, err
	}
	stream := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, ss)
		record(ss.Context(), info.FullMethod, err, time.Since(start))
		return err
	}
	return unary, stream, nil
}

func methodName(full string) string {
	for i := len(full) - 1; i >= 0; i-- {
		if full[i] == '/' {
			return full[i+1:]
		}
	}
	return full
}
