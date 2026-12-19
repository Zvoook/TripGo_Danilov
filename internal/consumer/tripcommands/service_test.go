package tripcommands

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
)

func testService(t *testing.T) (*Service, *MockSource, *MockPublisher, *MockCreator) {
	t.Helper()
	ctrl := gomock.NewController(t)
	source, publisher, creator := NewMockSource(ctrl), NewMockPublisher(ctrl), NewMockCreator(ctrl)
	s, err := NewService(source, publisher, NewHandler(creator), "trip.commands.v1.dlq", slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s.retryWait = 0
	return s, source, publisher, creator
}

func TestPoisonGoesToDLQAndNextCommandIsProcessed(t *testing.T) {
	s, source, publisher, creator := testService(t)
	bad := kafka.Record{Topic: "trip.commands.v1", Partition: 0, Offset: 4, Key: []byte("driver"), Value: []byte("not-json"), Headers: map[string]string{"content-type": "application/json"}}
	good := kafka.Record{Topic: bad.Topic, Partition: 0, Offset: 5, Value: commandPayload(t, uuid.New(), 1)}
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, dlq kafka.Record) error {
		if string(dlq.Value) != string(bad.Value) || string(dlq.Key) != string(bad.Key) {
			t.Error("original message changed")
		}
		for key, value := range map[string]string{"dlq.reason": "invalid_json", "dlq.original_topic": bad.Topic, "dlq.original_partition": "0", "dlq.original_offset": "4", "content-type": "application/json"} {
			if dlq.Headers[key] != value {
				t.Errorf("%s = %q", key, dlq.Headers[key])
			}
		}
		if dlq.Headers["dlq.error"] == "" || dlq.Headers["dlq.occurred_at"] == "" {
			t.Error("missing dlq metadata")
		}
		return nil
	})
	gomock.InOrder(source.EXPECT().Commit(gomock.Any(), bad).Return(nil), source.EXPECT().Commit(gomock.Any(), good).Return(nil))
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, nil)
	if _, err := s.handleBatch(t.Context(), []kafka.Record{bad, good}); err != nil {
		t.Fatal(err)
	}
}

func TestFailedPartitionIsRewoundBeforeNextPoll(t *testing.T) {
	for _, stage := range []string{"dlq", "commit"} {
		t.Run(stage, func(t *testing.T) {
			s, source, publisher, creator := testService(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := kafka.Record{Topic: "trip.commands.v1", Partition: 0, Offset: 8, Value: []byte("{")}
			later := kafka.Record{Topic: first.Topic, Partition: 0, Offset: 9, Value: commandPayload(t, uuid.New(), 1)}
			var mu sync.Mutex
			paused := false
			source.EXPECT().Pause(gomock.Any()).Do(func(kafka.Record) { mu.Lock(); paused = true; mu.Unlock() }).AnyTimes()
			source.EXPECT().Resume(gomock.Any()).Do(func(kafka.Record) { mu.Lock(); paused = false; mu.Unlock() }).AnyTimes()
			source.EXPECT().Poll(ctx).DoAndReturn(func(context.Context) ([]kafka.Record, error) {
				mu.Lock()
				defer mu.Unlock()
				if paused {
					return nil, nil
				}
				return []kafka.Record{first, later}, nil
			}).AnyTimes()
			failure := errors.New("broker unavailable")
			if stage == "dlq" {
				gomock.InOrder(publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(failure), publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil))
			} else {
				publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).Times(2)
				source.EXPECT().Commit(gomock.Any(), first).Return(failure)
			}
			gomock.InOrder(
				source.EXPECT().Rewind(first),
				source.EXPECT().Commit(gomock.Any(), first).Return(nil),
				source.EXPECT().Commit(gomock.Any(), later).DoAndReturn(func(context.Context, kafka.Record) error { cancel(); return nil }),
			)
			source.EXPECT().Release().AnyTimes()
			creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, nil)
			s.Run(ctx)
		})
	}
}

