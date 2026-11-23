package users

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeEmail(t *testing.T) {
	tests := []struct {
		text    string
		want    string
		wantErr error
	}{
		{"ana@example.com", "ana@example.com", nil},
		{"  Ana@Example.COM ", "ana@example.com", nil},
		{"ana", "", ErrInvalidEmail},
		{"ana@", "", ErrInvalidEmail},
		{"@example.com", "", ErrInvalidEmail},
		{"Ana <ana@example.com>", "", ErrInvalidEmail},
		{"", "", ErrInvalidEmail},
	}
	for _, test := range tests {
		got, err := normalizeEmail(test.text)
		if got != test.want || !errors.Is(err, test.wantErr) {
			t.Errorf("normalizeEmail(%q) = %q, %v; want %q, %v", test.text, got, err, test.want, test.wantErr)
		}
	}
}

func TestNormalizeTag(t *testing.T) {
	tests := []struct {
		text    string
		want    string
		wantErr error
	}{
		{"ana", "ana", nil},
		{"@Ana_1", "ana_1", nil},
		{" @bob ", "bob", nil},
		{"ab", "", ErrInvalidTag},
		{strings.Repeat("a", 21), "", ErrInvalidTag},
		{"a-b-c", "", ErrInvalidTag},
		{"jános", "", ErrInvalidTag},
		{"@", "", ErrInvalidTag},
	}
	for _, test := range tests {
		got, err := normalizeTag(test.text)
		if got != test.want || !errors.Is(err, test.wantErr) {
			t.Errorf("normalizeTag(%q) = %q, %v; want %q, %v", test.text, got, err, test.want, test.wantErr)
		}
	}
}

func TestPasswordLength(t *testing.T) {
	for _, password := range []string{"short", strings.Repeat("x", 73)} {
		if _, err := hashPassword(password); !errors.Is(err, ErrInvalidPassword) {
			t.Errorf("hashPassword(%d bytes) error = %v, want %v", len(password), err, ErrInvalidPassword)
		}
	}
	hash, err := hashPassword("correct horse")
	if err != nil || !passwordMatches(hash, "correct horse") || passwordMatches(hash, "wrong horse") {
		t.Fatalf("a hashed password must match itself and nothing else (err %v)", err)
	}
}
