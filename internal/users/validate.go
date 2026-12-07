package users

import (
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidEmail    = errors.New("the email address is not valid")
	ErrInvalidTag      = errors.New("the usertag must be 3 to 20 letters, digits or underscores")
	ErrInvalidName     = errors.New("the name must be 1 to 100 characters")
	ErrInvalidPassword = errors.New("the password must be 8 to 72 bytes long")
	ErrInvalidTimeZone = errors.New("the time zone is not known")
)

func normalizeEmail(text string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(text))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func normalizeTag(text string) (string, error) {
	tag := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(text), "@"))
	if len(tag) < 3 || len(tag) > 20 {
		return "", ErrInvalidTag
	}
	for _, character := range tag {
		if !isTagCharacter(character) {
			return "", ErrInvalidTag
		}
	}
	return tag, nil
}

func isTagCharacter(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func normalizeName(text string) (string, error) {
	name := strings.TrimSpace(text)
	if length := utf8.RuneCountInString(name); length < 1 || length > 100 {
		return "", ErrInvalidName
	}
	return name, nil
}

func checkTimeZone(name string) error {
	if name == "" || name == "Local" {
		return ErrInvalidTimeZone
	}
	if _, err := time.LoadLocation(name); err != nil {
		return ErrInvalidTimeZone
	}
	return nil
}

func hashPassword(password string) (string, error) {
	if len(password) < 8 || len(password) > 72 {
		return "", ErrInvalidPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func passwordMatches(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
