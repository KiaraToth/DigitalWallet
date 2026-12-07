package ledger_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"digitalwallet/internal/ledger"
)

func TestApproveHold(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob, admin := f.newUser(t), f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "500")
	f.holdAmount(t, "333.33")

	held, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "333.33"})
	if err != nil || held.Status != ledger.Held {
		t.Fatalf("Send = %+v, %v; want held", held, err)
	}

	approved, err := f.ledger.ApproveHold(ctx, admin.ID, held.ID)
	if err != nil || approved.Status != ledger.Posted || approved.PostedAt == nil || approved.ToAccount == nil {
		t.Fatalf("ApproveHold = %+v, %v; want posted into a receiver wallet", approved, err)
	}
	wallets, _ := f.ledger.Wallets(ctx, bob.ID)
	if len(wallets) != 1 || wallets[0].ID != *approved.ToAccount || wallets[0].Balance != 33333 {
		t.Errorf("receiver wallets = %+v, want one EUR wallet with 333.33", wallets)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 50000-33333 {
		t.Errorf("sender balance = %d, want %d", got, 50000-33333)
	}
	if n := f.count(t, `SELECT count(*) FROM transfers WHERE id = $1 AND resolved_by = $2 AND resolved_at IS NOT NULL`, held.ID, admin.ID); n != 1 {
		t.Error("the approval doesn't record who resolved it and when")
	}
	if n := f.count(t, `SELECT count(*) FROM outbox WHERE transfer_id = $1`, held.ID); n != 1 {
		t.Errorf("%d outbox rows after approval, want 1", n)
	}

	if _, err := f.ledger.ApproveHold(ctx, admin.ID, held.ID); !errors.Is(err, ledger.ErrHoldNotFound) {
		t.Errorf("approving twice: error = %v, want %v", err, ledger.ErrHoldNotFound)
	}
}

func TestDeclineHoldReturnsTheMoney(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob, admin := f.newUser(t), f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "500")
	f.holdAmount(t, "444.44")

	held, _ := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "444.44"})
	declined, err := f.ledger.DeclineHold(ctx, admin.ID, held.ID)
	if err != nil || declined.Status != ledger.Declined || *declined.Reason != ledger.AnalystDeclined {
		t.Fatalf("DeclineHold = %+v, %v; want declined by the analyst", declined, err)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 50000 {
		t.Errorf("sender balance = %d, want 50000: the held amount comes back", got)
	}
	if wallets, _ := f.ledger.Wallets(ctx, bob.ID); len(wallets) != 0 {
		t.Errorf("the receiver got a wallet from a declined hold: %+v", wallets)
	}
	if n := f.count(t, `SELECT count(*) FROM outbox WHERE transfer_id = $1`, held.ID); n != 0 {
		t.Error("a declined hold wrote an outbox row")
	}
}

func TestOldHoldsExpire(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "600")
	f.holdAmount(t, "555.55")

	held, _ := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "555.55"})
	if _, err := f.ledger.ExpireHolds(ctx, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count(*) FROM transfers WHERE id = $1 AND status = 'held'`, held.ID); n != 1 {
		t.Fatal("a new hold expired before its time")
	}

	expired, err := f.ledger.ExpireHolds(ctx, 0)
	if err != nil || expired < 1 {
		t.Fatalf("ExpireHolds(0) = %d, %v; want at least this test's hold", expired, err)
	}
	if n := f.count(t, `SELECT count(*) FROM transfers WHERE id = $1 AND status = 'declined' AND reason = 'hold_expired' AND resolved_by IS NULL`, held.ID); n != 1 {
		t.Error("the hold was not declined as hold_expired")
	}
	if got := f.balance(t, ana.ID, from.ID); got != 60000 {
		t.Errorf("sender balance = %d, want 60000", got)
	}
}

func TestAWalletWithAHeldSendCannotClose(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ana, bob := f.newUser(t), f.newUser(t)
	from := f.newWallet(t, ana.ID, "EUR", "666.66")
	f.holdAmount(t, "666.66")

	if _, err := f.ledger.Send(ctx, ana.ID, key(), ledger.SendRequest{FromWallet: from.ID, ToUser: bob.Tag, Amount: "666.66"}); err != nil {
		t.Fatal(err)
	}
	if got := f.balance(t, ana.ID, from.ID); got != 0 {
		t.Fatalf("balance = %d, want 0 with everything held", got)
	}
	if err := f.ledger.CloseWallet(ctx, ana.ID, from.ID); !errors.Is(err, ledger.ErrWalletNotEmpty) {
		t.Errorf("closing a wallet with a held send: error = %v, want %v", err, ledger.ErrWalletNotEmpty)
	}
}

func TestDriftCheck(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	user := f.newUser(t)
	wallet := f.newWallet(t, user.ID, "HUF", "1500")

	problems, err := f.ledger.CheckDrift(ctx)
	if err != nil || len(problems) != 0 {
		t.Fatalf("CheckDrift = %+v, %v; want no problems", problems, err)
	}

	if _, err := f.db.Exec(ctx, `UPDATE accounts SET balance = balance + 7 WHERE id = $1`, wallet.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.db.Exec(context.Background(), `UPDATE accounts SET balance = balance - 7 WHERE id = $1`, wallet.ID)
	})

	problems, err = f.ledger.CheckDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []ledger.Problem{
		{Check: "balance_matches_entries", Subject: wallet.ID},
		{Check: "currency_balances_add_up", Subject: "HUF"},
	}
	if len(problems) != len(want) || problems[0] != want[0] || problems[1] != want[1] {
		t.Errorf("after changing one balance by hand: %+v, want %+v", problems, want)
	}
}
