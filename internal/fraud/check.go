package fraud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/metrics"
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
	rules     *Rules
	behaviour Behaviour
	timeLimit time.Duration
	fallback  string
	onError   func(op string, err error)
	metrics   *metrics.Metrics
}

// NewChecker checks transfers against the rules in memory.
func NewChecker(db *pgxpool.Pool, rules *Rules, timeLimit time.Duration, fallback string) *Checker {
	return &Checker{rules: rules, behaviour: NewPostgresBehaviour(db), timeLimit: timeLimit, fallback: fallback}
}

// WithBehaviour makes the checker read recent behaviour from b (Redis). onError hears about every failure to read or record behaviour, with "read" or "write"; it may be nil.
func (c *Checker) WithBehaviour(b Behaviour, onError func(op string, err error)) *Checker {
	c.behaviour, c.onError = b, onError
	return c
}

// WithMetrics makes the checker report its checks and behaviour failures.
func (c *Checker) WithMetrics(m *metrics.Metrics) *Checker {
	c.metrics = m
	m.SetFraudTimeLimit(c.timeLimit)
	return c
}

// behaviourFailed reports a failure to read or record recent behaviour.
func (c *Checker) behaviourFailed(op string, err error) {
	c.metrics.BehaviourError(op)
	if c.onError != nil {
		c.onError(op, err)
	}
}

// Check answers allow, decline or hold within the time limit.
func (c *Checker) Check(ctx context.Context, sender string, amount int64, currency money.Currency) (Decision, error) {
	started := time.Now()
	limited, cancel := context.WithTimeout(ctx, c.timeLimit)
	defer cancel()

	decision, err := c.decide(limited, sender, amount, currency)
	if err != nil && ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errBehaviour)) {
		decision = Decision{Answer: c.fallback, RuleSetVersion: decision.RuleSetVersion, Fallback: true}
		err = nil
	}
	decision.Duration = time.Since(started)
	if err == nil {
		c.metrics.FraudChecked(decision.Answer, decision.RuleID, decision.Fallback, decision.Duration)
	}
	return decision, err
}

// Posted records a send that was posted, after its transaction committed, so the next check sees it.
func (c *Checker) Posted(ctx context.Context, account, transferID string, amount int64, postedAt time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), redisAddLimit)
	defer cancel()
	if err := c.behaviour.Add(ctx, account, transferID, amount, postedAt); err != nil {
		c.behaviourFailed("write", err)
	}
}

func (c *Checker) decide(ctx context.Context, sender string, amount int64, currency money.Currency) (Decision, error) {
	set, err := c.rules.Active(ctx)
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{RuleSetVersion: set.Version}

	needed := set.needed()
	var windows []int
	for _, condition := range needed {
		if condition.metric != Amount && !slices.Contains(windows, condition.window) {
			windows = append(windows, condition.window)
		}
	}
	var recent map[int]Recent
	if len(windows) > 0 {
		if recent, err = c.behaviour.Recent(ctx, sender, windows); err != nil {
			c.behaviourFailed("read", err)
			return decision, fmt.Errorf("%w: %w", errBehaviour, err)
		}
	}

	inputs := Inputs{}
	for _, condition := range needed {
		switch condition.metric {
		case Amount:
			inputs[condition.input] = toBase(amount, currency, set.Base)
		case TransferCount:
			inputs[condition.input] = recent[condition.window].Count
		case TransferSum:
			inputs[condition.input] = toBase(recent[condition.window].Sum, currency, set.Base)
		}
	}

	decision.Inputs = inputs
	decision.Answer, decision.RuleID = set.Evaluate(inputs)
	return decision, nil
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
