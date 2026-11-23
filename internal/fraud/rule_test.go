package fraud

import (
	"encoding/json"
	"errors"
	"math/big"
	"testing"

	"digitalwallet/internal/money"
)

var eur = money.Currency{Code: "EUR", Decimals: 2, Rate: big.NewRat(1, 1)}

func condition(metric string, window int, op, value string) Condition {
	return Condition{Metric: metric, WindowSeconds: window, Op: op, Value: json.Number(value)}
}

func rule(id string, priority int, action string, conditions ...Condition) Rule {
	return Rule{RuleID: id, Priority: priority, Action: action, When: When{All: conditions}}
}

func mustRuleSet(t *testing.T, rules ...Rule) RuleSet {
	t.Helper()
	set, err := NewRuleSet(1, rules, eur)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestFirstMatchByPriorityWins(t *testing.T) {
	set := mustRuleSet(t,
		rule("review-large", 20, Hold, condition(Amount, 0, ">", "100")),
		rule("block-huge", 10, Decline, condition(Amount, 0, ">", "1000")),
	)
	tests := []struct {
		amount     int64
		wantAnswer string
		wantRule   string
	}{
		{500000, Decline, "block-huge"},
		{50000, Hold, "review-large"},
		{5000, Allow, ""},
	}
	for _, test := range tests {
		answer, ruleID := set.Evaluate(Inputs{"amount": test.amount})
		if answer != test.wantAnswer || ruleID != test.wantRule {
			t.Errorf("amount %d: got %s by %q, want %s by %q", test.amount, answer, ruleID, test.wantAnswer, test.wantRule)
		}
	}
}

func TestAllConditionsMustHold(t *testing.T) {
	set := mustRuleSet(t, rule("busy-and-big", 10, Hold,
		condition(TransferCount, 60, ">=", "3"),
		condition(TransferSum, 3600, ">", "100"),
	))
	tests := []struct {
		inputs Inputs
		want   string
	}{
		{Inputs{"transfer_count_60s": 3, "transfer_sum_3600s": 10001}, Hold},
		{Inputs{"transfer_count_60s": 2, "transfer_sum_3600s": 10001}, Allow},
		{Inputs{"transfer_count_60s": 3, "transfer_sum_3600s": 10000}, Allow},
		{Inputs{"transfer_count_60s": 3}, Allow},
	}
	for _, test := range tests {
		if answer, _ := set.Evaluate(test.inputs); answer != test.want {
			t.Errorf("Evaluate(%v) = %s, want %s", test.inputs, answer, test.want)
		}
	}
}

func TestOperators(t *testing.T) {
	tests := []struct {
		op    string
		count int64
		want  bool
	}{
		{">", 6, true}, {">", 5, false},
		{">=", 5, true}, {">=", 4, false},
		{"<", 4, true}, {"<", 5, false},
		{"<=", 5, true}, {"<=", 6, false},
		{"==", 5, true}, {"==", 6, false},
	}
	for _, test := range tests {
		set := mustRuleSet(t, rule("r", 1, Decline, condition(TransferCount, 60, test.op, "5")))
		answer, _ := set.Evaluate(Inputs{"transfer_count_60s": test.count})
		if (answer == Decline) != test.want {
			t.Errorf("%d %s 5 gave %s", test.count, test.op, answer)
		}
	}
}

func TestEqualPrioritiesAreOrderedByRuleID(t *testing.T) {
	set := mustRuleSet(t,
		rule("b-rule", 5, Hold, condition(Amount, 0, ">", "1")),
		rule("a-rule", 5, Decline, condition(Amount, 0, ">", "1")),
	)
	if answer, ruleID := set.Evaluate(Inputs{"amount": 500}); ruleID != "a-rule" || answer != Decline {
		t.Errorf("got %s by %q, want decline by a-rule", answer, ruleID)
	}
}

func TestValidateRefusesBadRules(t *testing.T) {
	good := condition(Amount, 0, ">", "100")
	tests := []struct {
		name string
		rule Rule
	}{
		{"empty rule_id", rule("", 1, Decline, good)},
		{"uppercase rule_id", rule("Big", 1, Decline, good)},
		{"unknown action", rule("r", 1, "block", good)},
		{"no conditions", rule("r", 1, Decline)},
		{"unknown metric", rule("r", 1, Decline, condition("balance", 0, ">", "1"))},
		{"unknown operator", rule("r", 1, Decline, condition(Amount, 0, "!=", "1"))},
		{"amount with a window", rule("r", 1, Decline, condition(Amount, 60, ">", "1"))},
		{"missing window", rule("r", 1, Decline, condition(TransferCount, 0, ">", "1"))},
		{"window too long", rule("r", 1, Decline, condition(TransferSum, maxWindowSeconds+1, ">", "1"))},
		{"negative count", rule("r", 1, Decline, condition(TransferCount, 60, ">", "-1"))},
		{"fractional count", rule("r", 1, Decline, condition(TransferCount, 60, ">", "1.5"))},
		{"negative amount", rule("r", 1, Decline, condition(Amount, 0, ">", "-5"))},
		{"too many decimals", rule("r", 1, Decline, condition(Amount, 0, ">", "1.001"))},
	}
	for _, test := range tests {
		if err := Validate(test.rule, eur); !errors.Is(err, ErrInvalidRule) {
			t.Errorf("%s: error = %v, want %v", test.name, err, ErrInvalidRule)
		}
	}
	if err := Validate(rule("velocity-1m", 20, Decline, condition(TransferCount, 60, ">=", "5")), eur); err != nil {
		t.Errorf("a good rule was refused: %v", err)
	}
}
