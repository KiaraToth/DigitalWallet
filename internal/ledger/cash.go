package ledger

import (
	"context"
	"errors"
	"math/big"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/database"
	"digitalwallet/internal/money"
)

func (s *Service) TopUp(ctx context.Context, userID, key, walletID, amount string) (Transfer, error) {
	return s.moveCash(ctx, userID, key, request{Kind: "top_up", Wallet: walletID, Amount: amount})
}

func (s *Service) Withdraw(ctx context.Context, userID, key, walletID, amount string) (Transfer, error) {
	return s.moveCash(ctx, userID, key, request{Kind: "withdrawal", Wallet: walletID, Amount: amount})
}

func (s *Service) moveCash(ctx context.Context, userID, key string, req request) (Transfer, error) {
	if replayed, found, err := s.replay(ctx, userID, key, req); found || err != nil {
		return replayed, err
	}

	currency, units, err := s.walletAmount(ctx, userID, req.Wallet, req.Amount)
	if err != nil {
		return Transfer{}, err
	}
	system, err := s.systemAccount(ctx, req.Wallet, currency.Code)
	if err != nil {
		return Transfer{}, err
	}

	t := newTransfer{kind: req.Kind, from: system, to: req.Wallet,
		currency: currency.Code, amount: units, toCurrency: currency.Code, toAmount: units, rate: "1"}
	if req.Kind == "withdrawal" {
		t.from, t.to = req.Wallet, system
	}
	legs := []leg{{t.from, t.currency, -units}, {t.to, t.currency, units}}

	return s.counted(s.withKey(ctx, userID, key, req, func(tx pgx.Tx) (Transfer, error) {
		transfer, err := post(ctx, tx, t, Posted, legs)
		if err != nil || transfer.Status != Posted {
			return transfer, err
		}
		return transfer, writeOutbox(ctx, tx, transfer.ID)
	}))
}

func (s *Service) walletAmount(ctx context.Context, userID, walletID, amount string) (money.Currency, int64, error) {
	if !database.IsID(walletID) {
		return money.Currency{}, 0, ErrWalletNotFound
	}
	currency, err := scanCurrency(s.db.QueryRow(ctx,
		`SELECT currencies.code, currencies.decimals, currencies.rate::text
		FROM accounts JOIN currencies ON currencies.code = accounts.currency
		WHERE accounts.id = $1 AND accounts.user_id = $2 AND accounts.closed_at IS NULL`,
		walletID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return money.Currency{}, 0, ErrWalletNotFound
	}
	if err != nil {
		return money.Currency{}, 0, err
	}

	units, err := money.Parse(amount, currency)
	return currency, units, err
}

func (s *Service) systemAccount(ctx context.Context, walletID, currency string) (string, error) {
	var id string
	err := s.db.QueryRow(ctx,
		`SELECT id FROM accounts WHERE kind = 'system' AND currency = $1
		ORDER BY md5(id::text || $2) LIMIT 1`,
		currency, walletID).Scan(&id)
	return id, err
}

func scanCurrency(row pgx.Row) (money.Currency, error) {
	var currency money.Currency
	var rate string
	if err := row.Scan(&currency.Code, &currency.Decimals, &rate); err != nil {
		return money.Currency{}, err
	}
	currency.Rate, _ = new(big.Rat).SetString(rate)
	return currency, nil
}
