package apikeys_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

func newUser(t *testing.T, people *users.Service) users.User {
	t.Helper()
	tag := testdb.Unique("u")
	user, err := people.SignUp(context.Background(), users.SignUpForm{Email: tag + "@example.com", Tag: tag, Name: "Test", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestKeyLifecycle(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	keys := apikeys.NewService(app)
	ana, bob := newUser(t, users.NewService(app)), newUser(t, users.NewService(app))

	key, secret, err := keys.Create(ctx, ana.ID, false, "  k6 load test  ", apikeys.Wallet)
	if err != nil || key.Name != "k6 load test" || key.Scope != apikeys.Wallet || key.LastUsedAt != nil {
		t.Fatalf("Create = %+v, %v", key, err)
	}
	if !strings.HasPrefix(secret, "dw_"+key.Prefix+"_") {
		t.Errorf("secret %q doesn't start with dw_%s_", secret, key.Prefix)
	}

	var stored int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM api_keys WHERE id = $1 AND position($2::bytea in key_hash) = 0`, key.ID, secret).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the secret must not be stored as it is: %d, %v", stored, err)
	}

	caller, err := keys.Authenticate(ctx, secret)
	if err != nil || caller.UserID != ana.ID || caller.KeyID != key.ID || caller.Scope != apikeys.Wallet {
		t.Fatalf("Authenticate = %+v, %v", caller, err)
	}
	listed, err := keys.List(ctx, ana.ID)
	if err != nil || len(listed) != 1 || listed[0].LastUsedAt == nil {
		t.Errorf("List = %+v, %v; want one key with a last-used time", listed, err)
	}

	for name, bad := range map[string]string{
		"empty":         "",
		"no prefix":     "abc",
		"wrong key":     "dw_" + key.Prefix + "_WRONGWRONGWRONGWRONGWRONG",
		"too long":      "dw_" + strings.Repeat("a", 200),
		"only a prefix": "dw_",
	} {
		if _, err := keys.Authenticate(ctx, bad); !errors.Is(err, apikeys.ErrInvalidKey) {
			t.Errorf("%s: error = %v, want %v", name, err, apikeys.ErrInvalidKey)
		}
	}

	if err := keys.Revoke(ctx, bob.ID, key.ID); !errors.Is(err, apikeys.ErrKeyNotFound) {
		t.Errorf("revoking someone else's key: error = %v, want %v", err, apikeys.ErrKeyNotFound)
	}
	if err := keys.Revoke(ctx, ana.ID, "not-an-id"); !errors.Is(err, apikeys.ErrKeyNotFound) {
		t.Errorf("revoking a bad ID: error = %v, want %v", err, apikeys.ErrKeyNotFound)
	}
	if _, err := keys.Authenticate(ctx, secret); err != nil {
		t.Errorf("the key stopped working after someone else tried to revoke it: %v", err)
	}
	if err := keys.Revoke(ctx, ana.ID, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Authenticate(ctx, secret); !errors.Is(err, apikeys.ErrInvalidKey) {
		t.Errorf("revoked key: error = %v, want %v", err, apikeys.ErrInvalidKey)
	}
	if err := keys.Revoke(ctx, ana.ID, key.ID); !errors.Is(err, apikeys.ErrKeyNotFound) {
		t.Errorf("revoking twice: error = %v, want %v", err, apikeys.ErrKeyNotFound)
	}
	if listed, _ := keys.List(ctx, ana.ID); len(listed) != 0 {
		t.Errorf("List after revoking = %+v, want none", listed)
	}
}

func TestCreateRules(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	keys := apikeys.NewService(app)
	ana := newUser(t, users.NewService(app))

	tests := []struct {
		name, keyName, scope string
		admin                bool
		want                 error
	}{
		{"empty name", "   ", apikeys.Wallet, false, apikeys.ErrInvalidName},
		{"name too long", strings.Repeat("x", 51), apikeys.Wallet, false, apikeys.ErrInvalidName},
		{"name of 50 characters", strings.Repeat("é", 50), apikeys.Wallet, false, nil},
		{"unknown scope", "k", "root", false, apikeys.ErrInvalidScope},
		{"admin scope for a normal user", "k", apikeys.Admin, false, apikeys.ErrScopeNotAllowed},
		{"admin scope for an admin", "k", apikeys.Admin, true, nil},
	}
	for _, test := range tests {
		if _, _, err := keys.Create(ctx, ana.ID, test.admin, test.keyName, test.scope); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", test.name, err, test.want)
		}
	}
}

func TestKeyLimitHoldsUnderParallelRequests(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	keys := apikeys.NewService(app)
	ana := newUser(t, users.NewService(app))

	var wg sync.WaitGroup
	var mu sync.Mutex
	made, refused := 0, 0
	for range apikeys.MaxActive + 10 {
		wg.Go(func() {
			_, _, err := keys.Create(ctx, ana.ID, false, "k", apikeys.Wallet)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, apikeys.ErrTooManyKeys):
				refused++
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if made != apikeys.MaxActive || refused != 10 {
		t.Errorf("made %d keys and refused %d, want %d and 10", made, refused, apikeys.MaxActive)
	}
}
