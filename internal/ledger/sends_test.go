package ledger_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/testdb"
)

func (f fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f fixture) holdAmount(t *testing.T, amount string) {
	t.Helper()
	ctx := context.Background()
	admin := f.newUser(t)
	rules := f.rules
	ruleID := testdb.Unique("hold")
	if _, err := rules.Save(ctx, fraud.Rule{RuleID: ruleID, Priority: 1, Action: fraud.Hold, When: fraud.When{All: []fraud.Condition{
		{Metric: fraud.Amount, Op: "==", Value: json.Number(amount)},
	}}}, admin.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rules.Disable(context.Background(), ruleID, admin.ID) })
}

func TestSendToUser(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "50")
	to := f.newWallet(t, bob.ID, "EUR", "")

	sent, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: "@" + bob.Tag, Amount: "20"})
	if err != nil || sent.Status != ledger.Posted || *sent.ToAccount != to.ID {
		t.Fatalf("Send = %+v, %v; want posted into bob's EUR wallet", sent, err)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 3000 {
		t.Errorf("sender balance = %d, want 3000", got)
	}
	if got := f.balance(t, bob.ID, to.ID); got != 2000 {
		t.Errorf("receiver balance = %d, want 2000", got)
	}
	if n := f.count(t, `SELECT count(*) FROM decisions WHERE transfer_id = $1 AND answer = 'allow'`, sent.ID); n != 1 {
		t.Errorf("%d allow decisions saved, want 1", n)
	}
	if n := f.count(t, `SELECT count(*) FROM outbox WHERE transfer_id = $1`, sent.ID); n != 1 {
		t.Errorf("%d outbox rows written, want 1", n)
	}
}

func TestDeclinedSendLeavesTheReceiverAlone(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "5")

	declined, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "20"})
	if err != nil || declined.Status != ledger.Declined || *declined.Reason != ledger.InsufficientFunds || declined.ToAccount != nil {
		t.Fatalf("Send = %+v, %v; want declined for insufficient funds, with no receiver wallet", declined, err)
	}
	if wallets, _ := f.ledger.Wallets(ctx, bob.ID); len(wallets) != 0 {
		t.Errorf("the receiver got a wallet from a declined send: %+v", wallets)
	}
	if n := f.count(t, `SELECT count(*) FROM outbox WHERE transfer_id = $1`, declined.ID); n != 0 {
		t.Errorf("a declined send wrote %d outbox rows", n)
	}

	posted, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "5"})
	if err != nil || posted.Status != ledger.Posted {
		t.Fatalf("Send = %+v, %v; want posted", posted, err)
	}
	if wallets, _ := f.ledger.Wallets(ctx, bob.ID); len(wallets) != 1 || wallets[0].Balance != 500 {
		t.Errorf("after a posted send the receiver has %+v, want one EUR wallet with 5.00", wallets)
	}
}

func TestSendBetweenCurrencies(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "20")
	to := f.newWallet(t, bob.ID, "USD", "")

	sent, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToWallet: to.ID, Amount: "10"})
	if err != nil || sent.Status != ledger.Posted || sent.ToAmount != 1080 || sent.ToCurrency != "USD" || sent.Rate != "1.080000000000" {
		t.Fatalf("Send = %+v, %v; want 10.00 EUR posted as 10.80 USD at 1.08", sent, err)
	}
	if got := f.balance(t, bob.ID, to.ID); got != 1080 {
		t.Errorf("receiver balance = %d, want 1080", got)
	}
	if n := f.count(t, `SELECT count(*) FROM entries WHERE transfer_id = $1`, sent.ID); n != 4 {
		t.Errorf("%d entries, want 4 (sender, two FX accounts, receiver)", n)
	}
}

