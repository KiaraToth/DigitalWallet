package fraud

import (
	"context"
	"errors"
	"math/big"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/money"
)

var ErrRuleNotFound = errors.New("no active rule has this rule_id")

type Rules struct {
	db *pgxpool.Pool
}

func NewRules(db *pgxpool.Pool) *Rules {
	return &Rules{db: db}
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
	var version int64
	err = r.db.QueryRow(ctx,
		`INSERT INTO rules (rule_id, enabled, definition, created_by) VALUES ($1, true, $2, $3) RETURNING id`,
		rule.RuleID, rule, adminID).Scan(&version)
	return version, err
}

func (r *Rules) Disable(ctx context.Context, ruleID, adminID string) (int64, error) {
	var version int64
	err := r.db.QueryRow(ctx,
		`INSERT INTO rules (rule_id, enabled, definition, created_by)
		SELECT rule_id, false, definition, $2 FROM (
			SELECT rule_id, enabled, definition FROM rules WHERE rule_id = $1 ORDER BY id DESC LIMIT 1
		) AS latest
		WHERE enabled
		RETURNING id`,
		ruleID, adminID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrRuleNotFound
	}
	return version, err
}

func (r *Rules) base(ctx context.Context) (money.Currency, error) {
	base := money.Currency{Rate: big.NewRat(1, 1)}
	err := r.db.QueryRow(ctx, `SELECT code, decimals FROM currencies WHERE is_base`).Scan(&base.Code, &base.Decimals)
	return base, err
}
