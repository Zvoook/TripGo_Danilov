package push

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/push/v1"
)

type pushStub struct {
	pushv1.UnimplementedPushServiceServer
	code codes.Code
	wait time.Duration
}

func (s pushStub) SendPush(ctx context.Context, _ *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	if s.wait > 0 {
		select {
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		case <-time.After(s.wait):
		}
	}
	if s.code != codes.OK {
		return nil, status.Error(s.code, "push rejected")
	}
	return &pushv1.SendPushResponse{MessageId: "ok"}, nil
}

func TestRequestPositionDistinguishesStatusCodes(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			client := newTestClient(t, pushStub{code: code}, time.Second)
			err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())
			if code == codes.OK {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), code.String()) {
				t.Fatalf("error = %v, want %s", err, code)
			}
		})
	}
}

func TestRequestPositionTimeout(t *testing.T) {
	client := newTestClient(t, pushStub{wait: time.Second}, 20*time.Millisecond)
	err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())
	if err == nil || !strings.Contains(err.Error(), codes.DeadlineExceeded.String()) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}

func newTestClient(t *testing.T, stub pushv1.PushServiceServer, timeout time.Duration) *Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pushv1.RegisterPushServiceServer(server, stub)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	reader := metric.NewManualReader()
	meter := metric.NewMeterProvider(metric.WithReader(reader)).Meter("test")
	client, err := New(listener.Addr().String(), timeout, meter, sdktrace.NewTracerProvider())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}
