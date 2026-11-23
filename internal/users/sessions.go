package users

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
)

const (
	idleTimeout = 12 * time.Hour
	rememberFor = 30 * 24 * time.Hour
)

type Session struct {
	ID         string
	UserAgent  string
	Remember   bool
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

var (
	ErrWrongCredentials = errors.New("the email or password is wrong")
	ErrNotSignedIn      = errors.New("not signed in")
	ErrSessionNotFound  = errors.New("the session was not found")
)

var hashForUnknownEmail, _ = bcrypt.GenerateFromPassword([]byte("no account has this email"), bcrypt.DefaultCost)

func (s *Service) SignIn(ctx context.Context, email, password, userAgent string, remember bool) (string, error) {
	var userID, hash string
	err := s.db.QueryRow(ctx,
		`SELECT id, password_hash FROM users WHERE email = $1`,
		strings.ToLower(strings.TrimSpace(email))).Scan(&userID, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		bcrypt.CompareHashAndPassword(hashForUnknownEmail, []byte(password))
		return "", ErrWrongCredentials
	}
	if err != nil {
		return "", err
	}
	if !passwordMatches(hash, password) {
		return "", ErrWrongCredentials
	}

	lifetime := idleTimeout
	if remember {
		lifetime = rememberFor
	}
	token := rand.Text()
	_, err = s.db.Exec(ctx,
		`INSERT INTO sessions (token_hash, user_id, user_agent, remember, expires_at)
		VALUES ($1, $2, $3, $4, now() + $5::interval)`,
		hashToken(token), userID, userAgent, remember, lifetime)
	return token, err
}

func (s *Service) Authenticate(ctx context.Context, token string) (User, string, error) {
	var sessionID, userID string
	err := s.db.QueryRow(ctx,
		`UPDATE sessions SET
			last_seen_at = now(),
			expires_at = CASE WHEN remember THEN expires_at ELSE now() + $2::interval END
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
		RETURNING id, user_id`,
		hashToken(token), idleTimeout).Scan(&sessionID, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, "", ErrNotSignedIn
	}
	if err != nil {
		return User{}, "", err
	}

	user, err := s.User(ctx, userID)
	return user, sessionID, err
}

func (s *Service) SignOut(ctx context.Context, sessionID string) error {
	_, err := s.db.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, sessionID)
	return err
}

func (s *Service) Sessions(ctx context.Context, userID string) ([]Session, error) {
	rows, _ := s.db.Query(ctx,
		`SELECT id, user_agent, remember, created_at, last_seen_at, expires_at FROM sessions
		WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC`,
		userID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Session])
}

func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	if !isID(sessionID) {
		return ErrSessionNotFound
	}
	result, err := s.db.Exec(ctx,
		`UPDATE sessions SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`,
		sessionID, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func isID(text string) bool {
	var id pgtype.UUID
	return id.Scan(text) == nil
}
