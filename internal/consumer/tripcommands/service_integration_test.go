//go:build integration

package tripcommands

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
)

type observedGroup struct {
	*kafka.Group
	commits chan kafka.Record
}

func (g observedGroup) Commit(ctx context.Context, record kafka.Record) error {
	if err := g.Group.Commit(ctx, record); err != nil {
		return err
	}
	g.commits <- record
	return nil
}

func TestBrokerReadsFreePartitionWhileAnotherIsBlocked(t *testing.T) {
	brokers := strings.Split(os.Getenv("BROKER_BROKERS"), ",")
	if brokers[0] == "" {
		t.Fatal("BROKER_BROKERS is required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	topic := "review-partitions-" + uuid.NewString()
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: topic, NumPartitions: 2, ReplicationFactor: 1}}
	if response, err := create.RequestWith(ctx, client); err != nil || response.Topics[0].ErrorCode != 0 {
		t.Fatalf("create topic: %v, %v", response, err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		remove := kmsg.NewPtrDeleteTopicsRequest()
		remove.TopicNames = []string{topic}
		_, _ = remove.RequestWith(cleanup, client)
	})
	group, err := kafka.NewGroup(brokers, uuid.NewString(), topic, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(group.Close)
	source := observedGroup{Group: group, commits: make(chan kafka.Record, 8)}
	ctrl := gomock.NewController(t)
	creator := NewMockCreator(ctrl)
	slowID := uuid.New()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release) }) }
	creator.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, _ tripdomain.CreateInput) (tripdomain.Trip, error) {
		if id == slowID {
			close(started)
			<-release
		}
		return tripdomain.Trip{}, nil
	}).Times(3)
	service, err := NewService(source, NewMockPublisher(ctrl), NewHandler(creator), "unused-dlq", slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), nil, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { service.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("consumer did not stop")
		}
	})
	produce := func(partition int32, id uuid.UUID) {
		t.Helper()
		if err := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Partition: partition, Value: commandPayload(t, id, 1)}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce(0, slowID)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for offset := int64(0); offset < 2; offset++ {
		produce(1, uuid.New())
		select {
		case record := <-source.commits:
			if record.Partition != 1 || record.Offset != offset {
				t.Fatalf("unexpected commit: %+v", record)
			}
		case <-ctx.Done():
			t.Fatal("free partition stalled behind slow partition")
		}
	}
	unlock()
	select {
	case record := <-source.commits:
		if record.Partition != 0 {
			t.Fatalf("unexpected final commit: %+v", record)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
