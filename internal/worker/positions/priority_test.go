package positions

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

func TestQueueOrdersTripsAcrossScans(t *testing.T) {
	q := newQueue(3)
	for _, age := range []int64{30, 10, 20} {
		q.enqueue(tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(age, 0)}, trace.SpanContext{})
	}
	q.close()
	for _, want := range []int64{10, 20, 30} {
		task, ok := q.take(t.Context())
		if !ok || task.trip.LastActivityAt.Unix() != want {
			t.Fatalf("take = %+v, want time %d", task, want)
		}
		q.finish(task)
	}
	if _, ok := q.take(t.Context()); ok {
		t.Fatal("closed empty queue returned a task")
	}
}

func TestQueueEvictsNewestAndCancellationFreesCapacity(t *testing.T) {
	q := newQueue(2)
	old := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(10, 0)}
	newer := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(20, 0)}
	oldest := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(1, 0)}
	q.enqueue(old, trace.SpanContext{})
	q.enqueue(newer, trace.SpanContext{})
	result, evicted := q.enqueue(oldest, trace.SpanContext{})
	if result != queued || evicted == nil || evicted.trip.ID != newer.ID || q.size() != 2 {
		t.Fatalf("replacement = %s, evicted = %+v", result, evicted)
	}
	if _, exists := q.pending[newer.ID]; exists {
		t.Fatal("evicted trip is still pending")
	}
	q.Cancel(old.ID)
	if q.size() != 1 {
		t.Fatal("cancellation did not remove the waiting task")
	}
	if result, evicted := q.enqueue(newer, trace.SpanContext{}); result != queued || evicted != nil {
		t.Fatal("cancellation did not free queue capacity")
	}
}

func TestQueueKeepsRunningTripPending(t *testing.T) {
	q := newQueue(1)
	trip := tripdomain.StaleTrip{ID: uuid.New()}
	q.enqueue(trip, trace.SpanContext{})
	task, ok := q.take(t.Context())
	if !ok {
		t.Fatal("task was not available")
	}
	q.Cancel(trip.ID)
	if result, _ := q.enqueue(trip, trace.SpanContext{}); result != duplicate {
		t.Fatal("running trip was enqueued twice")
	}
	q.finish(task)
	if result, _ := q.enqueue(trip, trace.SpanContext{}); result != queued {
		t.Fatal("completed task remained pending")
	}
}

func TestQueueWaitEndsOnContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	q := newQueue(1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, ok := q.take(ctx); ok {
			t.Error("empty queue returned a task")
		}
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("waiting worker ignored cancellation")
	}
}

func TestQueueConcurrentAccess(t *testing.T) {
	q := newQueue(10)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				task, ok := q.take(t.Context())
				if !ok {
					return
				}
				q.finish(task)
			}
		}()
	}
	var producers sync.WaitGroup
	for range 4 {
		producers.Add(1)
		go func() {
			defer producers.Done()
			for i := range 100 {
				trip := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(int64(i), 0)}
				q.enqueue(trip, trace.SpanContext{})
				q.Cancel(trip.ID)
			}
		}()
	}
	producers.Wait()
	q.close()
	wg.Wait()
	if q.size() != 0 || len(q.pending) != 0 {
		t.Fatal("queue retained finished or cancelled tasks")
	}
}

func TestWorkerSendsOldestTripFirst(t *testing.T) {
	q := newQueue(3)
	trips := make([]tripdomain.StaleTrip, 0, 3)
	for _, at := range []int64{10, 20, 30} {
		trips = append(trips, tripdomain.StaleTrip{ID: uuid.New(), DriverID: uuid.New(), LastActivityAt: time.Unix(at, 0)})
	}
	for _, index := range []int{2, 0, 1} {
		q.enqueue(trips[index], trace.SpanContext{})
	}
	q.close()
	push := NewMockpushGateway(gomock.NewController(t))
	gomock.InOrder(
		push.EXPECT().RequestPosition(gomock.Any(), trips[0].DriverID, trips[0].ID).Return(nil),
		push.EXPECT().RequestPosition(gomock.Any(), trips[1].DriverID, trips[1].ID).Return(nil),
		push.EXPECT().RequestPosition(gomock.Any(), trips[2].DriverID, trips[2].ID).Return(nil),
	)
	pool := workerPool{queue: q, push: push, logger: slog.New(slog.DiscardHandler), requestTimeout: time.Second, telemetry: testInstruments(t)}
	pool.run(t.Context(), 1)
}

func TestShutdownCancelsBlockedPush(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	q := newQueue(1)
	trip := tripdomain.StaleTrip{ID: uuid.New(), DriverID: uuid.New()}
	q.enqueue(trip, trace.SpanContext{})
	ticks := manualTicker{ticks: make(chan time.Time), stopped: make(chan struct{})}
	started := make(chan struct{})
	push := NewMockpushGateway(gomock.NewController(t))
	push.EXPECT().RequestPosition(gomock.Any(), trip.DriverID, trip.ID).
		DoAndReturn(func(ctx context.Context, _, _ uuid.UUID) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	s := start(ctx, Settings{Workers: 1, RequestTimeout: time.Minute}, nil, push,
		slog.New(slog.DiscardHandler), q, testInstruments(t), ticks)
	t.Cleanup(func() {
		cancel()
		<-s.scannerDone
		<-s.workersDone
	})
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker did not start")
	}
	shutdownCtx, stop := context.WithCancel(ctx)
	stop()
	if err := s.Shutdown(shutdownCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown error = %v, want context cancellation", err)
	}
}
