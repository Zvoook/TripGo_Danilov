//go:build integration

package kafka

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestLagRefreshesWithoutPollAndDropsRevokedPartitions(t *testing.T) {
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
	topic := "review-lag-" + uuid.NewString()
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: topic, NumPartitions: 2, ReplicationFactor: 1}}
	if response, err := create.RequestWith(ctx, client); err != nil || response.Topics[0].ErrorCode != 0 {
		t.Fatalf("create topic: %v, %v", response, err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		remove := kmsg.NewPtrDeleteTopicsRequest()
		remove.TopicNames = []string{topic}
		_, _ = remove.RequestWith(cleanup, client)
	})
	group, err := NewGroup(brokers, "review-"+uuid.NewString(), topic, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	produce := func(partition int32) {
		t.Helper()
		if err := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Partition: partition, Value: []byte("command")}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce(0)
	var first Record
	for first.Topic == "" {
		records, err := group.Poll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(records) > 0 {
			first = records[0]
		}
		group.Release()
	}
	if err := group.Commit(ctx, first); err != nil {
		t.Fatal(err)
	}
	for _, partition := range []int32{0, 0, 1, 1} {
		produce(partition)
	}
	// No further Poll: lag must see new records directly at the broker.
	if lag, err := group.Lag(ctx); err != nil || lag != 4 {
		t.Fatalf("lag=%d, error=%v, want 4", lag, err)
	}
	if err := group.Commit(ctx, Record{Topic: topic, Partition: 0, Offset: 2}); err != nil {
		t.Fatal(err)
	}
	if lag, err := group.Lag(ctx); err != nil || lag != 2 {
		t.Fatalf("lag=%d, error=%v, want 2", lag, err)
	}
	group.revoke(ctx, nil, map[string][]int32{topic: {1}})
	if lag, err := group.Lag(ctx); err != nil || lag != 0 {
		t.Fatalf("revoked lag=%d, error=%v, want 0", lag, err)
	}
}
