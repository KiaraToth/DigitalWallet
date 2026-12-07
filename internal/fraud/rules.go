package fraud

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/metrics"
	"digitalwallet/internal/money"
)

var ErrRuleNotFound = errors.New("no active rule has this rule_id")

// Rules stores every version of every rule in PostgreSQL and keeps the active set in memory (see reload.go), so a fraud check needs no query for its rules.
type Rules struct {
	db *pgxpool.Pool

	reloading sync.Mutex
	loaded    atomic.Pointer[loadedSet]
	checkedAt atomic.Int64
	metrics   *metrics.Metrics

	// Set by tests only.
	retryDelay  time.Duration
	afterReload func(trigger string, version int64)
	onListening func(pid uint32)
}

// WithMetrics makes the rules report each reload and the version in memory.
func (r *Rules) WithMetrics(m *metrics.Metrics) *Rules {
	r.metrics = m
	return r
}

func NewRules(db *pgxpool.Pool) *Rules {
	return &Rules{db: db, retryDelay: time.Second}
}

func (r *Rules) Current(ctx context.Context) (RuleSet, error) {
	var version int64
	if err := r.db.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM rules`).Scan(&version); err != nil {
		return RuleSet{}, err
	}
	return r.At(ctx, version)
}

func (r *Rules) At(ctx context.Context, version int64) (RuleSet, error) {
	base, err := r.base(ctx)
	if err != nil {
		return RuleSet{}, err
	}
	rules, err := r.definitions(ctx, version)
	if err != nil {
		return RuleSet{}, err
	}
	return NewRuleSet(version, rules, base)
}

func (r *Rules) definitions(ctx context.Context, version int64) ([]Rule, error) {
	rows, _ := r.db.Query(ctx,
		`SELECT definition FROM (
			SELECT DISTINCT ON (rule_id) enabled, definition FROM rules
			WHERE id <= $1
			ORDER BY rule_id, id DESC
		) AS latest
		WHERE enabled`,
		version)
	return pgx.CollectRows(rows, pgx.RowTo[Rule])
}

func (r *Rules) Save(ctx context.Context, rule Rule, adminID string) (int64, error) {
	base, err := r.base(ctx)
	if err != nil {
		return 0, err
	}
	if err := Validate(rule, base); err != nil {
		return 0, err
	}
	return r.insert(ctx,
		`INSERT INTO rules (rule_id, enabled, definition, created_by) VALUES ($1, true, $2, $3) RETURNING id`,
		rule.RuleID, rule, adminID)
}

func (r *Rules) Disable(ctx context.Context, ruleID, adminID string) (int64, error) {
	version, err := r.insert(ctx,
		`INSERT INTO rules (rule_id, enabled, definition, created_by)
		SELECT rule_id, false, definition, $2 FROM (
			SELECT rule_id, enabled, definition FROM rules WHERE rule_id = $1 ORDER BY id DESC LIMIT 1
		) AS latest
		WHERE enabled
		RETURNING id`,
		ruleID, adminID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrRuleNotFound
	}
	return version, err
}

// insert adds one rule row (the query must return the new ID) and tells every listener.
func (r *Rules) insert(ctx context.Context, query string, args ...any) (int64, error) {
	var version int64
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('digitalwallet.rules'))`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, query, args...).Scan(&version); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, notifyChannel, strconv.FormatInt(version, 10))
		return err
	})
	if err != nil {
		return 0, err
	}
	_ = r.reload(ctx, "change")
	return version, nil
}

func (r *Rules) base(ctx context.Context) (money.Currency, error) {
	base := money.Currency{Rate: big.NewRat(1, 1)}
	err := r.db.QueryRow(ctx, `SELECT code, decimals FROM currencies WHERE is_base`).Scan(&base.Code, &base.Decimals)
	return base, err
}
