package watch_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
)

type fakeGetter struct {
	trip tripdomain.Trip
	err  error
	hub  *watch.Hub
}

func (g fakeGetter) Get(context.Context, uuid.UUID) (tripdomain.Trip, error) {
	if g.hub != nil {
		// Точка, сохранённая пока Get ещё идёт, не должна потеряться.
		g.hub.Publish(tripdomain.Position{ID: 9, TripID: g.trip.ID, Latitude: 59.9, Longitude: 30.3})
	}
	return g.trip, g.err
}

type fakeStream struct {
	ctx    context.Context
	cancel context.CancelFunc
	sent   []*tripv1.Position
	err    error
}

func (s *fakeStream) Context() context.Context { return s.ctx }

func (s *fakeStream) Send(position *tripv1.Position) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, position)
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func TestWatchSendsPointSavedDuringGet(t *testing.T) {
	tripID := uuid.New()
	hub := watch.NewHub(1)
	ctx, cancel := context.WithCancel(t.Context())
	stream := &fakeStream{ctx: ctx, cancel: cancel}
	handler := watch.NewHandler(fakeGetter{
		trip: tripdomain.Trip{ID: tripID, Status: tripdomain.StatusActive},
		hub:  hub,
	}, hub)

	if err := handler.Watch(stream, tripID); err != nil {
		t.Fatal(err)
	}
	if len(stream.sent) != 1 || stream.sent[0].GetId() != 9 {
		t.Fatalf("sent = %+v", stream.sent)
	}
}

func TestWatchOfCompletedTripReturns(t *testing.T) {
	tripID := uuid.New()
	hub := watch.NewHub(1)
	stream := &fakeStream{ctx: t.Context()}
	err := watch.NewHandler(fakeGetter{
		trip: tripdomain.Trip{ID: tripID, Status: tripdomain.StatusCompleted},
	}, hub).Watch(stream, tripID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stream.sent) != 0 {
		t.Fatalf("completed trip sent %d positions", len(stream.sent))
	}
}

func TestWatchNotFound(t *testing.T) {
	hub := watch.NewHub(1)
	err := watch.NewHandler(fakeGetter{err: tripdomain.ErrTripNotFound}, hub).Watch(&fakeStream{ctx: t.Context()}, uuid.New())
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %s", status.Code(err))
	}
}

func TestWatchStopsWhenClientGoesAway(t *testing.T) {
	tripID := uuid.New()
	hub := watch.NewHub(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := watch.NewHandler(fakeGetter{
		trip: tripdomain.Trip{ID: tripID, Status: tripdomain.StatusActive},
	}, hub).Watch(&fakeStream{ctx: ctx}, tripID)
	if err != nil {
		t.Fatal(err)
	}
}
