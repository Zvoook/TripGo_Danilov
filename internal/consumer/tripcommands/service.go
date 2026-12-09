//go:generate go tool mockgen -source=service.go -destination=service_mock_test.go -package=tripcommands -mock_names=source=MockSource,publisher=MockPublisher

package tripcommands

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
)

type source interface {
	Poll(context.Context) ([]kafka.Record, error)
	Commit(context.Context, kafka.Record) error
	Rewind(kafka.Record)
	Release()
}

type publisher interface {
	Publish(context.Context, kafka.Record) error
}

type Service struct {
	source    source
	publish   publisher
	handler   *Handler
	dlqTopic  string
	logger    *slog.Logger
	consumed  metric.Int64Counter
	tracer    trace.Tracer
	propagate propagation.TextMapPropagator
	retryWait time.Duration
	timeout   time.Duration
	now       func() time.Time
}

func NewService(
	source source,
	publish publisher,
	handler *Handler,
	dlqTopic string,
	logger *slog.Logger,
	meter metric.Meter,
	provider trace.TracerProvider,
	timeout time.Duration,
) (*Service, error) {
	consumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	if provider == nil {
		provider = tracenoop.NewTracerProvider()
	}
	return &Service{
		source:    source,
		publish:   publish,
		handler:   handler,
		dlqTopic:  dlqTopic,
		logger:    logger,
		consumed:  consumed,
		tracer:    provider.Tracer("trip-service"),
		propagate: propagation.TraceContext{},
		retryWait: time.Second,
		timeout:   timeout,
		now:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// Run читает команды, пока не закроют ctx. Текущее сообщение дорабатывается
// на контексте, который не отменяется вместе с остановкой.
func (s *Service) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		records, err := s.source.Poll(ctx)
		if ctx.Err() != nil {
			s.source.Release()
			return
		}
		if err != nil {
			s.source.Release()
			s.logger.WarnContext(ctx, "poll commands failed", "error", err)
			if !sleep(ctx, s.retryWait) {
				return
			}
			continue
		}
		if err := s.handlePartitions(ctx, records); err != nil {
			// Сбойная партиция уже возвращена к необработанному сообщению.
			// Пауза нужна при недоступности DLQ или коммита, а не для ретрая usecase.
			s.source.Release()
			s.logger.ErrorContext(ctx, "command partition stalled", "error", err)
			if !sleep(ctx, s.retryWait) {
				return
			}
			continue
		}
		s.source.Release()
	}
}

func (s *Service) handlePartitions(ctx context.Context, records []kafka.Record) error {
	groups := map[int32][]kafka.Record{}
	order := make([]int32, 0)
	for _, record := range records {
		if _, ok := groups[record.Partition]; !ok {
			order = append(order, record.Partition)
		}
		groups[record.Partition] = append(groups[record.Partition], record)
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(order))
	failed := make(chan kafka.Record, len(order))
	for _, partition := range order {
		wg.Add(1)
		go func(batch []kafka.Record) {
			defer wg.Done()
			for _, record := range batch {
				if ctx.Err() != nil {
					return
				}
				if err := s.handleOne(ctx, record); err != nil {
					failed <- record
					errs <- err
					return
				}
			}
		}(groups[partition])
	}
	wg.Wait()
	close(failed)
	// SetOffsets нельзя вызывать параллельно с коммитом другой партиции.
	for record := range failed {
		s.source.Rewind(record)
	}
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) handleOne(ctx context.Context, record kafka.Record) error {
	msgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.timeout)
	defer cancel()
	msgCtx = s.propagate.Extract(msgCtx, kafka.MapCarrier(record.Headers))
	msgCtx, span := s.tracer.Start(msgCtx, "consume",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.destination.name", record.Topic)),
	)
	defer span.End()

	outcome := s.handler.Handle(msgCtx, record)
	switch outcome.Result {
	case resultOK, resultDuplicate:
		if err := s.source.Commit(msgCtx, record); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "commit failed")
			return err
		}
		s.count(msgCtx, outcome.Result)
		return nil
	default:
		s.logger.ErrorContext(msgCtx, "command sent to dlq",
			"reason", outcome.Reason,
			"error", outcome.Cause,
			"topic", record.Topic,
			"partition", record.Partition,
			"offset", record.Offset,
		)
		dlq := dlqRecord(s.dlqTopic, record, outcome, s.now())
		if err := s.publish.Publish(msgCtx, dlq); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "dlq publish failed")
			return err
		}
		if err := s.source.Commit(msgCtx, record); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "commit failed")
			return err
		}
		s.count(msgCtx, resultDLQ)
		return nil
	}
}

func (s *Service) count(ctx context.Context, result string) {
	s.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func dlqRecord(topic string, record kafka.Record, outcome Outcome, occurred time.Time) kafka.Record {
	headers := make(map[string]string, len(record.Headers)+6)
	for key, value := range record.Headers {
		headers[key] = value
	}
	message := ""
	if outcome.Cause != nil {
		message = outcome.Cause.Error()
	}
	headers["dlq.reason"] = outcome.Reason
	headers["dlq.error"] = message
	headers["dlq.original_topic"] = record.Topic
	headers["dlq.original_partition"] = strconv.Itoa(int(record.Partition))
	headers["dlq.original_offset"] = strconv.FormatInt(record.Offset, 10)
	headers["dlq.occurred_at"] = occurred.Format(time.RFC3339)
	return kafka.Record{
		Topic:   topic,
		Key:     record.Key,
		Value:   record.Value,
		Headers: headers,
	}
}

func sleep(ctx context.Context, wait time.Duration) bool {
	if wait <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
