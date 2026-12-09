package positions

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type scanner struct {
	repository staleRepository
	queue      positionQueue
	staleAfter time.Duration
	batchSize  int
	logger     *slog.Logger
	telemetry  *instruments
}

func (s *scanner) run(ctx context.Context, ticks ticker) {
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.Chan():
			if err := s.scanOnce(ctx); err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "scan stale trips failed", "error", err)
			}
		}
	}
}

func (s *scanner) scanOnce(ctx context.Context) error {
	ctx, span := s.telemetry.tracer.Start(ctx, "positions.scan")
	defer span.End()
	var rowsRead int64
	defer func() { s.telemetry.rowsRead.Record(ctx, rowsRead) }()
	var after *tripdomain.StaleCursor
	for {
		trips, err := s.repository.ListStale(ctx, s.staleAfter, s.batchSize, after)
		if err != nil {
			return fmt.Errorf("scan stale trips: %w", err)
		}
		rowsRead += int64(len(trips))
		for _, trip := range trips {
			if err := ctx.Err(); err != nil {
				return err
			}
			result, evicted := s.queue.enqueue(trip, span.SpanContext())
			s.telemetry.checks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", string(result))))
			if result == dropped {
				s.recordDrop(ctx, trip.ID)
				return nil
			}
			if evicted != nil {
				s.telemetry.checks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", string(dropped))))
				s.recordDrop(ctx, evicted.trip.ID)
				return nil
			}
		}
		if len(trips) < s.batchSize {
			return nil
		}
		last := trips[len(trips)-1]
		after = &tripdomain.StaleCursor{LastActivityAt: last.LastActivityAt, ID: last.ID}
	}
}

func (s *scanner) recordDrop(ctx context.Context, tripID uuid.UUID) {
	s.logger.WarnContext(ctx, "position request dropped: queue full", "trip_id", tripID)
}
