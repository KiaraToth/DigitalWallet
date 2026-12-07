package fraud_test

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"time"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/money"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

var (
	eur = money.Currency{Code: "EUR", Decimals: 2, Rate: big.NewRat(1, 1)}
	huf = money.Currency{Code: "HUF", Decimals: 0, Rate: big.NewRat(395, 1)}
)

const anySender = "00000000-0000-0000-0000-000000000000"

func newAdmin(t *testing.T, service *users.Service) string {
	t.Helper()
	tag := testdb.Unique("a")
	admin, err := service.SignUp(context.Background(), users.SignUpForm{
		Email: tag + "@example.com", Tag: tag, Name: "Admin", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return admin.ID
}

func TestEveryChangeIsANewVersion(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := fraud.NewRules(app)
	ctx := context.Background()
	adminID := newAdmin(t, users.NewService(app))

	ruleID := testdb.Unique("r")
	rule := fraud.Rule{RuleID: ruleID, Priority: 50, Action: fraud.Hold, When: fraud.When{All: []fraud.Condition{
		{Metric: fraud.Amount, Op: "==", Value: json.Number("4321.09")},
	}}}
	saved, err := rules.Save(ctx, rule, adminID)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := rules.Disable(ctx, ruleID, adminID)
	if err != nil {
		t.Fatal(err)
	}
	if disabled <= saved {
		t.Fatalf("disabling gave version %d, not newer than %d", disabled, saved)
	}

	before, _ := rules.At(ctx, saved)
	if answer, by := before.Evaluate(fraud.Inputs{"amount": 432109}); answer != fraud.Hold || by != ruleID {
		t.Errorf("the rule set at version %d gave %s by %q, want hold by the saved rule", saved, answer, by)
	}
	now, _ := rules.Current(ctx)
	if _, by := now.Evaluate(fraud.Inputs{"amount": 432109}); by == ruleID {
		t.Error("a disabled rule still decides")
	}

	if _, err := rules.Disable(ctx, ruleID, adminID); !errors.Is(err, fraud.ErrRuleNotFound) {
		t.Errorf("disabling twice: error = %v, want %v", err, fraud.ErrRuleNotFound)
	}
	rule.When.All[0].Op = "!="
	if _, err := rules.Save(ctx, rule, adminID); !errors.Is(err, fraud.ErrInvalidRule) {
		t.Errorf("saving an invalid rule: error = %v, want %v", err, fraud.ErrInvalidRule)
	}
}

func TestCheckAppliesTheDefaultRules(t *testing.T) {
	app, _ := testdb.Open(t)
	checker := fraud.NewChecker(app, fraud.NewRules(app), time.Second, fraud.Hold)
	ctx := context.Background()

	tests := []struct {
		amount     int64
		currency   money.Currency
		wantAnswer string
		wantRule   string
	}{
		{2500, eur, fraud.Allow, ""},
		{1000001, eur, fraud.Decline, "amount-limit"},
		{3950000, huf, fraud.Allow, ""},
		{3950400, huf, fraud.Decline, "amount-limit"},
	}
	for _, test := range tests {
		decision, err := checker.Check(ctx, anySender, test.amount, test.currency)
		if err != nil {
			t.Fatal(err)
		}
		if decision.Answer != test.wantAnswer || decision.RuleID != test.wantRule || decision.Fallback {
			t.Errorf("%d %s: got %+v, want %s by %q", test.amount, test.currency.Code, decision, test.wantAnswer, test.wantRule)
		}
		if _, ok := decision.Inputs["transfer_count_60s"]; !ok || decision.RuleSetVersion == 0 {
			t.Errorf("%d %s: the decision doesn't record its inputs and version: %+v", test.amount, test.currency.Code, decision)
		}
	}
}

func TestCheckFallsBackWhenTooSlow(t *testing.T) {
	app, _ := testdb.Open(t)
	checker := fraud.NewChecker(app, fraud.NewRules(app), time.Nanosecond, fraud.Hold)

	decision, err := checker.Check(context.Background(), anySender, 2500, eur)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Fallback || decision.Answer != fraud.Hold || decision.RuleID != "" || decision.Inputs != nil {
		t.Errorf("got %+v, want a fallback hold with no rule and no inputs", decision)
	}
}
