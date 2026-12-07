package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"digitalwallet/internal/testdb"
)

// The program connects as wallet_app, which can add history but not change or remove it: a bug or an attacker with the program's credentials still cannot rewrite what was recorded.
func TestAppRoleCannotChangeHistory(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()

	const insufficientPrivilege = "42501"
	for _, statement := range []string{
		`UPDATE entries SET amount = 0`,
		`DELETE FROM entries`,
		`TRUNCATE entries`,
		`UPDATE decisions SET answer = 'allow'`,
		`DELETE FROM decisions`,
		`TRUNCATE decisions`,
		`UPDATE rules SET enabled = false`,
		`UPDATE rules SET definition = '{}'`,
		`DELETE FROM rules`,
		`DELETE FROM transfers`,
		`UPDATE transfers SET amount = 1`,
		`UPDATE transfers SET from_account = to_account`,
		`DELETE FROM accounts`,
		`UPDATE accounts SET currency = 'XXX'`,
		`DELETE FROM outbox`,
		`UPDATE outbox SET payload = '{}'`,
		`UPDATE api_keys SET key_hash = ''`,
		`UPDATE api_keys SET scope = 'admin'`,
		`DELETE FROM api_keys`,
		`UPDATE users SET is_admin = true`,
		`DELETE FROM users`,
		`DROP TABLE entries`,
	} {
		_, err := app.Exec(ctx, statement)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != insufficientPrivilege {
			t.Errorf("as wallet_app, %q gave %v, want permission denied", statement, err)
		}
	}
}

// What the program does need must still work, so the test above cannot pass merely because the role can do nothing.
func TestAppRoleCanDoItsWork(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	for _, query := range []string{
		`SELECT count(*) FROM entries`,
		`SELECT count(*) FROM decisions`,
		`SELECT count(*) FROM rules`,
		`UPDATE accounts SET balance = balance WHERE false`,
		`UPDATE transfers SET status = status WHERE false`,
		`UPDATE outbox SET published_at = published_at WHERE false`,
	} {
		if _, err := app.Exec(ctx, query); err != nil {
			t.Errorf("as wallet_app, %q failed: %v", query, err)
		}
	}
}
