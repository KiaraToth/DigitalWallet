package ledger

import (
	"context"
	"errors"
	"math/big"
	"strings"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/database"
	"digitalwallet/internal/money"
)

type HistoryItem struct {
	Transfer
	FromTag *string
	ToTag   *string
}

var (
	ErrBaseRate    = errors.New("the base currency's rate is always 1")
	ErrInvalidRate = errors.New("the rate must be a positive decimal number with up to 8 decimals")
)

var rateFormat = money.Currency{Decimals: 8}

const historySelect = `SELECT ` + transferColumns + `, from_owner.tag, to_owner.tag
	FROM transfers
	JOIN accounts AS sender ON sender.id = transfers.from_account
	LEFT JOIN accounts AS receiver ON receiver.id = transfers.to_account
	LEFT JOIN users AS from_owner ON from_owner.id = sender.user_id
	LEFT JOIN users AS to_owner ON to_owner.id = coalesce(transfers.to_user, receiver.user_id)`

func (s *Service) History(ctx context.Context, userID, walletID string, limit int) ([]HistoryItem, error) {
	if walletID != "" {
		if !database.IsID(walletID) {
			return nil, ErrWalletNotFound
		}
		var mine bool
		err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1 AND user_id = $2)`, walletID, userID).Scan(&mine)
		if err != nil {
			return nil, err
		}
		if !mine {
			return nil, ErrWalletNotFound
		}
	}

	rows, _ := s.db.Query(ctx, historySelect+`
		WHERE (sender.user_id = $1 OR (receiver.user_id = $1 AND transfers.status = 'posted'))
			AND ($2 = '' OR transfers.from_account::text = $2 OR transfers.to_account::text = $2)
		ORDER BY transfers.created_at DESC, transfers.id
		LIMIT $3`,
		userID, walletID, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[HistoryItem])
}

func (s *Service) Holds(ctx context.Context, limit int) ([]HistoryItem, error) {
	rows, _ := s.db.Query(ctx, historySelect+`
		WHERE transfers.status = 'held'
		ORDER BY transfers.created_at
		LIMIT $1`,
		limit)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[HistoryItem])
}

func (s *Service) Currencies(ctx context.Context) (all []money.Currency, base money.Currency, err error) {
	rows, err := s.db.Query(ctx, `SELECT code, decimals, rate::text, is_base FROM currencies ORDER BY NOT is_base, code`)
	if err != nil {
		return nil, money.Currency{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var currency money.Currency
		var rate string
		var isBase bool
		if err := rows.Scan(&currency.Code, &currency.Decimals, &rate, &isBase); err != nil {
			return nil, money.Currency{}, err
		}
		currency.Rate, _ = new(big.Rat).SetString(rate)
		all = append(all, currency)
		if isBase {
			base = currency
		}
	}
	return all, base, rows.Err()
}

func (s *Service) SetRate(ctx context.Context, code, rate string) error {
	units, err := money.Parse(rate, rateFormat)
	if err != nil {
		return ErrInvalidRate
	}
	code = strings.ToUpper(strings.TrimSpace(code))

	var isBase bool
	err = s.db.QueryRow(ctx, `SELECT is_base FROM currencies WHERE code = $1`, code).Scan(&isBase)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownCurrency
	}
	if err != nil {
		return err
	}
	if isBase {
		return ErrBaseRate
	}
	_, err = s.db.Exec(ctx, `UPDATE currencies SET rate = $2, updated_at = now() WHERE code = $1`, code, money.Format(units, rateFormat))
	return err
}
