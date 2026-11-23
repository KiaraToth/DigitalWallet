package ledger

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/database"
	"digitalwallet/internal/fraud"
)

type Wallet struct {
	ID        string
	Currency  string
	Balance   int64
	Held      int64
	CreatedAt time.Time
}

const walletColumns = `accounts.id, accounts.currency, accounts.balance,
	(SELECT coalesce(sum(amount), 0) FROM transfers WHERE from_account = accounts.id AND status = 'held'),
	accounts.created_at`

var (
	ErrWalletNotFound  = errors.New("the wallet was not found")
	ErrUnknownCurrency = errors.New("the currency is not supported")
	ErrWalletNotEmpty  = errors.New("only an empty wallet with no held sends can be removed")
)

type Service struct {
	db      *pgxpool.Pool
	checker *fraud.Checker
}

func NewService(db *pgxpool.Pool, checker *fraud.Checker) *Service {
	return &Service{db: db, checker: checker}
}

func (s *Service) OpenWallet(ctx context.Context, userID, currency string) (Wallet, error) {
	rows, _ := s.db.Query(ctx,
		`INSERT INTO accounts (kind, user_id, currency)
		VALUES ('user', $1, COALESCE(NULLIF($2, ''), (SELECT code FROM currencies WHERE is_base)))
		RETURNING `+walletColumns,
		userID, strings.ToUpper(strings.TrimSpace(currency)))
	wallet, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Wallet])
	if violates(err, "accounts_currency_fkey") {
		return Wallet{}, ErrUnknownCurrency
	}
	return wallet, err
}

func (s *Service) Wallets(ctx context.Context, userID string) ([]Wallet, error) {
	rows, _ := s.db.Query(ctx,
		`SELECT `+walletColumns+` FROM accounts
		WHERE user_id = $1 AND closed_at IS NULL
		ORDER BY created_at, id`,
		userID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Wallet])
}

func (s *Service) CloseWallet(ctx context.Context, userID, walletID string) error {
	if !database.IsID(walletID) {
		return ErrWalletNotFound
	}
	result, err := s.db.Exec(ctx,
		`UPDATE accounts SET closed_at = now()
		WHERE id = $1 AND user_id = $2 AND closed_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM transfers WHERE from_account = $1 AND status = 'held')`,
		walletID, userID)
	if violates(err, "accounts_closed_only_when_empty") {
		return ErrWalletNotEmpty
	}
	if err != nil {
		return err
	}
	if result.RowsAffected() == 1 {
		return nil
	}

	var open bool
	err = s.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1 AND user_id = $2 AND closed_at IS NULL)`,
		walletID, userID).Scan(&open)
	if err != nil {
		return err
	}
	if open {
		return ErrWalletNotEmpty
	}
	return ErrWalletNotFound
}

func violates(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.ConstraintName == constraint
}
