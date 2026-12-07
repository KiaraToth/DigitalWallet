package outbox_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"digitalwallet/internal/outbox"
	"digitalwallet/internal/testdb"
)

// Runs against a real Kafka when KAFKA_TEST_BROKERS is set, such as localhost:9094 (a broker whose advertised address the test machine can reach).
func TestRelayToARealKafka(t *testing.T) {
	brokers := os.Getenv("KAFKA_TEST_BROKERS")
	if brokers == "" {
		t.Skip("KAFKA_TEST_BROKERS is not set")
	}
	f := setup(t)
	topic := testdb.Unique("wallet-test-")
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 4)

	producer, err := outbox.NewKafkaProducer(strings.Split(brokers, ","), topic)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	relay := outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := producer.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if err := producer.Prepare(ctx); err != nil {
		t.Fatalf("a second Prepare must accept the topic existing: %v", err)
	}
	drain(t, relay)

	reader, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(brokers, ",")...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	var got []*kgo.Record
	for len(got) < len(ids) && ctx.Err() == nil {
		reader.PollFetches(ctx).EachRecord(func(r *kgo.Record) { got = append(got, r) })
	}
	var own []*kgo.Record
	for _, r := range got {
		for _, h := range r.Headers {
			if h.Key == "transfer_id" && contains(ids, string(h.Value)) {
				own = append(own, r)
			}
		}
	}
	if len(own) != len(ids) {
		t.Fatalf("read %d of the %d events", len(own), len(ids))
	}
	partition := own[0].Partition
	for i, r := range own {
		if string(r.Key) != wallet.ID || r.Partition != partition {
			t.Errorf("event %d: key %s partition %d; one wallet's events must share a key and a partition", i, r.Key, r.Partition)
		}
		if id := header(r, "transfer_id"); id != ids[i] {
			t.Errorf("event %d is transfer %s, want %s", i, id, ids[i])
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func header(r *kgo.Record, key string) string {
	for _, h := range r.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}
