package container

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

func TestFinishKeepsTripWhenPublishFails(t *testing.T) {
	counter, err := noop.NewMeterProvider().Meter("test").Int64Counter("tripgo.trips.finished")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	closed := false
	published := false
	usecase := observedFinish{
		run: func(context.Context, uuid.UUID) (tripdomain.Trip, error) {
			return tripdomain.Trip{ID: id, Status: tripdomain.StatusCompleted}, nil
		},
		event: tripEvent{logger: slog.New(slog.DiscardHandler), counter: counter, message: "trip finished"},
		publish: func(context.Context, tripdomain.Trip) error {
			published = true
			return errors.New("broker down")
		},
		closeTrip: func(got uuid.UUID) {
			closed = got == id
		},
	}

	got, err := usecase.Finish(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || !published || !closed {
		t.Fatalf("trip = %s published = %v closed = %v", got.ID, published, closed)
	}
}
