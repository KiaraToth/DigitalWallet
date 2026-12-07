package outbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/outbox"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

// The test database is shared with other packages' tests, which also leave outbox rows.

// recorder is a Producer that keeps what it was given.
type recorder struct {
	mu       sync.Mutex
	messages []outbox.Message
	fail     error
}

func (r *recorder) Publish(_ context.Context, messages []outbox.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.messages = append(r.messages, messages...)
	return nil
}

func (r *recorder) setFail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail = err
}

// published returns the messages whose transfer is one of ids, in order.
func (r *recorder) published(ids ...string) []outbox.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []outbox.Message
	for _, m := range r.messages {
		if slices.Contains(ids, m.Headers["transfer_id"]) {
			found = append(found, m)
		}
	}
	return found
}

type fixture struct {
	db     *pgxpool.Pool
	ledger *ledger.Service
	users  *users.Service
}

func setup(t *testing.T) fixture {
	app, _ := testdb.Open(t)
	checker := fraud.NewChecker(app, fraud.NewRules(app), time.Second, fraud.Hold)
	return fixture{db: app, ledger: ledger.NewService(app, checker), users: users.NewService(app)}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func (f fixture) user(t *testing.T) users.User {
	t.Helper()
	tag := testdb.Unique("o")
	user, err := f.users.SignUp(context.Background(), users.SignUpForm{
		Email: tag + "@example.com", Tag: tag, Name: "Test", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func (f fixture) wallet(t *testing.T, user users.User, topUp string) ledger.Wallet {
	t.Helper()
	ctx := context.Background()
	wallet, err := f.ledger.OpenWallet(ctx, user.ID, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if topUp != "" {
		if _, err := f.ledger.TopUp(ctx, user.ID, testdb.Unique("k"), wallet.ID, topUp); err != nil {
			t.Fatal(err)
		}
	}
	return wallet
}

// topUps makes n posted transfers of 1 EUR, oldest first, and returns their IDs.
func (f fixture) topUps(t *testing.T, user users.User, wallet ledger.Wallet, n int) []string {
	t.Helper()
	var ids []string
	for range n {
		transfer, err := f.ledger.TopUp(context.Background(), user.ID, testdb.Unique("k"), wallet.ID, "1")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, transfer.ID)
	}
	return ids
}

// drain publishes until the relay finds nothing more.
func drain(t *testing.T, relay *outbox.Relay) {
	t.Helper()
	for range 1000 {
		n, err := relay.RunOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	t.Fatal("the relay never ran out of rows")
}

func (f fixture) unpublished(t *testing.T, ids ...string) int {
	t.Helper()
	var n int
	err := f.db.QueryRow(context.Background(),
		`SELECT count(*) FROM outbox WHERE transfer_id::text = ANY($1) AND published_at IS NULL`, ids).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRelayPublishesInOrderAndMarksRows(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 5)

	producer := &recorder{}
	relay := outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet())
	drain(t, relay)

	got := producer.published(ids...)
	if len(got) != len(ids) {
		t.Fatalf("published %d of the %d events", len(got), len(ids))
	}
	for i, message := range got {
		if message.Headers["transfer_id"] != ids[i] {
			t.Errorf("event %d is for transfer %s, want %s: events must keep the order of posting", i, message.Headers["transfer_id"], ids[i])
		}
	}
	if n := f.unpublished(t, ids...); n != 0 {
		t.Errorf("%d rows are still unpublished", n)
	}
	if relay.Status().Published < int64(len(ids)) || relay.Status().LastPublish.IsZero() {
		t.Errorf("status %+v does not show the publishing", relay.Status())
	}

	drain(t, relay)
	if again := producer.published(ids...); len(again) != len(ids) {
		t.Errorf("after another run there are %d events for %d transfers", len(again), len(ids))
	}
}

func TestRelayEventContent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	sender, receiver := f.user(t), f.user(t)
	from := f.wallet(t, sender, "50")
	to := f.wallet(t, receiver, "")
	transfer, err := f.ledger.Send(ctx, sender.ID, testdb.Unique("k"), ledger.SendRequest{FromWallet: from.ID, ToWallet: to.ID, Amount: "12.50"})
	if err != nil || transfer.Status != ledger.Posted {
		t.Fatalf("Send = %+v, %v", transfer, err)
	}

	producer := &recorder{}
	drain(t, outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet()))

	got := producer.published(transfer.ID)
	if len(got) != 1 {
		t.Fatalf("got %d events for the transfer, want 1", len(got))
	}
	message := got[0]
	if message.Key != from.ID {
		t.Errorf("key = %s, want the sender's wallet %s", message.Key, from.ID)
	}
	if message.Headers["event_type"] != outbox.EventType || message.Headers["transfer_id"] != transfer.ID {
		t.Errorf("headers = %v", message.Headers)
	}

	var body map[string]any
	if err := json.Unmarshal(message.Value, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"transfer_id": transfer.ID, "kind": "transfer", "currency": "EUR",
		"amount": float64(1250), "schema_version": float64(outbox.SchemaVersion),
	}
	for name, value := range want {
		if body[name] != value {
			t.Errorf("%s = %v, want %v", name, body[name], value)
		}
	}
	for _, name := range []string{"from_account", "to_account", "to_currency", "posted_at"} {
		if _, ok := body[name]; !ok {
			t.Errorf("the event has no %s", name)
		}
	}
}

func TestTopUpEventIsKeyedByTheReceivingWallet(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 1)

	producer := &recorder{}
	drain(t, outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet()))

	got := producer.published(ids...)
	if len(got) != 1 || got[0].Key != wallet.ID {
		t.Fatalf("got %+v, want one event keyed by %s", got, wallet.ID)
	}
	var body struct{ Kind string }
	if err := json.Unmarshal(got[0].Value, &body); err != nil || body.Kind != "top_up" {
		t.Errorf("kind = %q, %v; want top_up", body.Kind, err)
	}
}

