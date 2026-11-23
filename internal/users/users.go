package users

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type User struct {
	ID                string
	Email             string
	Tag               string
	Name              string
	TimeZone          string
	IsAdmin           bool
	PasswordChangedAt time.Time
	CreatedAt         time.Time
}

const userColumns = "id, email, tag, name, time_zone, is_admin, password_changed_at, created_at"

type SignUpForm struct {
	Email    string
	Tag      string
	Name     string
	Password string
}

type Profile struct {
	Email    string
	Name     string
	TimeZone string
}

var (
	ErrEmailTaken    = errors.New("the email address is already registered")
	ErrTagTaken      = errors.New("the usertag is taken")
	ErrWrongPassword = errors.New("the current password is wrong")
	ErrUserNotFound  = errors.New("the user was not found")
)

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) SignUp(ctx context.Context, form SignUpForm) (User, error) {
	email, emailErr := normalizeEmail(form.Email)
	tag, tagErr := normalizeTag(form.Tag)
	name, nameErr := normalizeName(form.Name)
	hash, passwordErr := hashPassword(form.Password)
	if err := errors.Join(emailErr, tagErr, nameErr, passwordErr); err != nil {
		return User{}, err
	}

	rows, _ := s.db.Query(ctx,
		`INSERT INTO users (email, tag, name, password_hash) VALUES ($1, $2, $3, $4) RETURNING `+userColumns,
		email, tag, name, hash)
	user, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[User])
	return user, takenError(err)
}

func (s *Service) User(ctx context.Context, id string) (User, error) {
	rows, _ := s.db.Query(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	user, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[User])
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	return user, err
}

func (s *Service) UpdateProfile(ctx context.Context, userID string, profile Profile) (User, error) {
	email, emailErr := normalizeEmail(profile.Email)
	name, nameErr := normalizeName(profile.Name)
	if err := errors.Join(emailErr, nameErr, checkTimeZone(profile.TimeZone)); err != nil {
		return User{}, err
	}

	rows, _ := s.db.Query(ctx,
		`UPDATE users SET email = $2, name = $3, time_zone = $4 WHERE id = $1 RETURNING `+userColumns,
		userID, email, name, profile.TimeZone)
	user, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[User])
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	return user, takenError(err)
}

func (s *Service) ChangePassword(ctx context.Context, userID, keepSessionID, currentPassword, newPassword string) error {
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var currentHash string
		err := tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&currentHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		if !passwordMatches(currentHash, currentPassword) {
			return ErrWrongPassword
		}

		if _, err := tx.Exec(ctx,
			`UPDATE users SET password_hash = $2, password_changed_at = now() WHERE id = $1`,
			userID, newHash); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND id <> $2 AND revoked_at IS NULL`,
			userID, keepSessionID)
		return err
	})
}

func SetAdmin(ctx context.Context, owner *pgxpool.Pool, tag string, isAdmin bool) error {
	tag, err := normalizeTag(tag)
	if err != nil {
		return err
	}
	result, err := owner.Exec(ctx, `UPDATE users SET is_admin = $2 WHERE tag = $1`, tag, isAdmin)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

const uniqueViolation = "23505"

func takenError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != uniqueViolation {
		return err
	}
	switch pgErr.ConstraintName {
	case "users_email_key":
		return ErrEmailTaken
	case "users_tag_key":
		return ErrTagTaken
	}
	return err
}
