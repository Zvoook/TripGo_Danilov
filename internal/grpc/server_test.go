package grpc

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	gethandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/get"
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
