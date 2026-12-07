package ledger

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/database"
)

const (
	AnalystDeclined = "analyst_declined"
	HoldExpired     = "hold_expired"
)

var ErrHoldNotFound = errors.New("no held transfer has this ID")

var errHoldsShort = errors.New("the holds account doesn't cover the held amount")

func (s *Service) ApproveHold(ctx context.Context, adminID, transferID string) (Transfer, error) {
	transfer, err := s.resolve(ctx, transferID, adminID, "")
	if err == nil {
		s.recordPosted(ctx, transfer)
	}
	return transfer, err
}

func (s *Service) DeclineHold(ctx context.Context, adminID, transferID string) (Transfer, error) {
	return s.resolve(ctx, transferID, adminID, AnalystDeclined)
}

func (s *Service) ExpireHolds(ctx context.Context, olderThan time.Duration) (int, error) {
	rows, _ := s.db.Query(ctx,
		`SELECT id FROM transfers WHERE status = 'held' AND created_at < now() - $1::interval ORDER BY created_at`,
		olderThan)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}

	expired := 0
	for _, id := range ids {
		_, err := s.resolve(ctx, id, "", HoldExpired)
		if errors.Is(err, ErrHoldNotFound) {
			continue
		}
		if err != nil {
			return expired, err
		}
		expired++
		s.metrics.HoldsExpired(1)
	}
	return expired, nil
}

func (s *Service) resolve(ctx context.Context, transferID, adminID, declineReason string) (Transfer, error) {
	if !database.IsID(transferID) {
		return Transfer{}, ErrHoldNotFound
	}

	var resolved Transfer
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `SELECT `+transferColumns+` FROM transfers WHERE id = $1 AND status = 'held' FOR UPDATE`, transferID)
		held, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Transfer])
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrHoldNotFound
		}
		if err != nil {
			return err
		}
		holds, err := serviceAccount(ctx, tx, "holds", held.Currency)
		if err != nil {
			return err
		}

		status, receiverWallet := Declined, ""
		legs := []leg{{holds, held.Currency, -held.Amount}, {held.FromAccount, held.Currency, held.Amount}}
		if declineReason == "" {
			status = Posted
			if receiverWallet, err = openReceiverWallet(ctx, tx, held); err != nil {
				return err
			}
			legs, err = paymentLegs(ctx, tx, newTransfer{from: holds, to: receiverWallet,
				currency: held.Currency, amount: held.Amount, toCurrency: held.ToCurrency, toAmount: held.ToAmount})
			if err != nil {
				return err
			}
		}

		moved, err := move(ctx, tx, legs)
		if err != nil {
			return err
		}
		if !moved {
			return errHoldsShort
		}
		if err := writeEntries(ctx, tx, held.ID, legs); err != nil {
			return err
		}
		rows, _ = tx.Query(ctx,
			`UPDATE transfers SET
				status = $2,
				reason = NULLIF($3, ''),
				to_account = coalesce(NULLIF($4, '')::uuid, to_account),
				posted_at = CASE WHEN $2 = 'posted' THEN now() END,
				resolved_by = NULLIF($5, '')::uuid,
				resolved_at = now()
			WHERE id = $1
			RETURNING `+transferColumns,
			held.ID, status, declineReason, receiverWallet, adminID)
		if resolved, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Transfer]); err != nil {
			return err
		}
		if status == Posted {
			return writeOutbox(ctx, tx, held.ID)
		}
		return nil
	})
	if err == nil {
		s.counted(resolved, nil)
	}
	return resolved, err
}

func openReceiverWallet(ctx context.Context, tx pgx.Tx, held Transfer) (string, error) {
	if held.ToAccount != nil {
		var open bool
		if err := tx.QueryRow(ctx, `SELECT closed_at IS NULL FROM accounts WHERE id = $1`, *held.ToAccount).Scan(&open); err != nil {
			return "", err
		}
		if open {
			return *held.ToAccount, nil
		}
	}

	var wallet string
	err := tx.QueryRow(ctx,
		`SELECT id FROM accounts WHERE user_id = $1 AND currency = $2 AND closed_at IS NULL
		ORDER BY created_at, id LIMIT 1`,
		*held.ToUser, held.ToCurrency).Scan(&wallet)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx,
			`INSERT INTO accounts (kind, user_id, currency) VALUES ('user', $1, $2) RETURNING id`,
			*held.ToUser, held.ToCurrency).Scan(&wallet)
	}
	return wallet, err
}
