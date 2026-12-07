package ledger

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Transfer struct {
	ID          string
	Kind        string
	FromAccount string
	Currency    string
	Amount      int64
	ToUser      *string
	ToAccount   *string
	ToCurrency  string
	ToAmount    int64
	Rate        string
	Status      string
	Reason      *string
	CreatedAt   time.Time
	PostedAt    *time.Time

	// DecisionID is the fraud decision saved for this transfer.
	DecisionID *int64
}

const transferColumns = `transfers.id, transfers.kind, transfers.from_account, transfers.currency, transfers.amount,
	transfers.to_user, transfers.to_account, transfers.to_currency, transfers.to_amount, transfers.rate::text,
	transfers.status, transfers.reason, transfers.created_at, transfers.posted_at,
	(SELECT decisions.id FROM decisions WHERE decisions.transfer_id = transfers.id)`

const (
	Posted   = "posted"
	Held     = "held"
	Declined = "declined"
)

const (
	InsufficientFunds = "insufficient_funds"
	DeclinedByRule    = "rule"
	DeclinedByTimeout = "fallback"
)

type newTransfer struct {
	kind       string
	from       string
	toUser     string
	to         string
	currency   string
	amount     int64
	toCurrency string
	toAmount   int64
	rate       string
}

type leg struct {
	account  string
	currency string
	amount   int64
}

func post(ctx context.Context, tx pgx.Tx, t newTransfer, status string, legs []leg) (Transfer, error) {
	moved, err := move(ctx, tx, legs)
	if err != nil {
		return Transfer{}, err
	}
	if !moved {
		return record(ctx, tx, t, Declined, InsufficientFunds)
	}

	transfer, err := record(ctx, tx, t, status, "")
	if err != nil {
		return Transfer{}, err
	}
	return transfer, writeEntries(ctx, tx, transfer.ID, legs)
}

func writeEntries(ctx context.Context, tx pgx.Tx, transferID string, legs []leg) error {
	for _, leg := range legs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1, $2, $3, $4)`,
			transferID, leg.account, leg.currency, leg.amount); err != nil {
			return err
		}
	}
	return nil
}

func move(ctx context.Context, tx pgx.Tx, legs []leg) (bool, error) {
	accounts := make([]string, len(legs))
	for i, leg := range legs {
		accounts[i] = leg.account
	}
	if _, err := tx.Exec(ctx, `SELECT FROM accounts WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, accounts); err != nil {
		return false, err
	}

	for i, leg := range legs {
		changed, err := changeBalance(ctx, tx, leg.account, leg.amount)
		if err != nil {
			return false, err
		}
		if !changed && i == 0 {
			return false, nil
		}
		if !changed {
			return false, ErrWalletNotFound
		}
	}
	return true, nil
}

func changeBalance(ctx context.Context, tx pgx.Tx, accountID string, change int64) (bool, error) {
	result, err := tx.Exec(ctx,
		`UPDATE accounts SET balance = balance + $2
		WHERE id = $1 AND closed_at IS NULL AND (kind IN ('system', 'fx') OR balance + $2 >= 0)`,
		accountID, change)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() == 1, nil
}

func record(ctx context.Context, tx pgx.Tx, t newTransfer, status, reason string) (Transfer, error) {
	rows, _ := tx.Query(ctx,
		`INSERT INTO transfers (kind, from_account, currency, amount, to_user, to_account,
			to_currency, to_amount, rate, status, reason, posted_at)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid, NULLIF($6, '')::uuid,
			$7, $8, $9, $10, NULLIF($11, ''), CASE WHEN $10 = 'posted' THEN now() END)
		RETURNING `+transferColumns,
		t.kind, t.from, t.currency, t.amount, t.toUser, t.to,
		t.toCurrency, t.toAmount, t.rate, status, reason)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Transfer])
}

func serviceAccount(ctx context.Context, tx pgx.Tx, kind, currency string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE kind = $1 AND currency = $2`, kind, currency).Scan(&id)
	return id, err
}
