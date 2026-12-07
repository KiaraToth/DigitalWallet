package ledger

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Problem struct {
	Check   string
	Subject string
}

var driftChecks = []struct {
	name  string
	query string
}{
	{"balance_matches_entries", `
		SELECT accounts.id::text FROM accounts
		LEFT JOIN (SELECT account_id, sum(amount) AS total FROM entries GROUP BY account_id) AS sums
			ON sums.account_id = accounts.id
		WHERE accounts.balance <> coalesce(sums.total, 0)`},
	{"transfer_entries_add_up", `
		SELECT transfer_id::text FROM entries
		GROUP BY transfer_id, currency
		HAVING sum(amount) <> 0`},
	{"currency_balances_add_up", `
		SELECT currency FROM accounts
		GROUP BY currency
		HAVING sum(balance) <> 0`},
	{"no_negative_wallet", `
		SELECT id::text FROM accounts
		WHERE kind = 'user' AND balance < 0`},
	{"holds_match_held_transfers", `
		SELECT holds.id::text FROM accounts AS holds
		WHERE holds.kind = 'holds' AND holds.balance <> (
			SELECT coalesce(sum(amount), 0) FROM transfers
			WHERE status = 'held' AND currency = holds.currency)`},
}

// DriftStatus is the result of the last ledger check since the program started.
type DriftStatus struct {
	FinishedAt time.Time
	Duration   time.Duration
	Problems   []Problem
	Err        error // set if the check could not run to the end
}

// LastDrift returns the result of the last ledger check, or nil if none ran yet.
func (s *Service) LastDrift() *DriftStatus {
	return s.drift.Load()
}

func (s *Service) CheckDrift(ctx context.Context) (problems []Problem, err error) {
	started := time.Now()
	defer func() {
		finished := time.Now()
		s.drift.Store(&DriftStatus{FinishedAt: finished, Duration: finished.Sub(started), Problems: problems, Err: err})
		if err == nil {
			counts := make(map[string]int, len(driftChecks))
			for _, check := range driftChecks {
				counts[check.name] = 0
			}
			for _, problem := range problems {
				counts[problem.Check]++
			}
			s.metrics.DriftRun(counts, finished)
		}
	}()

	for _, check := range driftChecks {
		rows, _ := s.db.Query(ctx, check.query)
		subjects, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, subject := range subjects {
			problems = append(problems, Problem{Check: check.name, Subject: subject})
		}
	}
	return problems, nil
}
