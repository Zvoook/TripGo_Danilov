//go:build integration

package container_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/Zvoook/TripGo_Danilov/internal/consumer/tripcommands"
	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/postgres"
	triprepo "github.com/Zvoook/TripGo_Danilov/internal/repository/trip"
	commanduc "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
	createuc "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/create"
)

// Команда в настоящий топик брокера создаёт строку поездки.
// Группа уникальная, чтобы тест не забирал партиции у работающего сервиса.
func TestCommandFromBrokerCreatesTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Fatal("DATABASE_URL is required")
	}
	brokers := brokerList(t)
	topic := envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	dlq := envOr("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq")

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.DiscardHandler)
	repository := triprepo.NewRepository(pool, 3*time.Second)
	transactions := postgres.NewTxManager(pool, 3*time.Second, logger)
	commands := commanduc.New(
		createuc.New(repository, transactions, 10*time.Second),
		repository,
		transactions,
		10*time.Second,
	)
	meter := noop.NewMeterProvider().Meter("test")
	producer, err := kafka.NewProducer(brokers, "trip.events.v1", 5*time.Second, logger, meter, nil)
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	group, err := kafka.NewGroup(brokers, "trip-service-it-"+uuid.NewString(), topic, 5*time.Second)
	if err != nil {
		producer.Close()
		pool.Close()
		t.Fatal(err)
	}

	service, err := tripcommands.NewService(group, producer, tripcommands.NewHandler(commands), dlq, logger, meter, nil, 10*time.Second)
	if err != nil {
		group.Close()
		producer.Close()
		pool.Close()
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(runCtx)
	}()

	commandID := uuid.New()
	driverID := uuid.New()
	userID := uuid.New()
	t.Cleanup(func() {
		stop()
		<-done
		cleanup, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancelCleanup()
		_, _ = pool.Exec(cleanup, "DELETE FROM trips WHERE driver_id = $1", driverID)
		group.Close()
		producer.Close()
		pool.Close()
	})

	payload, err := json.Marshal(map[string]any{
		"command_id":  commandID.String(),
		"user_id":     userID.String(),
		"driver_id":   driverID.String(),
		"start_point": map[string]float64{"latitude": 59.93, "longitude": 30.31},
		"end_point":   map[string]float64{"latitude": 59.92, "longitude": 30.36},
		"price":       1450,
		"issued_at":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Publish(ctx, kafka.Record{
		Topic:   topic,
		Key:     []byte(driverID.String()),
		Value:   payload,
		Headers: map[string]string{"content-type": "application/json"},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(30 * time.Second)
	var tripID uuid.UUID
	for {
		err = pool.QueryRow(ctx, "SELECT trip_id FROM processed_commands WHERE command_id = $1", commandID).Scan(&tripID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatalf("command %s was not stored: %v", commandID, err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}

	var gotDriver uuid.UUID
	var price int64
	var status string
	var stored int
	if err := pool.QueryRow(ctx, "SELECT driver_id, price, status FROM trips WHERE id = $1", tripID).Scan(&gotDriver, &price, &status); err != nil {
		t.Fatal(err)
	}
	if gotDriver != driverID || price != 1450 || status != string(tripdomain.StatusActive) {
		t.Fatalf("trip driver=%s price=%d status=%s", gotDriver, price, status)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id = $1", commandID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("stored commands = %d", stored)
	}
}

func brokerList(t *testing.T) []string {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("BROKER_BROKERS"))
	if raw == "" {
		t.Fatal("BROKER_BROKERS is required")
	}
	parts := strings.Split(raw, ",")
	brokers := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			t.Fatal("BROKER_BROKERS contains an empty address")
		}
		brokers = append(brokers, part)
	}
	return brokers
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
