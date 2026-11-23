package ledger_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

type fixture struct {
	db     *pgxpool.Pool
	ledger *ledger.Service
	users  *users.Service
}

func setup(t *testing.T) fixture {
	app, _ := testdb.Open(t)
	checker := fraud.NewChecker(app, time.Second, fraud.Hold)
	return fixture{db: app, ledger: ledger.NewService(app, checker), users: users.NewService(app)}
}

func key() string {
	return testdb.Unique("k")
}

func (f fixture) newUser(t *testing.T) users.User {
	t.Helper()
	tag := testdb.Unique("u")
	user, err := f.users.SignUp(context.Background(), users.SignUpForm{
		Email: tag + "@example.com", Tag: tag, Name: "Test", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func (f fixture) newWallet(t *testing.T, userID, currency, topUp string) ledger.Wallet {
	t.Helper()
	ctx := context.Background()
	wallet, err := f.ledger.OpenWallet(ctx, userID, currency)
	if err != nil {
		t.Fatal(err)
	}
	if topUp != "" {
		if _, err := f.ledger.TopUp(ctx, userID, key(), wallet.ID, topUp); err != nil {
			t.Fatal(err)
		}
	}
	return wallet
}

func (f fixture) balance(t *testing.T, userID, walletID string) int64 {
	t.Helper()
	wallets, err := f.ledger.Wallets(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, wallet := range wallets {
		if wallet.ID == walletID {
			return wallet.Balance
		}
	}
	t.Fatalf("wallet %s is not listed", walletID)
	return 0
}

func TestOpenWallet(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	user := f.newUser(t)

	if wallet, err := f.ledger.OpenWallet(ctx, user.ID, ""); err != nil || wallet.Currency != "EUR" || wallet.Balance != 0 {
		t.Errorf("OpenWallet with no currency = %+v, %v; want an empty EUR wallet", wallet, err)
	}
	if wallet, err := f.ledger.OpenWallet(ctx, user.ID, " huf "); err != nil || wallet.Currency != "HUF" {
		t.Errorf("OpenWallet(\" huf \") = %+v, %v; want a HUF wallet", wallet, err)
	}
	if _, err := f.ledger.OpenWallet(ctx, user.ID, "XYZ"); !errors.Is(err, ledger.ErrUnknownCurrency) {
		t.Errorf("OpenWallet(XYZ) error = %v, want %v", err, ledger.ErrUnknownCurrency)
	}
}

func TestTopUpAndWithdraw(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	user := f.newUser(t)
	wallet := f.newWallet(t, user.ID, "EUR", "")

	topUp, err := f.ledger.TopUp(ctx, user.ID, key(), wallet.ID, "25.50")
	if err != nil || topUp.Status != ledger.Posted || topUp.Amount != 2550 || topUp.PostedAt == nil {
		t.Fatalf("TopUp(25.50) = %+v, %v", topUp, err)
	}
	withdrawal, err := f.ledger.Withdraw(ctx, user.ID, key(), wallet.ID, "10")
	if err != nil || withdrawal.Status != ledger.Posted {
		t.Fatalf("Withdraw(10) = %+v, %v", withdrawal, err)
	}
	if got := f.balance(t, user.ID, wallet.ID); got != 1550 {
		t.Fatalf("balance = %d, want 1550", got)
	}

	declined, err := f.ledger.Withdraw(ctx, user.ID, key(), wallet.ID, "100")
	if err != nil || declined.Status != ledger.Declined || declined.Reason == nil || *declined.Reason != ledger.InsufficientFunds {
		t.Fatalf("Withdraw(100) = %+v, %v; want declined for insufficient funds", declined, err)
	}
	if got := f.balance(t, user.ID, wallet.ID); got != 1550 {
		t.Fatalf("balance after the declined withdrawal = %d, want 1550", got)
	}

	if _, err := f.ledger.TopUp(ctx, user.ID, key(), wallet.ID, "0.001"); err == nil {
		t.Error("TopUp(0.001 EUR) succeeded, want an amount error")
	}
}

func TestConcurrentWithdrawalsNeverOverdraw(t *testing.T) {
	f := setup(t)
	user := f.newUser(t)
	wallet := f.newWallet(t, user.ID, "EUR", "10.00")

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		posted  int
		failure error
	)
	for range 25 {
		wg.Go(func() {
			transfer, err := f.ledger.Withdraw(context.Background(), user.ID, key(), wallet.ID, "1.00")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failure = err
			}
			if transfer.Status == ledger.Posted {
				posted++
			}
		})
	}
	wg.Wait()

	if failure != nil {
		t.Fatal(failure)
	}
	if posted != 10 {
		t.Errorf("%d withdrawals of 1.00 were posted from 10.00, want exactly 10", posted)
	}
	if got := f.balance(t, user.ID, wallet.ID); got != 0 {
		t.Errorf("balance = %d, want 0", got)
	}
}

func TestCloseWallet(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	user := f.newUser(t)
	wallet := f.newWallet(t, user.ID, "USD", "5")

	if err := f.ledger.CloseWallet(ctx, user.ID, wallet.ID); !errors.Is(err, ledger.ErrWalletNotEmpty) {
		t.Fatalf("closing a wallet with money: error = %v, want %v", err, ledger.ErrWalletNotEmpty)
	}
	if _, err := f.ledger.Withdraw(ctx, user.ID, key(), wallet.ID, "5"); err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.CloseWallet(ctx, user.ID, wallet.ID); err != nil {
		t.Fatalf("closing an empty wallet: %v", err)
	}

	wallets, _ := f.ledger.Wallets(ctx, user.ID)
	if len(wallets) != 0 {
		t.Errorf("a closed wallet is still listed: %+v", wallets)
	}
	if _, err := f.ledger.TopUp(ctx, user.ID, key(), wallet.ID, "1"); !errors.Is(err, ledger.ErrWalletNotFound) {
		t.Errorf("top-up of a closed wallet: error = %v, want %v", err, ledger.ErrWalletNotFound)
	}
}

func TestWalletsArePrivate(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	owner, stranger := f.newUser(t), f.newUser(t)
	wallet := f.newWallet(t, owner.ID, "EUR", "20")

	if _, err := f.ledger.Withdraw(ctx, stranger.ID, key(), wallet.ID, "1"); !errors.Is(err, ledger.ErrWalletNotFound) {
		t.Errorf("a stranger's withdrawal: error = %v, want %v", err, ledger.ErrWalletNotFound)
	}
	if err := f.ledger.CloseWallet(ctx, stranger.ID, wallet.ID); !errors.Is(err, ledger.ErrWalletNotFound) {
		t.Errorf("a stranger closing the wallet: error = %v, want %v", err, ledger.ErrWalletNotFound)
	}
	if _, err := f.ledger.TopUp(ctx, owner.ID, key(), "not-an-id", "1"); !errors.Is(err, ledger.ErrWalletNotFound) {
		t.Errorf("a malformed wallet ID: error = %v, want %v", err, ledger.ErrWalletNotFound)
	}
}

func TestBalancesMatchEntries(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	user := f.newUser(t)
	wallet := f.newWallet(t, user.ID, "HUF", "1500")
	if _, err := f.ledger.Withdraw(ctx, user.ID, key(), wallet.ID, "400"); err != nil {
		t.Fatal(err)
	}

	var drifted, unbalanced int
	err := f.db.QueryRow(ctx,
		`SELECT
			(SELECT count(*) FROM accounts
			 WHERE balance <> (SELECT coalesce(sum(amount), 0) FROM entries WHERE entries.account_id = accounts.id)),
			(SELECT count(*) FROM (SELECT transfer_id FROM entries GROUP BY transfer_id, currency HAVING sum(amount) <> 0) AS sums)`,
	).Scan(&drifted, &unbalanced)
	if err != nil {
		t.Fatal(err)
	}
	if drifted != 0 || unbalanced != 0 {
		t.Errorf("%d accounts differ from their entries and %d transfers don't add up to zero", drifted, unbalanced)
	}
}
