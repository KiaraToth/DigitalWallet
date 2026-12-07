// Package apikeys issues and checks the keys that programs use instead of a browser session.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/database"
)

const (
	Wallet = "wallet"
	Admin  = "admin"

	// MaxActive keeps a user from filling the table with keys.
	MaxActive = 20

	maxNameLength = 50
	keyPrefix     = "dw_"
)

var (
	ErrInvalidKey      = errors.New("the API key is missing, wrong or revoked")
	ErrInvalidName     = errors.New("the key name must be 1 to 50 characters")
	ErrInvalidScope    = errors.New("the scope must be wallet or admin")
	ErrScopeNotAllowed = errors.New("only admins can make a key with the admin scope")
	ErrTooManyKeys     = errors.New("you already have 20 active API keys; revoke one first")
	ErrKeyNotFound     = errors.New("the API key was not found")
)

type Key struct {
	ID         string
	Name       string
	Prefix     string
	Scope      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// Caller is who a valid key stands for.
type Caller struct {
	KeyID  string
	UserID string
	Scope  string
}

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

const keyColumns = "id, name, prefix, scope, created_at, last_used_at"

// Create makes a key for the user and returns it with its secret text.
func (s *Service) Create(ctx context.Context, userID string, isAdmin bool, name, scope string) (Key, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength {
		return Key{}, "", ErrInvalidName
	}
	if scope != Wallet && scope != Admin {
		return Key{}, "", ErrInvalidScope
	}
	if scope == Admin && !isAdmin {
		return Key{}, "", ErrScopeNotAllowed
	}

	prefix := strings.ToLower(rand.Text()[:8])
	secret := keyPrefix + prefix + "_" + rand.Text()

	var key Key
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		var active int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM api_keys WHERE user_id = $1 AND revoked_at IS NULL`, userID).Scan(&active); err != nil {
			return err
		}
		if active >= MaxActive {
			return ErrTooManyKeys
		}

		rows, _ := tx.Query(ctx,
			`INSERT INTO api_keys (user_id, name, prefix, key_hash, scope) VALUES ($1, $2, $3, $4, $5)
			RETURNING `+keyColumns,
			userID, name, prefix, hash(secret), scope)
		var err error
		key, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Key])
		return err
	})
	if err != nil {
		return Key{}, "", err
	}
	return key, secret, nil
}

// Authenticate finds the key, records that it was used and says who it is for.
func (s *Service) Authenticate(ctx context.Context, secret string) (Caller, error) {
	if !strings.HasPrefix(secret, keyPrefix) || len(secret) > 100 {
		return Caller{}, ErrInvalidKey
	}

	var caller Caller
	err := s.db.QueryRow(ctx,
		`UPDATE api_keys SET last_used_at = now()
		WHERE key_hash = $1 AND revoked_at IS NULL
		RETURNING id, user_id, scope`,
		hash(secret)).Scan(&caller.KeyID, &caller.UserID, &caller.Scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return Caller{}, ErrInvalidKey
	}
	return caller, err
}

// List returns the user's active keys, newest first.
func (s *Service) List(ctx context.Context, userID string) ([]Key, error) {
	rows, _ := s.db.Query(ctx,
		`SELECT `+keyColumns+` FROM api_keys WHERE user_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC, id`,
		userID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Key])
}

// Revoke stops a key of this user from working, for good.
func (s *Service) Revoke(ctx context.Context, userID, keyID string) error {
	if !database.IsID(keyID) {
		return ErrKeyNotFound
	}
	result, err := s.db.Exec(ctx,
		`UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`,
		keyID, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrKeyNotFound
	}
	return nil
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}
