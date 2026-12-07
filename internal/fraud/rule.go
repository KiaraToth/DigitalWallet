package fraud

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"digitalwallet/internal/money"
)

const (
	Allow   = "allow"
	Decline = "decline"
	Hold    = "hold"
)

const (
	Amount        = "amount"
	TransferCount = "transfer_count"
	TransferSum   = "transfer_sum"
)

const maxWindowSeconds = 24 * 60 * 60

var operators = []string{">", ">=", "<", "<=", "=="}

var ErrInvalidRule = errors.New("invalid rule")

type Rule struct {
	RuleID   string `json:"rule_id"`
	Priority int    `json:"priority"`
	When     When   `json:"when"`
	Action   string `json:"action"`
}

type When struct {
	All []Condition `json:"all"`
}

type Condition struct {
	Metric        string      `json:"metric"`
	WindowSeconds int         `json:"window_seconds,omitempty"`
	Op            string      `json:"op"`
	Value         json.Number `json:"value"`
}

type Inputs map[string]int64

type RuleSet struct {
	Version int64
	Base    money.Currency
	rules   []compiledRule
}

type compiledRule struct {
	id         string
	action     string
	conditions []compiledCondition
}

type compiledCondition struct {
	metric    string
	window    int
	input     string
	op        string
	threshold int64
}

func NewRuleSet(version int64, rules []Rule, base money.Currency) (RuleSet, error) {
	sorted := slices.Clone(rules)
	slices.SortFunc(sorted, func(a, b Rule) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(a.RuleID, b.RuleID))
	})

	set := RuleSet{Version: version, Base: base}
	for _, rule := range sorted {
		compiled, err := compile(rule, base)
		if err != nil {
			return RuleSet{}, err
		}
		set.rules = append(set.rules, compiled)
	}
	return set, nil
}

func Validate(rule Rule, base money.Currency) error {
	_, err := compile(rule, base)
	return err
}

func (set RuleSet) Evaluate(inputs Inputs) (answer, ruleID string) {
	for _, rule := range set.rules {
		if rule.matches(inputs) {
			return rule.action, rule.id
		}
	}
	return Allow, ""
}

func (set RuleSet) needed() []compiledCondition {
	var needed []compiledCondition
	for _, rule := range set.rules {
		for _, condition := range rule.conditions {
			if !slices.ContainsFunc(needed, func(c compiledCondition) bool { return c.input == condition.input }) {
				needed = append(needed, condition)
			}
		}
	}
	return needed
}

func (rule compiledRule) matches(inputs Inputs) bool {
	for _, condition := range rule.conditions {
		if !condition.holds(inputs) {
			return false
		}
	}
	return true
}

func (c compiledCondition) holds(inputs Inputs) bool {
	value, ok := inputs[c.input]
	if !ok {
		return false
	}
	switch c.op {
	case ">":
		return value > c.threshold
	case ">=":
		return value >= c.threshold
	case "<":
		return value < c.threshold
	case "<=":
		return value <= c.threshold
	case "==":
		return value == c.threshold
	}
	return false
}

func compile(rule Rule, base money.Currency) (compiledRule, error) {
	if !validRuleID(rule.RuleID) {
		return compiledRule{}, invalid("the rule_id must be 1 to 50 lowercase letters, digits, - or _")
	}
	if !slices.Contains([]string{Allow, Decline, Hold}, rule.Action) {
		return compiledRule{}, invalid("the action must be allow, decline or hold")
	}
	if len(rule.When.All) == 0 {
		return compiledRule{}, invalid("a rule needs at least one condition")
	}

	compiled := compiledRule{id: rule.RuleID, action: rule.Action}
	for _, condition := range rule.When.All {
		c, err := condition.compile(base)
		if err != nil {
			return compiledRule{}, err
		}
		compiled.conditions = append(compiled.conditions, c)
	}
	return compiled, nil
}

func (c Condition) compile(base money.Currency) (compiledCondition, error) {
	if !slices.Contains(operators, c.Op) {
		return compiledCondition{}, invalid("the operator %q is not one of > >= < <= ==", c.Op)
	}
	compiled := compiledCondition{metric: c.Metric, window: c.WindowSeconds, op: c.Op}

	switch c.Metric {
	case Amount:
		if c.WindowSeconds != 0 {
			return compiledCondition{}, invalid("amount takes no window_seconds")
		}
		compiled.input = Amount
	case TransferCount, TransferSum:
		if c.WindowSeconds < 1 || c.WindowSeconds > maxWindowSeconds {
			return compiledCondition{}, invalid("window_seconds must be 1 to %d", maxWindowSeconds)
		}
		compiled.input = fmt.Sprintf("%s_%ds", c.Metric, c.WindowSeconds)
	default:
		return compiledCondition{}, invalid("the metric %q is not one of amount, transfer_count, transfer_sum", c.Metric)
	}

	if c.Metric == TransferCount {
		count, err := strconv.ParseInt(c.Value.String(), 10, 64)
		if err != nil || count < 0 {
			return compiledCondition{}, invalid("the value of transfer_count must be a whole number, 0 or more")
		}
		compiled.threshold = count
		return compiled, nil
	}
	units, err := money.Parse(c.Value.String(), base)
	if err != nil {
		return compiledCondition{}, invalid("the value of %s must be a positive amount in %s", c.Metric, base.Code)
	}
	compiled.threshold = units
	return compiled, nil
}

func validRuleID(id string) bool {
	if len(id) < 1 || len(id) > 50 {
		return false
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRule, fmt.Sprintf(format, args...))
}
