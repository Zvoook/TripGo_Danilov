package kafka

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Group читает команды и коммитит оффсет только когда это просят.
type Group struct {
	client  *kgo.Client
	timeout time.Duration
	group   string

	mu       sync.Mutex
	assigned map[string]map[int32]bool
	offsetMu sync.Mutex
}

func NewGroup(brokers []string, group, topic string, timeout time.Duration) (*Group, error) {
	g := &Group{timeout: timeout, group: group, assigned: make(map[string]map[int32]bool)}
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.OnPartitionsAssigned(g.assign),
		kgo.OnPartitionsRevoked(g.revoke),
		kgo.OnPartitionsLost(g.revoke),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}
	g.client = client
	return g, nil
}

// Rewind вызывается до Release: партиция ещё принадлежит этому consumer.
// Следующий Poll снова отдаст сообщение, которое не удалось завершить.
func (g *Group) Rewind(record Record) {
	g.offsetMu.Lock()
	defer g.offsetMu.Unlock()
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

func (g *Group) Pause(record Record) {
	g.client.PauseFetchPartitions(map[string][]int32{record.Topic: {record.Partition}})
}

func (g *Group) Resume(record Record) {
	g.client.ResumeFetchPartitions(map[string][]int32{record.Topic: {record.Partition}})
}

func (g *Group) assign(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for topic, ids := range partitions {
		if g.assigned[topic] == nil {
			g.assigned[topic] = make(map[int32]bool)
		}
		for _, id := range ids {
			g.assigned[topic][id] = true
		}
	}
}

func (g *Group) revoke(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for topic, ids := range partitions {
		for _, id := range ids {
			delete(g.assigned[topic], id)
		}
	}
}

// Lag запрашивает конец лога независимо от Poll. Учитываются только свои партиции.
func (g *Group) Lag(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	request := kmsg.NewPtrListOffsetsRequest()
	g.mu.Lock()
	for topic, partitions := range g.assigned {
		item := kmsg.NewListOffsetsRequestTopic()
		item.Topic = topic
		for id := range partitions {
			part := kmsg.NewListOffsetsRequestTopicPartition()
			part.Partition = id
			part.Timestamp = -1
			item.Partitions = append(item.Partitions, part)
		}
		if len(item.Partitions) > 0 {
			request.Topics = append(request.Topics, item)
		}
	}
	g.mu.Unlock()
	if len(request.Topics) == 0 {
		return 0, nil
	}
	responses := g.client.RequestSharded(ctx, request)
	committed, err := g.committedOffsets(ctx)
	if err != nil {
		return 0, err
	}
	var sum int64
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, shard := range responses {
		if shard.Err != nil {
			return 0, fmt.Errorf("fetch consumer lag: %w", shard.Err)
		}
		response := shard.Resp.(*kmsg.ListOffsetsResponse)
		for _, topic := range response.Topics {
			for _, part := range topic.Partitions {
				if !g.assigned[topic.Topic][part.Partition] {
					continue
				}
				if err := kerr.ErrorForCode(part.ErrorCode); err != nil {
					return 0, fmt.Errorf("fetch partition end: %w", err)
				}
				next := committed[topic.Topic][part.Partition]
				if next < 0 {
					next = 0
				}
				if part.Offset > next {
					sum += part.Offset - next
				}
			}
		}
	}
	return sum, nil
}

func (g *Group) Poll(ctx context.Context) ([]Record, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	fetches := g.client.PollRecords(pollCtx, 8)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	records := make([]Record, 0)
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if partition.Err != nil || len(partition.Records) == 0 {
			return
		}
		for _, record := range partition.Records {
			copied := recordFrom(record)
			copied.HighWatermark = partition.HighWatermark
			records = append(records, copied)
		}
	})
	if err := fetches.Err(); err != nil && len(records) == 0 && pollCtx.Err() == nil {
		return nil, err
	}
	return records, nil
}

func (g *Group) Commit(ctx context.Context, record Record) error {
	g.offsetMu.Lock()
	defer g.offsetMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	raw := record.raw
	if raw == nil {
		raw = &kgo.Record{Topic: record.Topic, Partition: record.Partition, Offset: record.Offset}
	}
	if err := g.client.CommitRecords(ctx, raw); err != nil {
		return fmt.Errorf("commit offset: %w", err)
	}
	return nil
}

func (g *Group) committedOffsets(ctx context.Context) (map[string]map[int32]int64, error) {
	request := kmsg.NewPtrOffsetFetchRequest()
	request.Group = g.group
	request.Groups = []kmsg.OffsetFetchRequestGroup{{Group: g.group}}
	response, err := request.RequestWith(ctx, g.client)
	if err != nil {
		return nil, fmt.Errorf("fetch committed offsets: %w", err)
	}
	offsets := make(map[string]map[int32]int64)
	if err := kerr.ErrorForCode(response.ErrorCode); err != nil {
		return nil, err
	}
	for _, topic := range response.Topics {
		offsets[topic.Topic] = make(map[int32]int64)
		for _, part := range topic.Partitions {
			if err := kerr.ErrorForCode(part.ErrorCode); err != nil {
				return nil, err
			}
			offsets[topic.Topic][part.Partition] = part.Offset
		}
	}
	for _, group := range response.Groups {
		if err := kerr.ErrorForCode(group.ErrorCode); err != nil {
			return nil, err
		}
		for _, topic := range group.Topics {
			offsets[topic.Topic] = make(map[int32]int64)
			for _, part := range topic.Partitions {
				if err := kerr.ErrorForCode(part.ErrorCode); err != nil {
					return nil, err
				}
				offsets[topic.Topic][part.Partition] = part.Offset
			}
		}
	}
	return offsets, nil
}
