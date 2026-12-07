// Package outbox publishes the events that posting a transfer leaves in the outbox table, in the same transaction as the transfer, to Kafka.
package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/metrics"
)

const (
	// SchemaVersion is the version of the event layout, so consumers can tell when it changes.
	SchemaVersion = 1
	// EventType is the type of every event so far: a transfer that posted.
	EventType = "transfer.posted"

	maxBackoff = 30 * time.Second
)

// Message is one event on its way to Kafka.
type Message struct {
	Key     string
	Value   []byte
	Headers map[string]string
}

// Producer sends messages and returns only when all of them are stored, or with an error if any is not.
type Producer interface {
	Publish(ctx context.Context, messages []Message) error
}

// Preparer is a Producer that needs setup, such as creating its topic.
type Preparer interface {
	Prepare(ctx context.Context) error
}

type Relay struct {
	db       *pgxpool.Pool
	producer Producer
	batch    int
	poll     time.Duration
	timeout  time.Duration
	logger   *slog.Logger
	metrics  *metrics.Metrics

	published atomic.Int64
	failures  atomic.Int64
	lastOK    atomic.Int64
}

func NewRelay(db *pgxpool.Pool, producer Producer, batch int, poll time.Duration, logger *slog.Logger) *Relay {
	return &Relay{db: db, producer: producer, batch: batch, poll: poll, timeout: 10 * time.Second, logger: logger}
}

// WithMetrics makes the relay report what it sends and its failures.
func (r *Relay) WithMetrics(m *metrics.Metrics) *Relay {
	r.metrics = m
	return r
}

// Status is what the relay has done since the program started.
type Status struct {
	Published   int64
	Failures    int64
	LastPublish time.Time // zero until something was published
}

func (r *Relay) Status() Status {
	status := Status{Published: r.published.Load(), Failures: r.failures.Load()}
	if last := r.lastOK.Load(); last != 0 {
		status.LastPublish = time.Unix(0, last)
	}
	return status
}

// Run publishes until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	if preparer, ok := r.producer.(Preparer); ok {
		if !r.retry(ctx, "preparing Kafka", preparer.Prepare) {
			return
		}
	}

	backoff := time.Second
	for ctx.Err() == nil {
		wait := r.poll
		published, err := r.RunOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			r.failures.Add(1)
			r.metrics.OutboxPublishError()
			r.logger.Error("publishing the outbox failed", "error", err, "retry_in", backoff)
			wait, backoff = backoff, min(backoff*2, maxBackoff)
		case published >= r.batch:
			wait = 0 // more is waiting
			backoff = time.Second
		default:
			backoff = time.Second
		}
		if wait > 0 && !sleep(ctx, wait) {
			return
		}
	}
}

func (r *Relay) retry(ctx context.Context, what string, step func(context.Context) error) bool {
	delay := time.Second
	for {
		err := step(ctx)
		if err == nil {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		r.failures.Add(1)
		r.metrics.OutboxPublishError()
		r.logger.Error(what+" failed", "error", err, "retry_in", delay)
		if !sleep(ctx, delay) {
			return false
		}
		delay = min(delay*2, maxBackoff)
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type row struct {
	ID         int64
	TransferID string
	Key        string
	Payload    []byte
	Kind       string
}

// RunOnce publishes up to one batch of the oldest unpublished rows and marks them, and returns how many.
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	published := 0
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('digitalwallet.outbox'))`).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return nil
		}

		rows, _ := tx.Query(ctx,
			`SELECT outbox.id, outbox.transfer_id::text, outbox.message_key, outbox.payload, transfers.kind
			FROM outbox JOIN transfers ON transfers.id = outbox.transfer_id
			WHERE outbox.published_at IS NULL
			ORDER BY outbox.id
			LIMIT $1
			FOR UPDATE OF outbox`,
			r.batch)
		pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
		if err != nil || len(pending) == 0 {
			return err
		}

		messages := make([]Message, len(pending))
		ids := make([]int64, len(pending))
		for i, p := range pending {
			if messages[i], err = event(p); err != nil {
				return fmt.Errorf("outbox row %d: %w", p.ID, err)
			}
			ids[i] = p.ID
		}

		publishCtx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		if err := r.producer.Publish(publishCtx, messages); err != nil {
			return fmt.Errorf("publishing %d events: %w", len(messages), err)
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`, ids); err != nil {
			return err
		}
		published = len(pending)
		return nil
	})
	if err != nil {
		return 0, err
	}
	if published > 0 {
		r.published.Add(int64(published))
		r.metrics.OutboxPublished(published)
		r.lastOK.Store(time.Now().UnixNano())
	}
	return published, nil
}

// event builds the message for a row: the stored payload plus the kind of transfer and the schema version.
func event(p row) (Message, error) {
	decoder := json.NewDecoder(bytes.NewReader(p.Payload))
	decoder.UseNumber() // keep amounts exact
	fields := map[string]any{}
	if err := decoder.Decode(&fields); err != nil {
		return Message{}, err
	}
	fields["kind"] = p.Kind
	fields["schema_version"] = SchemaVersion

	value, err := json.Marshal(fields)
	if err != nil {
		return Message{}, err
	}
	return Message{
		Key:     p.Key,
		Value:   value,
		Headers: map[string]string{"event_type": EventType, "transfer_id": p.TransferID},
	}, nil
}
