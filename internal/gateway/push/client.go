package push

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/push/v1"
)

// Client ходит в Push Service по gRPC. Соединение одно на процесс.
type Client struct {
	conn     *grpc.ClientConn
	api      pushv1.PushServiceClient
	timeout  time.Duration
	duration metric.Float64Histogram
}

func New(addr string, timeout time.Duration, meter metric.Meter, provider trace.TracerProvider) (*Client, error) {
	duration, err := meter.Float64Histogram(
		"rpc.client.duration",
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		return nil, fmt.Errorf("create rpc client histogram: %w", err)
	}
	if provider == nil {
		provider = tracenoop.NewTracerProvider()
	}
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(
			otelgrpc.WithTracerProvider(provider),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
			otelgrpc.WithPropagators(propagation.TraceContext{}),
		)),
	)
	if err != nil {
		return nil, fmt.Errorf("dial push service: %w", err)
	}
	return &Client{
		conn:     conn,
		api:      pushv1.NewPushServiceClient(conn),
		timeout:  timeout,
		duration: duration,
	}, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	start := time.Now()
	_, err := c.api.SendPush(callCtx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", "SendPush"),
		attribute.String("rpc.grpc.status_code", strconv.Itoa(int(code))),
	))
	if err != nil {
		// Код остаётся в тексте ошибки: воркер пишет его в лог один раз.
		return fmt.Errorf("push %s: %w", code.String(), err)
	}
	return nil
}
