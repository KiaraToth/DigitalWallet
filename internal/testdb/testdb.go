package testdb

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"digitalwallet/internal/config"
	"digitalwallet/internal/database"
)

func Open(t *testing.T) (app, owner *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()

	_, thisFile, _, _ := runtime.Caller(0)
	projectRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	if err := godotenv.Load(filepath.Join(projectRoot, ".env")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reading .env: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}

	owner = connect(t, cfg.OwnerDatabaseURL)
	app = connect(t, cfg.DatabaseURL)
	if err := database.Prepare(ctx, owner, app.Config().ConnConfig.User); err != nil {
		t.Fatal(err)
	}
	return app, owner
}

func connect(t *testing.T, mainURL string) *pgxpool.Pool {
	t.Helper()
	testURL, err := url.Parse(mainURL)
	if err != nil {
		t.Fatal(err)
	}
	testURL.Path += "_test"

	pool, err := database.Connect(context.Background(), testURL.String())
	if err != nil {
		t.Fatalf("%v\nCreate the test database once, in psql as postgres:\n  CREATE DATABASE %s OWNER <the owner role>;",
			err, strings.TrimPrefix(testURL.Path, "/"))
	}
	t.Cleanup(pool.Close)
	return pool
}

func Unique(prefix string) string {
	return prefix + strings.ToLower(rand.Text()[:10])
}
