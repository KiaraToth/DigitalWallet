package ledger

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/database"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/money"
)

type SendRequest struct {
	FromWallet string
	ToUser     string
	ToWallet   string
	Amount     string
}

var (
	ErrNoReceiver       = errors.New("name the receiver by usertag or by wallet, not both")
	ErrReceiverNotFound = errors.New("the receiver was not found")
	ErrSendToSelf       = errors.New("you can't send money to yourself")
)

type receiver struct {
	userID   string
	wallet   string
	currency money.Currency
}

func (s *Service) Send(ctx context.Context, userID, key string, send SendRequest) (Transfer, error) {
	req := request{Kind: "transfer", Wallet: send.FromWallet, ToUser: send.ToUser, ToWallet: send.ToWallet, Amount: send.Amount}
	if replayed, found, err := s.replay(ctx, userID, key, req); found || err != nil {
		return replayed, err
	}

	from, units, err := s.walletAmount(ctx, userID, send.FromWallet, send.Amount)
	if err != nil {
		return Transfer{}, err
	}
	to, err := s.receiver(ctx, userID, from, send)
	if err != nil {
		return Transfer{}, err
	}
	toUnits, err := money.Convert(units, from, to.currency)
	if err != nil {
		return Transfer{}, err
	}
	t := newTransfer{kind: "transfer", from: send.FromWallet, toUser: to.userID, to: to.wallet,
		currency: from.Code, amount: units, toCurrency: to.currency.Code, toAmount: toUnits,
		rate: new(big.Rat).Quo(to.currency.Rate, from.Rate).FloatString(12)}

	decision, err := s.checker.Check(ctx, send.FromWallet, units, from)
	if err != nil {
		return Transfer{}, err
	}

	transfer, err := s.withKey(ctx, userID, key, req, func(tx pgx.Tx) (Transfer, error) {
		transfer, err := settle(ctx, tx, t, decision)
		if err != nil {
			return Transfer{}, err
		}
		decisionID, err := saveDecision(ctx, tx, transfer.ID, t.from, decision)
		if err != nil {
			return Transfer{}, err
		}
		transfer.DecisionID = &decisionID
		return transfer, nil
	})
	if err == nil {
		s.recordPosted(ctx, transfer)
	}
	return s.counted(transfer, err)
}

// recordPosted tells the fraud check about a send that is now posted, so the next check counts it.
func (s *Service) recordPosted(ctx context.Context, transfer Transfer) {
	if transfer.Kind == "transfer" && transfer.Status == Posted && transfer.PostedAt != nil {
		s.checker.Posted(ctx, transfer.FromAccount, transfer.ID, transfer.Amount, *transfer.PostedAt)
	}
}

func (s *Service) receiver(ctx context.Context, senderID string, from money.Currency, send SendRequest) (receiver, error) {
	switch {
	case send.ToWallet != "" && send.ToUser == "":
		if !database.IsID(send.ToWallet) {
			return receiver{}, ErrReceiverNotFound
		}
		to := receiver{wallet: send.ToWallet}
		var rate string
		err := s.db.QueryRow(ctx,
			`SELECT accounts.user_id, currencies.code, currencies.decimals, currencies.rate::text
			FROM accounts JOIN currencies ON currencies.code = accounts.currency
			WHERE accounts.id = $1 AND accounts.kind = 'user' AND accounts.closed_at IS NULL`,
			send.ToWallet).Scan(&to.userID, &to.currency.Code, &to.currency.Decimals, &rate)
		if errors.Is(err, pgx.ErrNoRows) {
			return receiver{}, ErrReceiverNotFound
		}
		if err != nil {
			return receiver{}, err
		}
		if to.userID == senderID {
			return receiver{}, ErrSendToSelf
		}
		to.currency.Rate, _ = new(big.Rat).SetString(rate)
		return to, nil

	case send.ToUser != "" && send.ToWallet == "":
		to := receiver{currency: from}
		tag := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(send.ToUser), "@"))
		err := s.db.QueryRow(ctx, `SELECT id FROM users WHERE tag = $1`, tag).Scan(&to.userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return receiver{}, ErrReceiverNotFound
		}
		if err != nil {
			return receiver{}, err
		}
		if to.userID == senderID {
			return receiver{}, ErrSendToSelf
		}
		err = s.db.QueryRow(ctx,
			`SELECT id FROM accounts WHERE user_id = $1 AND currency = $2 AND closed_at IS NULL
			ORDER BY created_at, id LIMIT 1`,
			to.userID, from.Code).Scan(&to.wallet)
		if errors.Is(err, pgx.ErrNoRows) {
			return to, nil
		}
		return to, err
	}
	return receiver{}, ErrNoReceiver
}

