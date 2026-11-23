package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

var (
	ErrMissingKey = errors.New("an Idempotency-Key of 1 to 255 characters is required")
	ErrKeyReused  = errors.New("this Idempotency-Key was used with a different request")
)

var errKeyTaken = errors.New("a concurrent request saved this Idempotency-Key")

type request struct {
	Kind     string `json:"kind"`
	Wallet   string `json:"wallet"`
	ToUser   string `json:"to_user,omitempty"`
	ToWallet string `json:"to_wallet,omitempty"`
	Amount   string `json:"amount"`
}

func (r request) hash() string {
	body, _ := json.Marshal(r)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func (s *Service) replay(ctx context.Context, userID, key string, req request) (Transfer, bool, error) {
	if key == "" || len(key) > 255 {
		return Transfer{}, false, ErrMissingKey
	}

	var hash, response string
	err := s.db.QueryRow(ctx,
		`SELECT request_hash, response_body FROM idempotency_keys WHERE user_id = $1 AND key = $2`,
		userID, key).Scan(&hash, &response)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, false, nil
	}
	if err != nil {
		return Transfer{}, false, err
	}
	if hash != req.hash() {
		return Transfer{}, true, ErrKeyReused
	}

	var transfer Transfer
	err = json.Unmarshal([]byte(response), &transfer)
	return transfer, true, err
}

func (s *Service) withKey(ctx context.Context, userID, key string, req request, work func(pgx.Tx) (Transfer, error)) (Transfer, error) {
	var transfer Transfer
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var keyID int64
		err := tx.QueryRow(ctx,
			`INSERT INTO idempotency_keys (user_id, key, request_hash) VALUES ($1, $2, $3)
			ON CONFLICT (user_id, key) DO NOTHING
			RETURNING id`,
			userID, key, req.hash()).Scan(&keyID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errKeyTaken
		}
		if err != nil {
			return err
		}

		transfer, err = work(tx)
		if err != nil {
			return err
		}
		response, err := json.Marshal(transfer)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE idempotency_keys SET transfer_id = $2, response_body = $3 WHERE id = $1`,
			keyID, transfer.ID, string(response))
		return err
	})

	if errors.Is(err, errKeyTaken) {
		transfer, _, err = s.replay(ctx, userID, key, req)
	}
	return transfer, err
}
