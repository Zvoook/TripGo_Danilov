package kafka

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

func TestCompletedRecordUsesTripKeyHeadersAndBody(t *testing.T) {
	started := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	finished := started.Add(18 * time.Minute)
	occurred := finished
	eventID := uuid.MustParse("9f1d2c8e-4b3a-4c1f-8e2d-77c0b5a1e934")
	trip := tripdomain.Trip{
		ID:         uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111"),
		UserID:     uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c"),
		DriverID:   uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		Price:      1450,
		StartedAt:  started,
		FinishedAt: &finished,
	}
	record, err := completedRecord("trip.events.v1", trip, eventID, occurred)
	if err != nil {
		t.Fatal(err)
	}
	if string(record.Key) != trip.ID.String() || record.Topic != "trip.events.v1" {
		t.Fatalf("record key = %s topic = %s", record.Key, record.Topic)
	}
	headers := headerMap(record.Headers)
	if headers["event_type"] != completedEventType || headers["event_id"] != eventID.String() || headers["content-type"] != "application/json" {
		t.Fatalf("headers = %+v", headers)
	}
	var body tripCompleted
	if err := json.Unmarshal(record.Value, &body); err != nil {
		t.Fatal(err)
	}
	if body.EventID != eventID.String() || body.EventType != completedEventType || body.TripID != trip.ID.String() {
		t.Fatalf("body ids = %+v", body)
	}
	if body.Price != 1450 || !body.StartedAt.Equal(started) || !body.FinishedAt.Equal(finished) || !body.OccurredAt.Equal(occurred) {
		t.Fatalf("body = %+v", body)
	}
	if body.UserID != trip.UserID.String() || body.DriverID != trip.DriverID.String() {
		t.Fatalf("participants = %+v", body)
	}
}

func TestCompletedRecordRejectsMissingFinishTime(t *testing.T) {
	occurred := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	_, err := completedRecord("trip.events.v1", tripdomain.Trip{ID: uuid.New()}, uuid.New(), occurred)
	if err == nil {
		t.Fatal("missing finished_at was accepted")
	}
}

func TestRecordCarrierInjectsTraceparent(t *testing.T) {
	provider := sdktrace.NewTracerProvider()
	ctx, span := provider.Tracer("test").Start(context.Background(), "publish", trace.WithSpanKind(trace.SpanKindProducer))
	record := &kgo.Record{Headers: []kgo.RecordHeader{{Key: "event_type", Value: []byte(completedEventType)}}}
	carrier := recordCarrier{record}
	propagation.TraceContext{}.Inject(ctx, carrier)
	span.End()

	if !strings.Contains(carrier.Get("traceparent"), span.SpanContext().TraceID().String()) {
		t.Fatalf("traceparent = %q", carrier.Get("traceparent"))
	}
	if carrier.Get("event_type") != completedEventType {
		t.Fatal("existing header was overwritten")
	}
}

func headerMap(headers []kgo.RecordHeader) map[string]string {
	result := make(map[string]string, len(headers))
	for _, header := range headers {
		result[header.Key] = string(header.Value)
	}
	return result
}
