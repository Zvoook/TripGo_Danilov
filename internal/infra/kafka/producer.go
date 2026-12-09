package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

const completedEventType = "trip.completed"

type tripCompleted struct {
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     string    `json:"trip_id"`
	UserID     string    `json:"user_id"`
	DriverID   string    `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Producer struct {
	client      *kgo.Client
	timeout     time.Duration
	eventsTopic string
	tracer      trace.Tracer
	propagator  propagation.TextMapPropagator
	duration    metric.Float64Histogram
	published   metric.Int64Counter
	logger      *slog.Logger
}

func NewProducer(
	brokers []string,
	eventsTopic string,
	timeout time.Duration,
	logger *slog.Logger,
	meter metric.Meter,
	provider trace.TracerProvider,
) (*Producer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka producer: %w", err)
	}
	duration, err := meter.Float64Histogram(
		"messaging.publish.duration",
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("create publish histogram: %w", err)
	}
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("create published counter: %w", err)
	}
	if provider == nil {
		provider = tracenoop.NewTracerProvider()
	}
	return &Producer{
		client:      client,
		timeout:     timeout,
		eventsTopic: eventsTopic,
		tracer:      provider.Tracer("trip-service"),
		propagator:  propagation.TraceContext{},
		duration:    duration,
		published:   published,
		logger:      logger,
	}, nil
}

func (p *Producer) Close() {
	p.client.Close()
}

// PublishTripCompleted ставит событие после того, как поездка уже завершена в базе.
// Ошибка брокера не должна отменять этот факт: между коммитом и publish событие можно потерять.
func (p *Producer) PublishTripCompleted(ctx context.Context, trip tripdomain.Trip) error {
	record, err := completedRecord(p.eventsTopic, trip, uuid.New(), time.Now().UTC())
	if err != nil {
		p.count(ctx, "error")
		p.logger.ErrorContext(ctx, "encode trip completed event", "error", err, "trip_id", trip.ID.String())
		return err
	}

	ctx, span := p.tracer.Start(ctx, "publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", p.eventsTopic)),
	)
	defer span.End()
	p.propagator.Inject(ctx, recordCarrier{record})

	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.timeout)
	defer cancel()
	start := time.Now()
	err = p.client.ProduceSync(publishCtx, record).FirstErr()
	p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("messaging.destination.name", p.eventsTopic),
	))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		p.count(ctx, "error")
		p.logger.ErrorContext(ctx, "publish trip completed event", "error", err, "trip_id", trip.ID.String())
		return fmt.Errorf("publish trip completed: %w", err)
	}
	p.count(ctx, "ok")
	return nil
}

// Publish отправляет уже собранное сообщение. Так в DLQ уезжает исходное тело.
func (p *Producer) Publish(ctx context.Context, record Record) error {
	publishCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	message := record.kgoRecord(record.Topic)
	if err := p.client.ProduceSync(publishCtx, message).FirstErr(); err != nil {
		return fmt.Errorf("publish %s: %w", record.Topic, err)
	}
	return nil
}

func (p *Producer) count(ctx context.Context, result string) {
	p.published.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", completedEventType),
		attribute.String("result", result),
	))
}

func completedRecord(topic string, trip tripdomain.Trip, eventID uuid.UUID, occurred time.Time) (*kgo.Record, error) {
	if trip.FinishedAt == nil || trip.FinishedAt.IsZero() {
		return nil, fmt.Errorf("completed trip must have finished_at")
	}
	body, err := json.Marshal(tripCompleted{
		EventID:    eventID.String(),
		EventType:  completedEventType,
		TripID:     trip.ID.String(),
		UserID:     trip.UserID.String(),
		DriverID:   trip.DriverID.String(),
		Price:      trip.Price,
		StartedAt:  trip.StartedAt.UTC(),
		FinishedAt: trip.FinishedAt.UTC(),
		OccurredAt: occurred.UTC(),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal trip completed: %w", err)
	}
	return &kgo.Record{
		Topic: topic,
		Key:   []byte(trip.ID.String()),
		Value: body,
		Headers: []kgo.RecordHeader{
			{Key: "event_type", Value: []byte(completedEventType)},
			{Key: "event_id", Value: []byte(eventID.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	}, nil
}
