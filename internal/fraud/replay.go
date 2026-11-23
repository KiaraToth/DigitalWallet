package fraud

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"digitalwallet/internal/money"
)

var (
	ErrDecisionNotFound = errors.New("the decision was not found")
	ErrNotReplayable    = errors.New("a fallback decision has no inputs to replay")
)

type Replay struct {
	DecisionID     int64
	RuleSetVersion int64
	SavedAnswer    string
	SavedRuleID    string
	ReplayedAnswer string
	ReplayedRuleID string
	Matches        bool
}

type DraftResult struct {
	Checked int
	Changed int
	Skipped int
}

func (r *Rules) Replay(ctx context.Context, decisionID int64) (Replay, error) {
	replay := Replay{DecisionID: decisionID}
	var savedRuleID *string
	var inputs Inputs
	var fallback bool
	err := r.db.QueryRow(ctx,
		`SELECT rule_set_version, answer, rule_id, inputs, fallback FROM decisions WHERE id = $1`,
		decisionID).Scan(&replay.RuleSetVersion, &replay.SavedAnswer, &savedRuleID, &inputs, &fallback)
	if errors.Is(err, pgx.ErrNoRows) {
		return Replay{}, ErrDecisionNotFound
	}
	if err != nil {
		return Replay{}, err
	}
	if fallback {
		return Replay{}, ErrNotReplayable
	}
	if savedRuleID != nil {
		replay.SavedRuleID = *savedRuleID
	}

	set, err := r.At(ctx, replay.RuleSetVersion)
	if err != nil {
		return Replay{}, err
	}
	replay.ReplayedAnswer, replay.ReplayedRuleID = set.Evaluate(inputs)
	replay.Matches = replay.ReplayedAnswer == replay.SavedAnswer && replay.ReplayedRuleID == replay.SavedRuleID
	return replay, nil
}

func (r *Rules) TestDraft(ctx context.Context, draft Rule, latest int) (DraftResult, error) {
	base, err := r.base(ctx)
	if err != nil {
		return DraftResult{}, err
	}
	compiledDraft, err := compile(draft, base)
	if err != nil {
		return DraftResult{}, err
	}

	type savedDecision struct {
		Version int64
		Answer  string
		Inputs  Inputs
	}
	rows, _ := r.db.Query(ctx,
		`SELECT rule_set_version, answer, inputs FROM decisions WHERE NOT fallback ORDER BY id DESC LIMIT $1`,
		latest)
	decisions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[savedDecision])
	if err != nil {
		return DraftResult{}, err
	}

	var result DraftResult
	setsByVersion := map[int64]RuleSet{}
	for _, decision := range decisions {
		if !compiledDraft.canEvaluate(decision.Inputs) {
			result.Skipped++
			continue
		}
		set, ok := setsByVersion[decision.Version]
		if !ok {
			if set, err = r.withDraft(ctx, decision.Version, draft, base); err != nil {
				return DraftResult{}, err
			}
			setsByVersion[decision.Version] = set
		}

		result.Checked++
		if answer, _ := set.Evaluate(decision.Inputs); answer != decision.Answer {
			result.Changed++
		}
	}
	return result, nil
}

func (r *Rules) withDraft(ctx context.Context, version int64, draft Rule, base money.Currency) (RuleSet, error) {
	rules, err := r.definitions(ctx, version)
	if err != nil {
		return RuleSet{}, err
	}
	rules = slices.DeleteFunc(rules, func(rule Rule) bool { return rule.RuleID == draft.RuleID })
	return NewRuleSet(version, append(rules, draft), base)
}

func (rule compiledRule) canEvaluate(inputs Inputs) bool {
	for _, condition := range rule.conditions {
		if _, ok := inputs[condition.input]; !ok {
			return false
		}
	}
	return true
}
