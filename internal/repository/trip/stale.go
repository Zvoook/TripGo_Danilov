package trip

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

// NeedsPosition повторно проверяет состояние после ожидания задачи в очереди.
func (r *Repository) NeedsPosition(ctx context.Context, id uuid.UUID, staleAfter time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	var needed bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM trips WHERE id = $1 AND status = 'active'
		AND COALESCE(last_position_at, started_at) < now() - $2::interval
	)`, id, pgtype.Interval{Microseconds: staleAfter.Microseconds(), Valid: true}).Scan(&needed)
	if err != nil {
		return false, fmt.Errorf("check position freshness: %w", err)
	}
	return needed, nil
}

func (r *Repository) ListStale(ctx context.Context, staleAfter time.Duration, limit int, after *tripdomain.StaleCursor) ([]tripdomain.StaleTrip, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("stale trip batch size must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	query := `
		SELECT id, driver_id, COALESCE(last_position_at, started_at)
		FROM trips
		WHERE status = 'active'
		  AND COALESCE(last_position_at, started_at) < now() - $1::interval`

	interval := pgtype.Interval{Microseconds: staleAfter.Microseconds(), Valid: true}
	args := []any{interval, limit}
	if after != nil {
		query += ` AND (COALESCE(last_position_at, started_at), id) > ($3::timestamptz, $4::uuid)`
		args = append(args, after.LastActivityAt, after.ID)
	}
	query += ` ORDER BY COALESCE(last_position_at, started_at), id LIMIT $2`
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query stale trips: %w", err)
	}
	defer rows.Close()

	var trips []tripdomain.StaleTrip
	for rows.Next() {
		var trip tripdomain.StaleTrip
		if err := rows.Scan(&trip.ID, &trip.DriverID, &trip.LastActivityAt); err != nil {
			return nil, fmt.Errorf("scan stale trip: %w", err)
		}
		trips = append(trips, trip)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read stale trips: %w", err)
	}
	return trips, nil
}