func TestSixthSendInAMinuteIsDeclined(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "10")

	for i := 1; i <= 6; i++ {
		sent, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "1"})
		if err != nil {
			t.Fatal(err)
		}
		want := ledger.Posted
		if i == 6 {
			want = ledger.Declined
		}
		if sent.Status != want {
			t.Fatalf("send %d: status %s, want %s", i, sent.Status, want)
		}
		if i == 6 {
			if *sent.Reason != ledger.DeclinedByRule {
				t.Errorf("reason = %s, want %s", *sent.Reason, ledger.DeclinedByRule)
			}
			if n := f.count(t, `SELECT count(*) FROM decisions WHERE transfer_id = $1 AND rule_id = 'velocity-1m'`, sent.ID); n != 1 {
				t.Error("the decision doesn't name the velocity-1m rule")
			}
		}
	}
	if got := f.balance(t, ana.ID, from.ID); got != 500 {
		t.Errorf("sender balance = %d, want 500 (five sends of 1.00)", got)
	}
}

func TestHeldSendSetsTheMoneyAside(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "1000")
	f.holdAmount(t, "777.77")

	held, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "777.77"})
	if err != nil || held.Status != ledger.Held || held.ToAccount != nil || held.PostedAt != nil {
		t.Fatalf("Send = %+v, %v; want held, with no receiver wallet yet", held, err)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 100000-77777 {
		t.Errorf("sender balance = %d, want %d: the held amount is set aside", got, 100000-77777)
	}
	if wallets, _ := f.ledger.Wallets(ctx, bob.ID); len(wallets) != 0 {
		t.Errorf("the receiver got a wallet from a held send: %+v", wallets)
	}
	if n := f.count(t, `SELECT count(*) FROM entries JOIN accounts ON accounts.id = entries.account_id
		WHERE entries.transfer_id = $1 AND accounts.kind = 'holds' AND entries.amount = 77777`, held.ID); n != 1 {
		t.Error("the amount didn't move into the holds account")
	}
	if n := f.count(t, `SELECT count(*) FROM outbox WHERE transfer_id = $1`, held.ID); n != 0 {
		t.Error("a held send wrote an outbox row")
	}
}

func TestSendIsIdempotent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "100")
	send := ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "10"}

	sameKey := key()
	first, err := f.ledger.Send(ctx, ana.ID, sameKey, send)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.ledger.Send(ctx, ana.ID, sameKey, send)
	if err != nil || again.ID != first.ID || again.Status != first.Status {
		t.Fatalf("repeating the request gave %+v, %v; want the first transfer %s again", again, err, first.ID)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 9000 {
		t.Errorf("sender balance = %d, want 9000: the money must move once", got)
	}

	changed := send
	changed.Amount = "11"
	if _, err := f.ledger.Send(ctx, ana.ID, sameKey, changed); !errors.Is(err, ledger.ErrKeyReused) {
		t.Errorf("same key, different amount: error = %v, want %v", err, ledger.ErrKeyReused)
	}
	if _, err := f.ledger.Send(ctx, ana.ID, "", send); !errors.Is(err, ledger.ErrMissingKey) {
		t.Errorf("no key: error = %v, want %v", err, ledger.ErrMissingKey)
	}

	concurrentKey := key()
	ids := make(chan string, 10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			transfer, err := f.ledger.Send(context.Background(), ana.ID, concurrentKey, send)
			if err != nil {
				t.Error(err)
			}
			ids <- transfer.ID
		})
	}
	wg.Wait()
	close(ids)
	distinct := map[string]bool{}
	for id := range ids {
		distinct[id] = true
	}
	if len(distinct) != 1 {
		t.Errorf("10 parallel requests with one key returned %d different transfers, want 1", len(distinct))
	}
	if n := f.count(t, `SELECT count(*) FROM transfers WHERE from_account = $1 AND kind = 'transfer'`, from.ID); n != 2 {
		t.Errorf("%d sends saved after 10 parallel requests with one key, want 2 in total", n)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 8000 {
		t.Errorf("sender balance = %d, want 8000", got)
	}
}