func TestShutdownFinishesOnlyCurrentMessage(t *testing.T) {
	s, source, _, creator := testService(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := kafka.Record{Value: commandPayload(t, uuid.New(), 1)}
	second := kafka.Record{Offset: 1, Value: commandPayload(t, uuid.New(), 1)}
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(msg context.Context, _ uuid.UUID, _ tripdomain.CreateInput) (tripdomain.Trip, error) {
		cancel()
		if msg.Err() != nil {
			t.Error("current message was cancelled")
		}
		return tripdomain.Trip{}, nil
	})
	source.EXPECT().Commit(gomock.Any(), first).Return(nil)
	if _, err := s.handleBatch(ctx, []kafka.Record{first, second}); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateAndTraceContext(t *testing.T) {
	s, source, _, creator := testService(t)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(t.Context()) })
	ctx, parent := provider.Tracer("test").Start(t.Context(), "publish")
	headers := map[string]string{}
	propagation.TraceContext{}.Inject(ctx, propagation.MapCarrier(headers))
	parent.End()
	s.tracer = provider.Tracer("test")
	record := kafka.Record{Value: commandPayload(t, uuid.New(), 1), Headers: headers}
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, command.ErrDuplicate)
	source.EXPECT().Commit(gomock.Any(), record).Return(nil)
	if err := s.handleOne(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	spans := recorder.Ended()
	if len(spans) != 2 || spans[1].Parent().TraceID() != parent.SpanContext().TraceID() {
		t.Fatal("trace context lost")
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

func TestCurrentMessageHasDeadline(t *testing.T) {
	s, source, _, creator := testService(t)
	record := kafka.Record{Value: commandPayload(t, uuid.New(), 1)}
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ tripdomain.CreateInput) (tripdomain.Trip, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > s.timeout {
			t.Error("message has no bounded deadline")
		}
		return tripdomain.Trip{}, nil
	})
	source.EXPECT().Commit(gomock.Any(), record).DoAndReturn(func(ctx context.Context, _ kafka.Record) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("commit has no deadline")
		}
		return nil
	})
	if err := s.handleOne(t.Context(), record); err != nil {
		t.Fatal(err)
	}
}

func TestRunReadsNextBatchWhileOtherPartitionIsBlocked(t *testing.T) {
	s, source, _, creator := testService(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slowID, firstID, nextID := uuid.New(), uuid.New(), uuid.New()
	topic := "commands"
	slow := kafka.Record{Topic: topic, Partition: 0, Value: commandPayload(t, slowID, 1)}
	first := kafka.Record{Topic: topic, Partition: 1, Value: commandPayload(t, firstID, 1)}
	next := kafka.Record{Topic: topic, Partition: 1, Offset: 1, Value: commandPayload(t, nextID, 1)}
	var mu sync.Mutex
	paused := map[int32]bool{}
	polled := false
	nextPolled := false
	source.EXPECT().Pause(gomock.Any()).Do(func(r kafka.Record) { mu.Lock(); paused[r.Partition] = true; mu.Unlock() }).AnyTimes()
	source.EXPECT().Resume(gomock.Any()).Do(func(r kafka.Record) { mu.Lock(); paused[r.Partition] = false; mu.Unlock() }).AnyTimes()
	source.EXPECT().Poll(ctx).DoAndReturn(func(context.Context) ([]kafka.Record, error) {
		mu.Lock()
		defer mu.Unlock()
		if !polled {
			polled = true
			return []kafka.Record{slow, first}, nil
		}
		if !paused[1] && !nextPolled {
			nextPolled = true
			return []kafka.Record{next}, nil
		}
		return nil, nil
	}).AnyTimes()
	source.EXPECT().Release().AnyTimes()
	release := make(chan struct{})
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unlock()
	slowStarted := make(chan struct{})
	nextProcessed := make(chan struct{})
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, _ tripdomain.CreateInput) (tripdomain.Trip, error) {
		if id == slowID {
			close(slowStarted)
			<-release
		}
		if id == nextID {
			close(nextProcessed)
		}
		return tripdomain.Trip{}, nil
	}).Times(3)
	var commits atomic.Int32
	source.EXPECT().Commit(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, kafka.Record) error {
		if commits.Add(1) == 3 {
			cancel()
		}
		return nil
	}).Times(3)
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	receive(t, slowStarted)
	receive(t, nextProcessed)
	// The second batch from partition 1 completed before releasing partition 0.
	unlock()
	receive(t, done)
}
