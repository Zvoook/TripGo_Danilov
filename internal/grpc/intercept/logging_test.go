package intercept

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
)

func TestLoggingKeepsInternalCauseButStatusHidesIt(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	_, err := Logging(logger)(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: "/TripService/GetTrip"}, func(context.Context, any) (any, error) {
		return nil, domainerror.ToGRPC(errors.New("database unavailable"))
	})
	if !strings.Contains(logs.String(), "database unavailable") {
		t.Fatal("cause missing from log")
	}
	if status.Convert(err).Message() != "internal error" {
		t.Fatal("internal details leaked")
	}
}
