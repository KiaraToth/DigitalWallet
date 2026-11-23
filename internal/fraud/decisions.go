package fraud

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type SavedDecision struct {
	ID             int64
	TransferID     string
	AccountID      string
	Answer         string
	RuleID         *string
	RuleSetVersion int64
	Inputs         Inputs
	Fallback       bool
	DurationMS     float64
	CreatedAt      time.Time
}

type DecisionFilter struct {
	AccountID  string
	TransferID string
	RuleID     string
}

type RuleVersion struct {
	Version   int64
	Enabled   bool
	Rule      Rule
	ChangedBy *string
	ChangedAt time.Time
}

type SenderStats struct {
	Checked   int64
	Declined  int64
	Held      int64
	AverageMS float64
}

const ruleVersionSelect = `SELECT rules.id, rules.enabled, rules.definition, users.tag, rules.created_at
	FROM rules LEFT JOIN users ON users.id = rules.created_by`

func (r *Rules) Latest(ctx context.Context) ([]RuleVersion, error) {
	rows, _ := r.db.Query(ctx, ruleVersionSelect+` ORDER BY rules.rule_id, rules.id DESC`)
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RuleVersion])
	if err != nil {
		return nil, err
	}

	latest := slices.CompactFunc(all, func(a, b RuleVersion) bool { return a.Rule.RuleID == b.Rule.RuleID })
	slices.SortFunc(latest, func(a, b RuleVersion) int {
		return cmp.Or(cmp.Compare(a.Rule.Priority, b.Rule.Priority), cmp.Compare(a.Rule.RuleID, b.Rule.RuleID))
	})
	return latest, nil
}

func (r *Rules) History(ctx context.Context, ruleID string) ([]RuleVersion, error) {
	rows, _ := r.db.Query(ctx, ruleVersionSelect+` WHERE rules.rule_id = $1 ORDER BY rules.id DESC`, ruleID)
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RuleVersion])
	if err == nil && len(versions) == 0 {
		return nil, ErrRuleNotFound
	}
	return versions, err
}

func (r *Rules) Decisions(ctx context.Context, filter DecisionFilter, limit int) ([]SavedDecision, error) {
	rows, _ := r.db.Query(ctx,
		`SELECT id, transfer_id, account_id, answer, rule_id, rule_set_version, inputs, fallback, duration_ms, created_at
		FROM decisions
		WHERE ($1 = '' OR account_id::text = $1)
			AND ($2 = '' OR transfer_id::text = $2)
			AND ($3 = '' OR rule_id = $3)
		ORDER BY id DESC
		LIMIT $4`,
		filter.AccountID, filter.TransferID, filter.RuleID, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SavedDecision])
}

func (r *Rules) Stats(ctx context.Context, userID string) (SenderStats, error) {
	var stats SenderStats
	err := r.db.QueryRow(ctx,
		`SELECT count(*),
			count(*) FILTER (WHERE decisions.answer = 'decline'),
			count(*) FILTER (WHERE decisions.answer = 'hold'),
			coalesce(avg(decisions.duration_ms), 0)
		FROM decisions JOIN accounts ON accounts.id = decisions.account_id
		WHERE accounts.user_id = $1`,
		userID).Scan(&stats.Checked, &stats.Declined, &stats.Held, &stats.AverageMS)
	return stats, err
}
