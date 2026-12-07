// Command consumer is an example reader of the wallet's transfer events.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"digitalwallet/internal/audit"
)

const (
	rememberTransfers = 100_000
	reportEvery       = 15 * time.Second
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, logger); err != nil {
		logger.Error("consumer stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	brokers := strings.Split(os.Getenv("KAFKA_BROKERS"), ",")
	if brokers[0] == "" {
		return errors.New("KAFKA_BROKERS is missing")
	}
	topic := cmp.Or(os.Getenv("KAFKA_TOPIC"), "wallet.transfers")
	group := cmp.Or(os.Getenv("KAFKA_GROUP"), "audit")

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		return err
	}
	defer client.Close()
	logger.Info("consuming", "brokers", brokers, "topic", topic, "group", group)

	tally := audit.NewTally(rememberTransfers)
	var events, repeats int
	report := time.NewTicker(reportEvery)
	defer report.Stop()
	logTotals := func() {
		for _, total := range tally.Totals() {
			logger.Info("total", "currency", total.Currency, "kind", total.Kind, "transfers", total.Count, "units", total.Units)
		}
	}

	for ctx.Err() == nil {
		pollCtx, cancel := context.WithTimeout(ctx, reportEvery)
		fetches := client.PollFetches(pollCtx)
		cancel()
		if ctx.Err() != nil {
			break
		}
		for _, fetchErr := range fetches.Errors() {
			if !errors.Is(fetchErr.Err, context.DeadlineExceeded) {
				logger.Warn("fetch failed", "topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
			}
		}

		fetches.EachRecord(func(record *kgo.Record) {
			event, err := audit.Parse(record.Value)
			if err != nil {
				logger.Warn("skipping an event that cannot be read", "offset", record.Offset, "error", err)
				return
			}
			counted, err := tally.Add(event)
			switch {
			case err != nil:
				logger.Warn("skipping an event", "error", err)
			case !counted:
				repeats++
				logger.Info("repeat ignored", "transfer", event.TransferID)
			default:
				events++
				logger.Info("event", "transfer", event.TransferID, "kind", event.Kind, "wallet", string(record.Key),
					"currency", event.Currency, "units", event.Amount.String(), "partition", record.Partition, "offset", record.Offset)
			}
		})

		select {
		case <-report.C:
			logger.Info("summary", "events", events, "repeats", repeats)
			logTotals()
		default:
		}
	}
	logger.Info("stopping", "events", events, "repeats", repeats)
	logTotals()
	return nil
}
