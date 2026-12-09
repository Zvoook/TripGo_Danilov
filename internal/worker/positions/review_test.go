package positions

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type freshnessFunc func(context.Context, uuid.UUID, time.Duration) (bool, error)

func (f freshnessFunc) NeedsPosition(ctx context.Context, id uuid.UUID, age time.Duration) (bool, error) {
	return f(ctx, id, age)
}

func TestWorkerContinuesAfterPanic(t *testing.T) {
	m, reader := reviewMetrics(t)
	q := newQueue(2)
	first := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(1, 0)}
	second := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(2, 0)}
	q.enqueue(first, trace.SpanContext{})
	q.enqueue(second, trace.SpanContext{})
	q.close()
	push := NewMockpushGateway(gomock.NewController(t))
	call := push.EXPECT().RequestPosition(gomock.Any(), first.DriverID, first.ID).
		DoAndReturn(func(context.Context, uuid.UUID, uuid.UUID) error { panic("broken push") })
	push.EXPECT().RequestPosition(gomock.Any(), second.DriverID, second.ID).Return(nil).After(call)
	var output bytes.Buffer
	p := workerPool{queue: q, push: push, logger: slog.New(slog.NewJSONHandler(&output, nil)), telemetry: m, requestTimeout: time.Second}
	p.run(t.Context(), 1)
	if got := requestResults(t, reader); got["error"] != 1 || got["success"] != 1 {
		t.Fatalf("panic outcomes = %v", got)
	}
	if !strings.Contains(output.String(), "goroutine") || len(q.pending) != 0 {
		t.Fatal("panic did not log its stack or release the task")
	}
}

func TestCooldownStartsAtDispatchAfterQueueDelay(t *testing.T) {
	q := newQueue(1)
	q.interval = time.Minute
	now := time.Unix(0, 0)
	q.now = func() time.Time { return now }
	trip := tripdomain.StaleTrip{ID: uuid.New()}
	q.enqueue(trip, trace.SpanContext{})
	now = now.Add(59 * time.Second)
	task, _ := q.take(t.Context())
	push := NewMockpushGateway(gomock.NewController(t))
	push.EXPECT().RequestPosition(gomock.Any(), trip.DriverID, trip.ID).Return(nil)
	p := workerPool{queue: q, push: push, logger: slog.New(slog.DiscardHandler), telemetry: testInstruments(t), requestTimeout: time.Second}
	p.process(t.Context(), task)
	now = now.Add(time.Second)
	if result, _ := q.enqueue(trip, trace.SpanContext{}); result != duplicate {
		t.Fatal("next tick bypassed the interval measured from dispatch")
	}
	now = now.Add(59 * time.Second)
	if result, _ := q.enqueue(trip, trace.SpanContext{}); result != queued {
		t.Fatal("trip remained blocked after a full interval")
	}
}

func TestCoordinateBetweenSelectionAndEnqueue(t *testing.T) {
	m, reader := reviewMetrics(t)
	q := newQueue(1)
	trip := tripdomain.StaleTrip{ID: uuid.New()}
	// SQL уже вернул trip, но координата коммитится до постановки задачи.
	q.Cancel(trip.ID)
	q.enqueue(trip, trace.SpanContext{})
	q.close()
	push := NewMockpushGateway(gomock.NewController(t))
	checked := false
	p := workerPool{
		queue: q, push: push, logger: slog.New(slog.DiscardHandler), telemetry: m, requestTimeout: time.Second,
		repository: freshnessFunc(func(context.Context, uuid.UUID, time.Duration) (bool, error) {
			checked = true
			return false, nil
		}),
	}
	p.run(t.Context(), 1)
	if !checked {
		t.Fatal("worker did not recheck the selected trip")
	}
	if got := requestResults(t, reader); got["cancelled"] != 1 || got["dropped"] != 0 {
		t.Fatalf("fresh trip outcomes = %v", got)
	}
}

func reviewMetrics(t *testing.T) (*instruments, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	m, err := newInstruments(provider.Meter("review"), tracenoop.NewTracerProvider().Tracer("review"))
	if err != nil {
		t.Fatal(err)
	}
	return m, reader
}

func requestResults(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	results := make(map[string]int64)
	for _, scope := range data.ScopeMetrics {
		for _, measurement := range scope.Metrics {
			if measurement.Name != "tripgo.position_requests" {
				continue
			}
			for _, point := range measurement.Data.(metricdata.Sum[int64]).DataPoints {
				result, _ := point.Attributes.Value("result")
				results[result.AsString()] += point.Value
			}
		}
	}
	return results
}

func TestPendingCancellationIsCountedOnce(t *testing.T) {
	m, reader := reviewMetrics(t)
	q := newQueue(1)
	trip := tripdomain.StaleTrip{ID: uuid.New()}
	q.enqueue(trip, trace.SpanContext{})
	s := &Service{queue: q, telemetry: m}
	s.Cancel(trip.ID)
	s.Cancel(trip.ID)
	if got := requestResults(t, reader); got["cancelled"] != 1 {
		t.Fatalf("cancellation outcomes = %v", got)
	}
}

func TestShutdownReturnsWhileDependencyIgnoresCancellation(t *testing.T) {
	for _, dependency := range []string{"scanner", "worker"} {
		t.Run(dependency, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			started := make(chan struct{})
			release := make(chan struct{})
			ticks := manualTicker{ticks: make(chan time.Time, 1), stopped: make(chan struct{})}
			q := newQueue(1)
			repo := NewMockstaleRepository(gomock.NewController(t))
			push := NewMockpushGateway(gomock.NewController(t))
			if dependency == "scanner" {
				repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100, nil).
					DoAndReturn(func(context.Context, time.Duration, int, *tripdomain.StaleCursor) ([]tripdomain.StaleTrip, error) {
						close(started)
						<-release
						return nil, nil
					})
				ticks.ticks <- time.Now()
			} else {
				trip := tripdomain.StaleTrip{ID: uuid.New()}
				q.enqueue(trip, trace.SpanContext{})
				repo.EXPECT().NeedsPosition(gomock.Any(), trip.ID, time.Minute).Return(true, nil)
				push.EXPECT().RequestPosition(gomock.Any(), trip.DriverID, trip.ID).
					DoAndReturn(func(context.Context, uuid.UUID, uuid.UUID) error {
						close(started)
						<-release
						return nil
					})
			}
			s := start(ctx, Settings{Workers: 1, StaleAfter: time.Minute, ScanBatchSize: 100, RequestTimeout: time.Minute}, repo, push,
				slog.New(slog.DiscardHandler), q, testInstruments(t), ticks)
			t.Cleanup(func() {
				close(release)
				cancel()
				<-s.scannerDone
				<-s.workersDone
			})
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("dependency did not start")
			}
			shutdownCtx, stop := context.WithCancel(ctx)
			stop()
			done := make(chan error, 1)
			go func() { done <- s.Shutdown(shutdownCtx) }()
			select {
			case err := <-done:
				if err != context.Canceled {
					t.Fatalf("shutdown error = %v", err)
				}
			case <-ctx.Done():
				t.Error("shutdown waited for an uncooperative dependency")
			}
		})
	}
}