func settle(ctx context.Context, tx pgx.Tx, t newTransfer, decision fraud.Decision) (Transfer, error) {
	switch decision.Answer {
	case fraud.Decline:
		reason := DeclinedByRule
		if decision.Fallback {
			reason = DeclinedByTimeout
		}
		return record(ctx, tx, t, Declined, reason)

	case fraud.Hold:
		holds, err := serviceAccount(ctx, tx, "holds", t.currency)
		if err != nil {
			return Transfer{}, err
		}
		return post(ctx, tx, t, Held, []leg{{t.from, t.currency, -t.amount}, {holds, t.currency, t.amount}})
	}

	if t.to == "" {
		enough, err := hasFunds(ctx, tx, t.from, t.amount)
		if err != nil {
			return Transfer{}, err
		}
		if !enough {
			return record(ctx, tx, t, Declined, InsufficientFunds)
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO accounts (kind, user_id, currency) VALUES ('user', $1, $2) RETURNING id`,
			t.toUser, t.toCurrency).Scan(&t.to); err != nil {
			return Transfer{}, err
		}
	}

	legs, err := paymentLegs(ctx, tx, t)
	if err != nil {
		return Transfer{}, err
	}
	transfer, err := post(ctx, tx, t, Posted, legs)
	if err != nil || transfer.Status != Posted {
		return transfer, err
	}
	return transfer, writeOutbox(ctx, tx, transfer.ID)
}

func paymentLegs(ctx context.Context, tx pgx.Tx, t newTransfer) ([]leg, error) {
	if t.currency == t.toCurrency {
		return []leg{{t.from, t.currency, -t.amount}, {t.to, t.currency, t.amount}}, nil
	}
	fxFrom, err := serviceAccount(ctx, tx, "fx", t.currency)
	if err != nil {
		return nil, err
	}
	fxTo, err := serviceAccount(ctx, tx, "fx", t.toCurrency)
	if err != nil {
		return nil, err
	}
	return []leg{
		{t.from, t.currency, -t.amount},
		{fxFrom, t.currency, t.amount},
		{fxTo, t.toCurrency, -t.toAmount},
		{t.to, t.toCurrency, t.toAmount},
	}, nil
}

func hasFunds(ctx context.Context, tx pgx.Tx, accountID string, amount int64) (bool, error) {
	var enough bool
	err := tx.QueryRow(ctx, `SELECT balance >= $2 FROM accounts WHERE id = $1 FOR UPDATE`, accountID, amount).Scan(&enough)
	return enough, err
}

func saveDecision(ctx context.Context, tx pgx.Tx, transferID, accountID string, decision fraud.Decision) (int64, error) {
	var inputs any
	if decision.Inputs != nil {
		inputs = decision.Inputs
	}
	var id int64
	err := tx.QueryRow(ctx,
		`INSERT INTO decisions (transfer_id, account_id, answer, rule_id, rule_set_version, inputs, fallback, duration_ms)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8)
		RETURNING id`,
		transferID, accountID, decision.Answer, decision.RuleID, decision.RuleSetVersion,
		inputs, decision.Fallback, float64(decision.Duration)/float64(time.Millisecond)).Scan(&id)
	return id, err
}

// writeOutbox saves the event for a posted transfer in the same transaction as the transfer.
func writeOutbox(ctx context.Context, tx pgx.Tx, transferID string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO outbox (transfer_id, message_key, payload)
		SELECT id, (CASE WHEN kind = 'top_up' THEN to_account ELSE from_account END)::text, jsonb_build_object(
			'transfer_id', id, 'from_account', from_account, 'to_account', to_account,
			'amount', amount, 'currency', currency, 'to_amount', to_amount, 'to_currency', to_currency,
			'posted_at', posted_at)
		FROM transfers WHERE id = $1`,
		transferID)
	return err
}
