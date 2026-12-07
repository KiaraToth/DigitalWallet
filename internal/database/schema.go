package database

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var tables = []string{
	`CREATE TABLE IF NOT EXISTS currencies (
		code       text PRIMARY KEY CHECK (char_length(code) = 3 AND translate(code, 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', '') = ''),
		decimals   smallint NOT NULL CHECK (decimals BETWEEN 0 AND 4),
		rate       numeric(20, 8) NOT NULL CHECK (rate > 0),
		is_base    boolean NOT NULL DEFAULT false,
		updated_at timestamptz NOT NULL DEFAULT now(),
		CONSTRAINT currencies_base_rate_is_one CHECK (NOT is_base OR rate = 1)
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS currencies_one_base ON currencies (is_base) WHERE is_base`,

	`CREATE TABLE IF NOT EXISTS users (
		id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		email               text NOT NULL UNIQUE CHECK (email = lower(email)),
		tag                 text NOT NULL UNIQUE CHECK (char_length(tag) BETWEEN 3 AND 20 AND translate(tag, 'abcdefghijklmnopqrstuvwxyz0123456789_', '') = ''),
		name                text NOT NULL,
		password_hash       text NOT NULL,
		time_zone           text NOT NULL DEFAULT 'UTC',
		is_admin            boolean NOT NULL DEFAULT false,
		password_changed_at timestamptz NOT NULL DEFAULT now(),
		created_at          timestamptz NOT NULL DEFAULT now()
	)`,

	`CREATE TABLE IF NOT EXISTS sessions (
		id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		token_hash   bytea NOT NULL UNIQUE,
		user_id      uuid NOT NULL REFERENCES users ON DELETE RESTRICT,
		user_agent   text NOT NULL DEFAULT '',
		remember     boolean NOT NULL,
		created_at   timestamptz NOT NULL DEFAULT now(),
		last_seen_at timestamptz NOT NULL DEFAULT now(),
		expires_at   timestamptz NOT NULL,
		revoked_at   timestamptz
	)`,
	`CREATE INDEX IF NOT EXISTS sessions_user_time ON sessions (user_id, created_at)`,

	`CREATE TABLE IF NOT EXISTS api_keys (
		id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		user_id      uuid NOT NULL REFERENCES users ON DELETE RESTRICT,
		name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 50),
		prefix       text NOT NULL,
		key_hash     bytea NOT NULL UNIQUE,
		scope        text NOT NULL CHECK (scope IN ('wallet', 'admin')),
		created_at   timestamptz NOT NULL DEFAULT now(),
		last_used_at timestamptz,
		revoked_at   timestamptz
	)`,
	`CREATE INDEX IF NOT EXISTS api_keys_user ON api_keys (user_id, created_at)`,

	`CREATE TABLE IF NOT EXISTS accounts (
		id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		kind       text NOT NULL CHECK (kind IN ('user', 'system', 'holds', 'fx')),
		user_id    uuid REFERENCES users ON DELETE RESTRICT,
		currency   text NOT NULL REFERENCES currencies ON DELETE RESTRICT,
		balance    bigint NOT NULL DEFAULT 0,
		created_at timestamptz NOT NULL DEFAULT now(),
		closed_at  timestamptz,
		CONSTRAINT accounts_id_currency UNIQUE (id, currency),
		CONSTRAINT accounts_only_wallets_have_owner CHECK ((kind = 'user') = (user_id IS NOT NULL)),
		CONSTRAINT accounts_balance_not_negative CHECK (kind IN ('system', 'fx') OR balance >= 0),
		CONSTRAINT accounts_closed_only_when_empty CHECK (closed_at IS NULL OR (kind = 'user' AND balance = 0))
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS accounts_one_holds_per_currency ON accounts (currency) WHERE kind = 'holds'`,
	`CREATE UNIQUE INDEX IF NOT EXISTS accounts_one_fx_per_currency ON accounts (currency) WHERE kind = 'fx'`,
	`CREATE INDEX IF NOT EXISTS accounts_user ON accounts (user_id) WHERE kind = 'user'`,

	`CREATE TABLE IF NOT EXISTS transfers (
		id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		kind         text NOT NULL CHECK (kind IN ('transfer', 'top_up', 'withdrawal')),
		from_account uuid NOT NULL,
		currency     text NOT NULL,
		amount       bigint NOT NULL CHECK (amount > 0),
		to_user      uuid REFERENCES users ON DELETE RESTRICT,
		to_account   uuid,
		to_currency  text NOT NULL,
		to_amount    bigint NOT NULL CHECK (to_amount > 0),
		rate         numeric(24, 12) NOT NULL CHECK (rate > 0),
		status       text NOT NULL CHECK (status IN ('posted', 'held', 'declined')),
		reason       text CHECK (reason IN ('rule', 'fallback', 'insufficient_funds', 'analyst_declined', 'hold_expired')),
		created_at   timestamptz NOT NULL DEFAULT now(),
		posted_at    timestamptz,
		resolved_by  uuid REFERENCES users ON DELETE RESTRICT,
		resolved_at  timestamptz,
		FOREIGN KEY (from_account, currency) REFERENCES accounts (id, currency) ON DELETE RESTRICT,
		FOREIGN KEY (to_account, to_currency) REFERENCES accounts (id, currency) ON DELETE RESTRICT,
		CONSTRAINT transfers_distinct_accounts CHECK (to_account IS NULL OR from_account <> to_account),
		CONSTRAINT transfers_to_user_iff_transfer CHECK ((kind = 'transfer') = (to_user IS NOT NULL)),
		CONSTRAINT transfers_receiver_when_posted CHECK (to_account IS NOT NULL OR status <> 'posted'),
		CONSTRAINT transfers_same_currency_one_to_one CHECK (currency <> to_currency OR (amount = to_amount AND rate = 1)),
		CONSTRAINT transfers_reason_iff_declined CHECK ((status = 'declined') = (reason IS NOT NULL)),
		CONSTRAINT transfers_posted_at_iff_posted CHECK ((status = 'posted') = (posted_at IS NOT NULL))
	)`,
	`CREATE INDEX IF NOT EXISTS transfers_sender_time ON transfers (from_account, created_at)`,
	`CREATE INDEX IF NOT EXISTS transfers_receiver_time ON transfers (to_account, created_at)`,
	`CREATE INDEX IF NOT EXISTS transfers_held_by_sender ON transfers (from_account) WHERE status = 'held'`,
	`CREATE INDEX IF NOT EXISTS transfers_held_by_time ON transfers (created_at) WHERE status = 'held'`,
	`CREATE INDEX IF NOT EXISTS transfers_posted_by_sender ON transfers (from_account, posted_at) WHERE kind = 'transfer' AND status = 'posted'`,

	`CREATE TABLE IF NOT EXISTS entries (
		id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		transfer_id uuid NOT NULL REFERENCES transfers ON DELETE RESTRICT,
		account_id  uuid NOT NULL,
		currency    text NOT NULL,
		amount      bigint NOT NULL CHECK (amount <> 0),
		created_at  timestamptz NOT NULL DEFAULT now(),
		FOREIGN KEY (account_id, currency) REFERENCES accounts (id, currency) ON DELETE RESTRICT
	)`,
	`CREATE INDEX IF NOT EXISTS entries_account_time ON entries (account_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS entries_transfer ON entries (transfer_id)`,
	`CREATE OR REPLACE FUNCTION entries_add_up_to_zero() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF EXISTS (
			SELECT 1 FROM entries
			WHERE transfer_id = NEW.transfer_id
			GROUP BY currency
			HAVING sum(amount) <> 0
		) THEN
			RAISE EXCEPTION 'the entries of transfer % do not add up to zero', NEW.transfer_id;
		END IF;
		RETURN NULL;
	END
	$$`,
	`DO $$
	BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'entries_add_up_to_zero') THEN
			CREATE CONSTRAINT TRIGGER entries_add_up_to_zero
				AFTER INSERT ON entries
				DEFERRABLE INITIALLY DEFERRED
				FOR EACH ROW EXECUTE FUNCTION entries_add_up_to_zero();
		END IF;
	END
	$$`,

	`CREATE TABLE IF NOT EXISTS idempotency_keys (
		id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		user_id         uuid NOT NULL REFERENCES users ON DELETE RESTRICT,
		key             text NOT NULL,
		request_hash    text NOT NULL,
		transfer_id     uuid REFERENCES transfers ON DELETE RESTRICT,
		response_body   text,
		created_at      timestamptz NOT NULL DEFAULT now(),
		CONSTRAINT idempotency_keys_key_unique UNIQUE (user_id, key)
	)`,

	`CREATE TABLE IF NOT EXISTS rules (
		id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		rule_id    text NOT NULL,
		enabled    boolean NOT NULL,
		definition jsonb NOT NULL,
		created_by uuid REFERENCES users ON DELETE RESTRICT,
		created_at timestamptz NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS rules_rule ON rules (rule_id, id)`,

	`CREATE TABLE IF NOT EXISTS decisions (
		id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		transfer_id      uuid NOT NULL REFERENCES transfers ON DELETE RESTRICT,
		account_id       uuid NOT NULL REFERENCES accounts ON DELETE RESTRICT,
		answer           text NOT NULL CHECK (answer IN ('allow', 'decline', 'hold')),
		rule_id          text,
		rule_set_version bigint NOT NULL,
		inputs           jsonb,
		fallback         boolean NOT NULL,
		duration_ms      double precision NOT NULL CHECK (duration_ms >= 0),
		created_at       timestamptz NOT NULL DEFAULT now(),
		CONSTRAINT decisions_one_per_transfer UNIQUE (transfer_id),
		CONSTRAINT decisions_inputs_or_fallback CHECK (inputs IS NOT NULL OR fallback),
		CONSTRAINT decisions_fallback_has_no_rule CHECK (NOT fallback OR rule_id IS NULL)
	)`,
	`CREATE INDEX IF NOT EXISTS decisions_sender_time ON decisions (account_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS decisions_rule_time ON decisions (rule_id, created_at)`,

	`CREATE TABLE IF NOT EXISTS outbox (
		id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		transfer_id  uuid NOT NULL REFERENCES transfers ON DELETE RESTRICT,
		message_key  text NOT NULL,
		payload      jsonb NOT NULL,
		created_at   timestamptz NOT NULL DEFAULT now(),
		published_at timestamptz,
		CONSTRAINT outbox_one_per_transfer UNIQUE (transfer_id)
	)`,
	`CREATE INDEX IF NOT EXISTS outbox_unpublished ON outbox (id) WHERE published_at IS NULL`,
}

