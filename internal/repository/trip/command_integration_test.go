//go:build integration

package trip_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/postgres"
	triprepo "github.com/Zvoook/TripGo_Danilov/internal/repository/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/create"
)

type heldCreator struct {
	inner    *create.Usecase
	inserted chan struct{}
	release  chan struct{}
}

func (c heldCreator) Create(ctx context.Context, input tripdomain.CreateInput) (tripdomain.Trip, error) {
	trip, err := c.inner.Create(ctx, input)
	if err == nil {
		close(c.inserted)
		<-c.release
	}
	return trip, err
}

func TestConcurrentCommandCreatesOneTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := triprepo.NewRepository(pool, 5*time.Second)
	tx := postgres.NewTxManager(pool, 5*time.Second, slog.New(slog.DiscardHandler))
	commandID := uuid.New()
	input := tripdomain.CreateInput{UserID: uuid.New(), DriverID: uuid.New(), StartLatitude: 1, StartLongitude: 2, EndLatitude: 3, EndLongitude: 4, Price: 100}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		cleanupPool, err := pgxpool.New(cleanup, os.Getenv("DATABASE_URL"))
		if err != nil {
			t.Error(err)
			return
		}
		defer cleanupPool.Close()
		if _, err := cleanupPool.Exec(cleanup, "DELETE FROM processed_commands WHERE command_id = $1", commandID); err != nil {
			t.Error(err)
		}
		if _, err := cleanupPool.Exec(cleanup, "DELETE FROM trips WHERE user_id = $1", input.UserID); err != nil {
			t.Error(err)
		}
	})
	inserted, release := make(chan struct{}), make(chan struct{})
	uc := command.New(heldCreator{create.New(repo, tx, 5*time.Second), inserted, release}, repo, tx, 8*time.Second)
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { _, err := uc.Execute(ctx, commandID, input); first <- err }()
	select {
	case <-inserted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() { _, err := uc.Execute(ctx, commandID, input); second <- err }()
	// Wait until the second real transaction is waiting on the first one.
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&count)
		if err != nil {
			close(release)
			t.Fatal(err)
		}
		if count > 0 {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			close(release)
			t.Fatal(ctx.Err())
		}
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; !errors.Is(err, command.ErrDuplicate) {
		t.Fatalf("second delivery = %v, want duplicate", err)
	}
	var trips, commands int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE user_id = $1", input.UserID).Scan(&trips); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id = $1", commandID).Scan(&commands); err != nil {
		t.Fatal(err)
	}
	if trips != 1 || commands != 1 {
		t.Fatalf("trips=%d, inbox=%d", trips, commands)
	}
}
