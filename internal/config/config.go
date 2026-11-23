package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	DatabaseURL      string
	OwnerDatabaseURL string

	Address      string
	SecureCookie bool

	FraudTimeLimit time.Duration
	FraudFallback  string

	HoldExpiry      time.Duration
	HoldExpiryCheck time.Duration
	DriftCheck      time.Duration
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("reading .env: %w", err)
	}

	var settings reader
	cfg := Config{
		DatabaseURL:      settings.required("DATABASE_URL"),
		OwnerDatabaseURL: settings.required("OWNER_DATABASE_URL"),

		Address:      settings.text("ADDRESS", "127.0.0.1:8080"),
		SecureCookie: settings.yesNo("SECURE_COOKIE", false),

		FraudTimeLimit: settings.number("FRAUD_TIME_LIMIT_MS", 100, time.Millisecond),
		FraudFallback:  settings.oneOf("FRAUD_FALLBACK_ACTION", "hold", "decline"),

		HoldExpiry:      settings.number("HOLD_EXPIRY_HOURS", 24, time.Hour),
		HoldExpiryCheck: settings.number("HOLD_EXPIRY_CHECK_SECONDS", 60, time.Second),
		DriftCheck:      settings.number("DRIFT_CHECK_SECONDS", 300, time.Second),
	}
	if len(settings.problems) > 0 {
		return Config{}, fmt.Errorf("settings: %s (see .env.example)", strings.Join(settings.problems, "; "))
	}
	return cfg, nil
}

type reader struct {
	problems []string
}

func (r *reader) required(name string) string {
	value := os.Getenv(name)
	if value == "" {
		r.problems = append(r.problems, name+" is missing")
	}
	return value
}

func (r *reader) text(name, fallback string) string {
	return cmp.Or(os.Getenv(name), fallback)
}

func (r *reader) yesNo(name string, fallback bool) bool {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		r.problems = append(r.problems, name+" must be true or false")
	}
	return parsed
}

func (r *reader) number(name string, fallback int, unit time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return time.Duration(fallback) * unit
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		r.problems = append(r.problems, name+" must be a whole number above 0")
	}
	return time.Duration(parsed) * unit
}

func (r *reader) oneOf(name string, allowed ...string) string {
	value := cmp.Or(os.Getenv(name), allowed[0])
	if !slices.Contains(allowed, value) {
		r.problems = append(r.problems, fmt.Sprintf("%s must be one of %s", name, strings.Join(allowed, ", ")))
	}
	return value
}