func TestSendRefusesBadReceivers(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana := f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "10")
	other := f.newWallet(t, ana.ID, "HUF", "")

	tests := []struct {
		name string
		send ledger.SendRequest
		want error
	}{
		{"to yourself", ledger.SendRequest{FromWallet: from.ID, ToUser: ana.Tag, Amount: "1"}, ledger.ErrSendToSelf},
		{"unknown usertag", ledger.SendRequest{FromWallet: from.ID, ToUser: "@nobody_here", Amount: "1"}, ledger.ErrReceiverNotFound},
		{"the same wallet", ledger.SendRequest{FromWallet: from.ID, ToWallet: from.ID, Amount: "1"}, ledger.ErrSendToSelf},
		{"your own other wallet", ledger.SendRequest{FromWallet: from.ID, ToWallet: other.ID, Amount: "1"}, ledger.ErrSendToSelf},
		{"no receiver", ledger.SendRequest{FromWallet: from.ID, Amount: "1"}, ledger.ErrNoReceiver},
		{"two receivers", ledger.SendRequest{FromWallet: from.ID, ToUser: "x", ToWallet: from.ID, Amount: "1"}, ledger.ErrNoReceiver},
	}
	for _, test := range tests {
		if _, err := f.ledger.Send(ctx, ana.ID, key(), test.send); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", test.name, err, test.want)
		}
	}
}

func TestSendCarriesItsDecisionID(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob, admin := f.newUser(t), f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "1000")
	f.holdAmount(t, "444.44")

	savedID := func(transferID string) int64 {
		t.Helper()
		var id int64
		if err := f.db.QueryRow(ctx, `SELECT id FROM decisions WHERE transfer_id = $1`, transferID).Scan(&id); err != nil {
			t.Fatalf("no decision saved for transfer %s: %v", transferID, err)
		}
		return id
	}

	sameKey := key()
	posted, err := f.ledger.Send(ctx, ana.ID, sameKey, ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "10"})
	if err != nil || posted.DecisionID == nil || *posted.DecisionID != savedID(posted.ID) {
		t.Fatalf("posted send = %+v, %v; want its saved decision ID %d", posted, err, savedID(posted.ID))
	}
	again, err := f.ledger.Send(ctx, ana.ID, sameKey, ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "10"})
	if err != nil || again.DecisionID == nil || *again.DecisionID != *posted.DecisionID {
		t.Errorf("repeated request = %+v, %v; want the same decision ID %d", again, err, *posted.DecisionID)
	}

	held, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "444.44"})
	if err != nil || held.Status != ledger.Held || held.DecisionID == nil || *held.DecisionID != savedID(held.ID) {
		t.Fatalf("held send = %+v, %v; want a decision ID", held, err)
	}
	approved, err := f.ledger.ApproveHold(ctx, admin.ID, held.ID)
	if err != nil || approved.DecisionID == nil || *approved.DecisionID != *held.DecisionID {
		t.Errorf("approved hold = %+v, %v; want the decision ID of the original send", approved, err)
	}

	history, err := f.ledger.History(ctx, ana.ID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	sends := 0
	for _, item := range history {
		if item.Kind != "transfer" {
			if item.DecisionID != nil {
				t.Errorf("history item %s (%s) has decision ID %d, want none", item.ID, item.Kind, *item.DecisionID)
			}
			continue
		}
		sends++
		if item.DecisionID == nil || *item.DecisionID != savedID(item.ID) {
			t.Errorf("history item %s has decision ID %v, want %d", item.ID, item.DecisionID, savedID(item.ID))
		}
	}
	if sends != 2 {
		t.Errorf("history has %d sends, want 2", sends)
	}

	topUp, err := f.ledger.TopUp(ctx, ana.ID, key(), from.ID, "5")
	if err != nil || topUp.DecisionID != nil {
		t.Errorf("top-up = %+v, %v; want no decision ID: it skips the fraud check", topUp, err)
	}
}