func TestFailedPublishLeavesRowsForTheNextTry(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 3)

	producer := &recorder{fail: errors.New("kafka is down")}
	relay := outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet())
	if _, err := relay.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce succeeded while the producer failed")
	}
	if n := f.unpublished(t, ids...); n != len(ids) {
		t.Errorf("%d rows are unpublished after a failure, want all %d", n, len(ids))
	}
	if len(producer.published(ids...)) != 0 {
		t.Error("something was published during the failure")
	}

	producer.setFail(nil)
	drain(t, relay)
	if n := f.unpublished(t, ids...); n != 0 {
		t.Errorf("%d rows are unpublished after Kafka came back", n)
	}
	if got := producer.published(ids...); len(got) != len(ids) {
		t.Errorf("published %d events, want %d", len(got), len(ids))
	}
}

func TestBatchSizeLimitsEachRun(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 5)

	producer := &recorder{}
	relay := outbox.NewRelay(f.db, producer, 2, time.Millisecond, quiet())
	n, err := relay.RunOnce(context.Background())
	if err != nil || n > 2 {
		t.Fatalf("RunOnce = %d, %v; want at most 2", n, err)
	}
	if len(producer.messages) > 2 {
		t.Errorf("one run sent %d events", len(producer.messages))
	}
	drain(t, relay)
	if n := f.unpublished(t, ids...); n != 0 {
		t.Errorf("%d rows are unpublished after draining", n)
	}
}

func TestTwoRelaysNeverPublishARowTwice(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 20)

	producer := &recorder{}
	var wg sync.WaitGroup
	for range 4 {
		relay := outbox.NewRelay(f.db, producer, 3, time.Millisecond, quiet())
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if _, err := relay.RunOnce(context.Background()); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	drain(t, outbox.NewRelay(f.db, producer, 100, time.Millisecond, quiet()))

	got := producer.published(ids...)
	if len(got) != len(ids) {
		t.Fatalf("published %d events for %d transfers", len(got), len(ids))
	}
	for i, message := range got {
		if message.Headers["transfer_id"] != ids[i] {
			t.Fatalf("event %d is for transfer %s, want %s: parallel relays broke the order", i, message.Headers["transfer_id"], ids[i])
		}
	}
}

// preparing is a Producer that needs Prepare, which fails the first times.
type preparing struct {
	recorder
	mu2      sync.Mutex
	prepares int
}

func (p *preparing) Prepare(context.Context) error {
	p.mu2.Lock()
	defer p.mu2.Unlock()
	p.prepares++
	if p.prepares < 2 {
		return errors.New("no broker yet")
	}
	return nil
}

func TestRunRetriesPrepareAndThenPublishes(t *testing.T) {
	f := setup(t)
	user := f.user(t)
	wallet := f.wallet(t, user, "")
	ids := f.topUps(t, user, wallet, 2)

	producer := &preparing{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	relay := outbox.NewRelay(f.db, producer, 100, 5*time.Millisecond, quiet())
	go func() {
		defer close(done)
		relay.Run(ctx)
	}()

	deadline := time.Now().Add(15 * time.Second)
	for f.unpublished(t, ids...) > 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done

	if n := f.unpublished(t, ids...); n != 0 {
		t.Errorf("%d rows were never published", n)
	}
	if producer.prepares < 2 {
		t.Errorf("Prepare ran %d times, want a retry after the first failure", producer.prepares)
	}
}
