//go:build integration

package trip_test

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	triprepo "github.com/Zvoook/TripGo_Danilov/internal/repository/trip"
)

// Каждый тест получает свою схему, чтобы чужие активные поездки не меняли порции.
func newStaleTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	admin, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "stale_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg := admin.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE trips (LIKE public.trips INCLUDING DEFAULTS INCLUDING CONSTRAINTS);
		CREATE INDEX trips_active_position_age_idx
		ON trips (COALESCE(last_position_at, started_at), id) WHERE status = 'active'`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestStaleBatchesDoNotLoseEqualTimestamps(t *testing.T) {
	pool := newStaleTestPool(t)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO trips (id, user_id, driver_id, start_latitude, start_longitude,
		end_latitude, end_longitude, price, status, started_at)
		SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), 0, 0, 0, 0, 0,
		'active', now() - interval '10 minutes' FROM generate_series(1, 250)`); err != nil {
		t.Fatal(err)
	}
	repo := triprepo.NewRepository(pool, 3*time.Second)
	seen := make(map[uuid.UUID]bool)
	var after *tripdomain.StaleCursor
	var sizes []int
	for {
		batch, err := repo.ListStale(t.Context(), time.Minute, 100, after)
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(batch))
		for _, trip := range batch {
			if seen[trip.ID] {
				t.Fatalf("trip %s was read twice", trip.ID)
			}
			if after != nil && (!trip.LastActivityAt.Equal(after.LastActivityAt) || bytes.Compare(trip.ID[:], after.ID[:]) <= 0) {
				t.Fatal("equal timestamp cursor did not advance by ID")
			}
			seen[trip.ID] = true
			after = &tripdomain.StaleCursor{LastActivityAt: trip.LastActivityAt, ID: trip.ID}
		}
		if len(batch) < 100 {
			break
		}
	}
	if len(seen) != 250 || !slices.Equal(sizes, []int{100, 100, 50}) {
		t.Fatalf("read %d trips in batches %v", len(seen), sizes)
	}
}

func TestStaleContinuationUsesIndex(t *testing.T) {
	pool := newStaleTestPool(t)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO trips (id, user_id, driver_id, start_latitude, start_longitude,
		end_latitude, end_longitude, price, status, started_at)
		SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), 0, 0, 0, 0, 0,
		'active', now() - CASE WHEN n <= 200 THEN interval '1 day' ELSE interval '1 second' END
		FROM generate_series(1, 40000) AS sample(n);
		ANALYZE trips`); err != nil {
		t.Fatal(err)
	}
	repo := triprepo.NewRepository(pool, 3*time.Second)
	first, err := repo.ListStale(t.Context(), time.Minute, 100, nil)
	if err != nil || len(first) != 100 {
		t.Fatalf("first batch size = %d, error = %v", len(first), err)
	}
	last := first[len(first)-1]
	rows, err := pool.Query(t.Context(), `
		EXPLAIN (ANALYZE, BUFFERS)
		SELECT id, driver_id, COALESCE(last_position_at, started_at)
		FROM trips WHERE status = 'active'
		AND COALESCE(last_position_at, started_at) < now() - interval '60 seconds'
		AND (COALESCE(last_position_at, started_at), id) > ($1::timestamptz, $2::uuid)
		ORDER BY COALESCE(last_position_at, started_at), id LIMIT 100`, last.LastActivityAt, last.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(lines, "\n")
	t.Log("Continuation query on 40000 trips, after the first 100:\n" + plan)
	if !strings.Contains(plan, "Index Scan using trips_active_position_age_idx") {
		t.Fatal("continuation query did not use the stale trip index")
	}
}
