package grpc

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	gethandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/get"
	watchhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
)

type missingTrip struct{}

func (missingTrip) Get(context.Context, uuid.UUID) (tripdomain.Trip, error) {
	return tripdomain.Trip{}, tripdomain.ErrTripNotFound
}

func TestServerServesHealthAndMapsNotFound(t *testing.T) {
	meter := noop.NewMeterProvider().Meter("test")
	server, err := NewServer(
		"127.0.0.1:0",
		slog.New(slog.DiscardHandler),
		meter,
		nil,
		gethandler.NewHandler(missingTrip{}),
		nil, nil, nil, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve() }()

	conn, err := grpc.NewClient(server.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	health, err := healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if health.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health = %s", health.GetStatus())
	}

	_, err = tripv1.NewTripServiceClient(conn).GetTrip(t.Context(), &tripv1.GetTripRequest{
		TripId: "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111",
	})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %s", status.Code(err))
	}

	stream, err := tripv1.NewTripServiceClient(conn).WatchTripPositions(t.Context(), &tripv1.WatchTripPositionsRequest{TripId: "nope"})
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("watch code = %s", status.Code(err))
	}

	if err := server.GracefulStop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		t.Fatal(err)
	}
}

type panickingTrip struct{}

func (panickingTrip) Get(context.Context, uuid.UUID) (tripdomain.Trip, error) { panic("test panic") }

func TestServerRecordsUnaryAndStreamPanics(t *testing.T) {
	var logs bytes.Buffer
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = provider.Shutdown(context.Background()) }()
	server, err := NewServer("127.0.0.1:0", slog.New(slog.NewJSONHandler(&logs, nil)), provider.Meter("test"), nil,
		gethandler.NewHandler(panickingTrip{}), nil, nil, nil, nil, watchhandler.NewHandler(panickingTrip{}, watchhandler.NewHub(16)))
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.GracefulStop(ctx); err != nil {
			t.Error(err)
		}
		<-stopped
	})
	conn, err := grpc.NewClient(server.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := tripv1.NewTripServiceClient(conn)
	id := uuid.New().String()
	_, err = client.GetTrip(t.Context(), &tripv1.GetTripRequest{TripId: id})
	if status.Code(err) != codes.Internal {
		t.Fatalf("unary code = %s", status.Code(err))
	}
	stream, err := client.WatchTripPositions(t.Context(), &tripv1.WatchTripPositionsRequest{TripId: id})
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.Internal {
		t.Fatalf("stream code = %s", status.Code(err))
	}
	if strings.Count(logs.String(), `"msg":"grpc request handled"`) != 2 || strings.Count(logs.String(), `"grpc_code":"Internal"`) != 2 || !strings.Contains(logs.String(), `"duration_ms":`) {
		t.Fatalf("missing panic completion logs: %s", logs.String())
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "rpc.server.duration" {
				continue
			}
			histogram, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("metric type %T", m.Data)
			}
			for _, point := range histogram.DataPoints {
				code, _ := point.Attributes.Value("rpc.grpc.status_code")
				method, _ := point.Attributes.Value("rpc.method")
				if code.AsString() == "13" && point.Count == 1 {
					methods[method.AsString()] = true
				}
			}
		}
	}
	if !methods["GetTrip"] || !methods["WatchTripPositions"] {
		t.Fatalf("missing Internal metrics: %v", methods)
	}
}