func grantsTo(role string) []string {
	return []string{
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT, INSERT, UPDATE (rate, updated_at) ON currencies TO " + role,
		"GRANT SELECT, INSERT, UPDATE (email, name, time_zone, password_hash, password_changed_at) ON users TO " + role,
		"GRANT SELECT, INSERT, UPDATE (last_seen_at, expires_at, revoked_at) ON sessions TO " + role,
		"GRANT SELECT, INSERT, UPDATE (last_used_at, revoked_at) ON api_keys TO " + role,
		"GRANT SELECT, INSERT, UPDATE (balance, closed_at) ON accounts TO " + role,
		"GRANT SELECT, INSERT, UPDATE (to_account, status, reason, posted_at, resolved_by, resolved_at) ON transfers TO " + role,
		"GRANT SELECT, INSERT ON entries, rules, decisions TO " + role,
		"GRANT SELECT, INSERT, UPDATE (transfer_id, response_body) ON idempotency_keys TO " + role,
		"GRANT SELECT, INSERT, UPDATE (published_at) ON outbox TO " + role,
	}
}

const prepareLock = `SELECT pg_advisory_xact_lock(hashtext('digitalwallet.prepare'))`

func Prepare(ctx context.Context, owner *pgxpool.Pool, appRole string) error {
	statements := slices.Concat([]string{prepareLock}, tables, grantsTo(pgx.Identifier{appRole}.Sanitize()), referenceData)

	return pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		for _, statement := range statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return fmt.Errorf("preparing the database: %w\n%s", err, statement)
			}
		}
		return nil
	})
}

func Reset(ctx context.Context, owner *pgxpool.Pool, appRole string) error {
	if _, err := owner.Exec(ctx, "DROP SCHEMA public CASCADE"); err != nil {
		return fmt.Errorf("dropping the schema: %w", err)
	}
	if _, err := owner.Exec(ctx, "CREATE SCHEMA public"); err != nil {
		return fmt.Errorf("creating an empty schema: %w", err)
	}
	return Prepare(ctx, owner, appRole)
}
