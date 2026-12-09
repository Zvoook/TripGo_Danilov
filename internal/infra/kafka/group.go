package kafka

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Group читает команды и коммитит оффсет только когда это просят.
type Group struct {
	client  *kgo.Client
	timeout time.Duration

	mu           sync.Mutex
	partitionLag map[int32]int64
}

func NewGroup(brokers []string, group, topic string, timeout time.Duration) (*Group, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}
	return &Group{client: client, timeout: timeout, partitionLag: map[int32]int64{}}, nil
}

// Rewind вызывается до Release: партиция ещё принадлежит этому consumer.
// Следующий Poll снова отдаст сообщение, которое не удалось завершить.
func (g *Group) Rewind(record Record) {
	g.client.SetOffsets(map[string]map[int32]kgo.EpochOffset{
		record.Topic: {record.Partition: {Epoch: -1, Offset: record.Offset}},
	})
}

func (g *Group) Close() {
	g.client.AllowRebalance()
	g.client.Close()
}

func (g *Group) Release() {
	g.client.AllowRebalance()
}

func (g *Group) Lag() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	var sum int64
	for _, lag := range g.partitionLag {
		sum += lag
	}
	return sum
}

func (g *Group) Poll(ctx context.Context) ([]Record, error) {
	fetches := g.client.PollFetches(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	records := make([]Record, 0)
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if partition.Err != nil || len(partition.Records) == 0 {
			return
		}
		g.note(partition.Partition, partition.HighWatermark, partition.Records[0].Offset)
		for _, record := range partition.Records {
			copied := recordFrom(record)
			copied.HighWatermark = partition.HighWatermark
			records = append(records, copied)
		}
	})
	if err := fetches.Err(); err != nil && len(records) == 0 {
		return nil, err
	}
	return records, nil
}

func (g *Group) Commit(ctx context.Context, record Record) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	raw := record.raw
	if raw == nil {
		raw = &kgo.Record{Topic: record.Topic, Partition: record.Partition, Offset: record.Offset}
	}
	if err := g.client.CommitRecords(ctx, raw); err != nil {
		return fmt.Errorf("commit offset: %w", err)
	}
	if record.HighWatermark > 0 {
		g.note(record.Partition, record.HighWatermark, record.Offset+1)
	}
	return nil
}

func (g *Group) note(partition int32, high, next int64) {
	lag := high - next
	if lag < 0 {
		lag = 0
	}
	g.mu.Lock()
	g.partitionLag[partition] = lag
	g.mu.Unlock()
}
