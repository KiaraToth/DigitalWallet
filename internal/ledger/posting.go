package ledger

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/database"
	"digitalwallet/internal/money"
)

type Transfer struct {
	ID          string
	Kind        string
	FromAccount string
	ToAccount   *string
	Currency    string
	Amount      int64
	Status      string
	Reason      *string
	CreatedAt   time.Time
	PostedAt    *time.Time
}

const transferColumns = "id, kind, from_account, to_account, currency, amount, status, reason, created_at, posted_at"

const (
	Posted            = "posted"
	Declined          = "declined"
	InsufficientFunds = "insufficient_funds"
)

func (s *Service) TopUp(ctx context.Context, userID, walletID, amount string) (Transfer, error) {
	currency, units, err := s.walletAmount(ctx, userID, walletID, amount)
	if err != nil {
		return Transfer{}, err
	}
	system, err := s.systemAccount(ctx, walletID, currency)
	if err != nil {
		return Transfer{}, err
	}
	return s.post(ctx, "top_up", system, walletID, currency, units)
}

func (s *Service) Withdraw(ctx context.Context, userID, walletID, amount string) (Transfer, error) {
	currency, units, err := s.walletAmount(ctx, userID, walletID, amount)
	if err != nil {
		return Transfer{}, err
	}
	system, err := s.systemAccount(ctx, walletID, currency)
	if err != nil {
		return Transfer{}, err
	}
	return s.post(ctx, "withdrawal", walletID, system, currency, units)
}

func (s *Service) walletAmount(ctx context.Context, userID, walletID, amount string) (string, int64, error) {
	if !database.IsID(walletID) {
		return "", 0, ErrWalletNotFound
	}
	var currency money.Currency
	err := s.db.QueryRow(ctx,
		`SELECT currencies.code, currencies.decimals
		FROM accounts JOIN currencies ON currencies.code = accounts.currency
		WHERE accounts.id = $1 AND accounts.user_id = $2 AND accounts.closed_at IS NULL`,
		walletID, userID).Scan(&currency.Code, &currency.Decimals)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, ErrWalletNotFound
	}
	if err != nil {
		return "", 0, err
	}

	units, err := money.Parse(amount, currency)
	return currency.Code, units, err
}

func (s *Service) systemAccount(ctx context.Context, walletID, currency string) (string, error) {
	var id string
	err := s.db.QueryRow(ctx,
		`SELECT id FROM accounts WHERE kind = 'system' AND currency = $1
		ORDER BY md5(id::text || $2) LIMIT 1`,
		currency, walletID).Scan(&id)
	return id, err
}

func (s *Service) post(ctx context.Context, kind, from, to, currency string, amount int64) (Transfer, error) {
	var transfer Transfer
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT FROM accounts WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`, from, to); err != nil {
			return err
		}

		debited, err := changeBalance(ctx, tx, from, -amount)
		if err != nil {
			return err
		}
		if !debited {
			transfer, err = insertTransfer(ctx, tx,
				`INSERT INTO transfers (kind, from_account, to_account, currency, amount, to_currency, to_amount, rate, status, reason)
				VALUES ($1, $2, $3, $4, $5, $4, $5, 1, 'declined', $6)`,
				kind, from, to, currency, amount, InsufficientFunds)
			return err
		}

		credited, err := changeBalance(ctx, tx, to, amount)
		if err != nil {
			return err
		}
		if !credited {
			return ErrWalletNotFound
		}

		transfer, err = insertTransfer(ctx, tx,
			`INSERT INTO transfers (kind, from_account, to_account, currency, amount, to_currency, to_amount, rate, status, posted_at)
			VALUES ($1, $2, $3, $4, $5, $4, $5, 1, 'posted', now())`,
			kind, from, to, currency, amount)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1, $2, $4, $5), ($1, $3, $4, $6)`,
			transfer.ID, from, to, currency, -amount, amount)
		return err
	})
	return transfer, err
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

func insertTransfer(ctx context.Context, tx pgx.Tx, insert string, args ...any) (Transfer, error) {
	rows, _ := tx.Query(ctx, insert+` RETURNING `+transferColumns, args...)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Transfer])
}
