package fraud

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/money"
)

type Decision struct {
	Answer         string
	RuleID         string
	RuleSetVersion int64
	Inputs         Inputs
	Fallback       bool
	Duration       time.Duration
}

type Checker struct {
	db        *pgxpool.Pool
	rules     *Rules
	timeLimit time.Duration
	fallback  string
}

func NewChecker(db *pgxpool.Pool, timeLimit time.Duration, fallback string) *Checker {
	return &Checker{db: db, rules: NewRules(db), timeLimit: timeLimit, fallback: fallback}
}

func (c *Checker) Check(ctx context.Context, sender string, amount int64, currency money.Currency) (Decision, error) {
	started := time.Now()
	limited, cancel := context.WithTimeout(ctx, c.timeLimit)
	defer cancel()

	decision, err := c.decide(limited, sender, amount, currency)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		decision = Decision{Answer: c.fallback, RuleSetVersion: decision.RuleSetVersion, Fallback: true}
		err = nil
	}
	decision.Duration = time.Since(started)
	return decision, err
}

func (c *Checker) decide(ctx context.Context, sender string, amount int64, currency money.Currency) (Decision, error) {
	set, err := c.rules.Current(ctx)
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{RuleSetVersion: set.Version}

	inputs := Inputs{}
	for _, condition := range set.needed() {
		switch condition.metric {
		case Amount:
			inputs[condition.input] = toBase(amount, currency, set.Base)
		case TransferCount, TransferSum:
			count, sum, err := c.history(ctx, sender, condition.window)
			if err != nil {
				return decision, err
			}
			if condition.metric == TransferCount {
				inputs[condition.input] = count
			} else {
				inputs[condition.input] = toBase(sum, currency, set.Base)
			}
		}
	}

	decision.Inputs = inputs
	decision.Answer, decision.RuleID = set.Evaluate(inputs)
	return decision, nil
}

func (c *Checker) history(ctx context.Context, sender string, windowSeconds int) (count, sum int64, err error) {
	err = c.db.QueryRow(ctx,
		`SELECT count(*), coalesce(sum(amount), 0) FROM transfers
		WHERE from_account = $1 AND kind = 'transfer' AND status = 'posted'
			AND posted_at > now() - make_interval(secs => $2)`,
		sender, windowSeconds).Scan(&count, &sum)
	return count, sum, err
}

func toBase(units int64, currency, base money.Currency) int64 {
	if units == 0 {
		return 0
	}
	converted, err := money.Convert(units, currency, base)
	switch {
	case errors.Is(err, money.ErrTooSmall):
		return 0
	case err != nil:
		return money.MaxUnits
	}
	return converted
}
