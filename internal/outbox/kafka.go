package outbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

const topicPartitions = 3

// KafkaProducer publishes to one topic.
type KafkaProducer struct {
	client *kgo.Client
	topic  string
}

func NewKafkaProducer(brokers []string, topic string) (*KafkaProducer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(topic),
		kgo.RecordDeliveryTimeout(10*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("creating the Kafka client: %w", err)
	}
	return &KafkaProducer{client: client, topic: topic}, nil
}

// Prepare creates the topic if it does not exist, so consumers can subscribe before the first transfer.
func (p *KafkaProducer) Prepare(ctx context.Context) error {
	_, err := kadm.NewClient(p.client).CreateTopic(ctx, topicPartitions, -1, nil, p.topic)
	if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
		return fmt.Errorf("creating topic %q: %w", p.topic, err)
	}
	return nil
}

func (p *KafkaProducer) Publish(ctx context.Context, messages []Message) error {
	records := make([]*kgo.Record, len(messages))
	for i, message := range messages {
		record := &kgo.Record{Key: []byte(message.Key), Value: message.Value}
		for name, value := range message.Headers {
			record.Headers = append(record.Headers, kgo.RecordHeader{Key: name, Value: []byte(value)})
		}
		records[i] = record
	}
	return p.client.ProduceSync(ctx, records...).FirstErr()
}

func (p *KafkaProducer) Close() {
	p.client.Close()
}
