package intercept

import (
	"context"
	"log/slog"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRecoverTurnsPanicIntoInternal(t *testing.T) {
	interceptor := Recover(slog.New(slog.DiscardHandler))
	_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/tripgo.trip.v1.TripService/GetTrip"}, func(context.Context, any) (any, error) {
		panic("boom")
	})
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s", status.Code(err))
	}
}

func TestMethodNameUsesTheLastSegment(t *testing.T) {
	if got := methodName("/tripgo.trip.v1.TripService/GetTrip"); got != "GetTrip" {
		t.Fatalf("method = %s", got)
	}
}
