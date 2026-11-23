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

func (r *Rules) Active(ctx context.Context) (int64, []Rule, error) {
	var version int64
	if err := r.db.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM rules`).Scan(&version); err != nil {
		return 0, nil, err
	}
	rules, err := r.definitions(ctx, version)
	slices.SortFunc(rules, func(a, b Rule) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(a.RuleID, b.RuleID))
	})
	return version, rules, err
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
