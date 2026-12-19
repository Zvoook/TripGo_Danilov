package watch_test

import (
	"testing"

	"github.com/google/uuid"
	"go.uber.org/goleak"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestHubDeliversToEverySubscriber(t *testing.T) {
	hub := watch.NewHub(1)
	tripID := uuid.New()
	first, _, cancelFirst := hub.Subscribe(tripID)
	second, _, cancelSecond := hub.Subscribe(tripID)
	t.Cleanup(cancelFirst)
	t.Cleanup(cancelSecond)

	hub.Publish(tripdomain.Position{ID: 1, TripID: tripID})
	if got := <-first; got.ID != 1 {
		t.Fatalf("first subscriber got %d", got.ID)
	}
	if got := <-second; got.ID != 1 {
		t.Fatalf("second subscriber got %d", got.ID)
	}
}

func TestSlowSubscriberIsClosedAndDoesNotBlockTheOther(t *testing.T) {
	hub := watch.NewHub(1)
	tripID := uuid.New()
	slow, _, cancelSlow := hub.Subscribe(tripID)
	fast, _, cancelFast := hub.Subscribe(tripID)
	t.Cleanup(cancelSlow)
	t.Cleanup(cancelFast)

	hub.Publish(tripdomain.Position{ID: 1, TripID: tripID})
	if got := <-fast; got.ID != 1 {
		t.Fatalf("fast subscriber got %d", got.ID)
	}
	// У медленного клиента буфер всё ещё занят первой точкой.
	hub.Publish(tripdomain.Position{ID: 2, TripID: tripID})

	if got := <-slow; got.ID != 1 {
		t.Fatalf("slow subscriber got %d before close", got.ID)
	}
	if _, ok := <-slow; ok {
		t.Fatal("slow subscriber stayed open after a full buffer")
	}
	if got := <-fast; got.ID != 2 {
		t.Fatalf("fast subscriber got %d", got.ID)
	}
}

func TestCloseTripAndShutdownCloseStreams(t *testing.T) {
	hub := watch.NewHub(1)
	tripID := uuid.New()
	otherID := uuid.New()
	positions, _, cancel := hub.Subscribe(tripID)
	other, _, cancelOther := hub.Subscribe(otherID)
	t.Cleanup(cancel)
	t.Cleanup(cancelOther)

	hub.CloseTrip(tripID)
	if _, ok := <-positions; ok {
		t.Fatal("stream stayed open after finish")
	}
	hub.Publish(tripdomain.Position{ID: 3, TripID: otherID})
	if got := <-other; got.ID != 3 {
		t.Fatalf("other trip got %d", got.ID)
	}

	hub.Close()
	if _, ok := <-other; ok {
		t.Fatal("stream stayed open after shutdown")
	}
	late, _, cancelLate := hub.Subscribe(tripID)
	t.Cleanup(cancelLate)
	if _, ok := <-late; ok {
		t.Fatal("subscribe after shutdown returned an open stream")
	}
}
