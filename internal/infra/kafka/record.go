package kafka

import "github.com/twmb/franz-go/pkg/kgo"

// Record — одно сообщение брокера. Обработчик команд зависит от этой структуры,
// а не от типов клиента.
type Record struct {
	Topic         string
	Partition     int32
	Offset        int64
	Key           []byte
	Value         []byte
	Headers       map[string]string
	HighWatermark int64
	raw           *kgo.Record
}

func recordFrom(raw *kgo.Record) Record {
	headers := make(map[string]string, len(raw.Headers))
	for _, header := range raw.Headers {
		headers[header.Key] = string(header.Value)
	}
	return Record{
		Topic:     raw.Topic,
		Partition: raw.Partition,
		Offset:    raw.Offset,
		Key:       raw.Key,
		Value:     raw.Value,
		Headers:   headers,
		raw:       raw,
	}
}

func (r Record) kgoRecord(topic string) *kgo.Record {
	headers := make([]kgo.RecordHeader, 0, len(r.Headers))
	for key, value := range r.Headers {
		headers = append(headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
	}
	return &kgo.Record{
		Topic:   topic,
		Key:     r.Key,
		Value:   r.Value,
		Headers: headers,
	}
}
