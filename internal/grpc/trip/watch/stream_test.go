package watch_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
)

// Имитируем Send, который ждёт освобождения транспортного окна.
// Контекст здесь настоящий: его отменяет gRPC после возврата хендлера.
type blockedStream struct {
	tripv1.TripService_WatchTripPositionsServer
	started, stopped chan struct{}
}

func (s blockedStream) Send(*tripv1.Position) error {
	close(s.started)
	defer close(s.stopped)
	<-s.Context().Done()
	return s.Context().Err()
}

type watchServer struct {
	tripv1.UnimplementedTripServiceServer
	handler          *watch.Handler
	id               uuid.UUID
	started, stopped chan struct{}
}

func (s watchServer) WatchTripPositions(_ *tripv1.WatchTripPositionsRequest, stream tripv1.TripService_WatchTripPositionsServer) error {
	return s.handler.Watch(blockedStream{stream, s.started, s.stopped}, s.id)
}

func TestBlockedSendIsReleasedWhenSubscriptionCloses(t *testing.T) {
	for _, reason := range []string{"finish", "overflow", "shutdown"} {
		t.Run(reason, func(t *testing.T) {
			defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			id := uuid.New()
			hub := watch.NewHub(1)
			started, stopped := make(chan struct{}), make(chan struct{})
			handler := watch.NewHandler(fakeGetter{trip: tripdomain.Trip{ID: id, Status: tripdomain.StatusActive}, hub: hub}, hub)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			tripv1.RegisterTripServiceServer(server, watchServer{handler: handler, id: id, started: started, stopped: stopped})
			serveDone := make(chan struct{})
			go func() { defer close(serveDone); _ = server.Serve(listener) }()
			defer func() { server.Stop(); <-serveDone }()
			conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			stream, err := tripv1.NewTripServiceClient(conn).WatchTripPositions(ctx, &tripv1.WatchTripPositionsRequest{TripId: id.String()})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			switch reason {
			case "finish":
				hub.CloseTrip(id)
			case "shutdown":
				hub.Close()
			case "overflow":
				hub.Publish(tripdomain.Position{TripID: id})
				hub.Publish(tripdomain.Position{TripID: id})
			}
			if _, err := stream.Recv(); err != io.EOF {
				t.Fatalf("stream error = %v", err)
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("Send stayed blocked")
			}
		})
	}
}
