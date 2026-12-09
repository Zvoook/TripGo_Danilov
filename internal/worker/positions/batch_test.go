package positions

import (
	"context"
	"log/slog"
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

func TestScannerReadsThreeBatches(t *testing.T) {
	trips := make([]tripdomain.StaleTrip, 250)
	for i := range trips {
		trips[i] = tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(int64(i), 0)}
	}
	repo := NewMockstaleRepository(gomock.NewController(t))
	gomock.InOrder(
		repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100, nil).Return(trips[:100], nil),
		repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100,
			&tripdomain.StaleCursor{LastActivityAt: trips[99].LastActivityAt, ID: trips[99].ID}).Return(trips[100:200], nil),
		repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100,
			&tripdomain.StaleCursor{LastActivityAt: trips[199].LastActivityAt, ID: trips[199].ID}).Return(trips[200:], nil),
	)
	q := newQueue(300)
	s := scanner{
		repository: repo, queue: q, staleAfter: time.Minute, batchSize: 100,
		logger: slog.New(slog.DiscardHandler), telemetry: testInstruments(t),
	}
	if err := s.scanOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if q.size() != 250 || len(q.pending) != 250 {
		t.Fatal("scanner skipped or duplicated trips between batches")
	}
}

func TestScannerStopsOnFullQueueAndRestartsNextTick(t *testing.T) {
	trips := make([]tripdomain.StaleTrip, 100)
	for i := range trips {
		trips[i] = tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(int64(i), 0)}
	}
	repo := NewMockstaleRepository(gomock.NewController(t))
	// Следующий тик снова начинает с nil, дубликаты не заполняют очередь повторно.
	repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100, nil).Return(trips, nil).Times(2)
	q := newQueue(50)
	s := scanner{
		repository: repo, queue: q, staleAfter: time.Minute, batchSize: 100,
		logger: slog.New(slog.DiscardHandler), telemetry: testInstruments(t),
	}
	for range 2 {
		if err := s.scanOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if q.size() != 50 || len(q.pending) != 50 {
		t.Fatal("queue capacity or deduplication was violated")
	}
}

func TestScannerRecordsReadRowsAndEviction(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	m, err := newInstruments(provider.Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	q := newQueue(1)
	newer := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(20, 0)}
	older := tripdomain.StaleTrip{ID: uuid.New(), LastActivityAt: time.Unix(10, 0)}
	q.enqueue(newer, trace.SpanContext{})
	repo := NewMockstaleRepository(gomock.NewController(t))
	repo.EXPECT().ListStale(gomock.Any(), time.Minute, 100, nil).Return([]tripdomain.StaleTrip{older}, nil)
	s := scanner{
		repository: repo, queue: q, staleAfter: time.Minute, batchSize: 100,
		logger: slog.New(slog.DiscardHandler), telemetry: m,
	}
	if err := s.scanOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	var rowsRead int64
	var drops int64
	for _, scope := range data.ScopeMetrics {
		for _, measurement := range scope.Metrics {
			switch measurement.Name {
			case "tripgo.stale_checks.rows_read":
				for _, point := range measurement.Data.(metricdata.Histogram[int64]).DataPoints {
					rowsRead += point.Sum
				}
			case "tripgo.stale_checks":
				for _, point := range measurement.Data.(metricdata.Sum[int64]).DataPoints {
					if result, _ := point.Attributes.Value("result"); result.AsString() == "dropped" {
						drops += point.Value
					}
				}
			}
		}
	}
	if rowsRead != 1 || drops != 1 {
		t.Fatalf("rows read = %d, evictions counted as dropped = %d", rowsRead, drops)
	}
}
