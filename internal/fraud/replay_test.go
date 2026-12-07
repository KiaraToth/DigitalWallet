package fraud_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

func sendAndDecide(t *testing.T, app *pgxpool.Pool, timeLimit time.Duration, amount string) int64 {
	t.Helper()
	ctx := context.Background()
	people := users.NewService(app)
	money := ledger.NewService(app, fraud.NewChecker(app, fraud.NewRules(app), timeLimit, fraud.Hold))

	sender, receiver := newUser(t, people), newUser(t, people)
	wallet, err := money.OpenWallet(ctx, sender.ID, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := money.TopUp(ctx, sender.ID, testdb.Unique("k"), wallet.ID, "100"); err != nil {
		t.Fatal(err)
	}
	sent, err := money.Send(ctx, sender.ID, testdb.Unique("k"), ledger.SendRequest{FromWallet: wallet.ID, ToUser: receiver.Tag, Amount: amount})
	if err != nil {
		t.Fatal(err)
	}

	var decisionID int64
	if err := app.QueryRow(ctx, `SELECT id FROM decisions WHERE transfer_id = $1`, sent.ID).Scan(&decisionID); err != nil {
		t.Fatal(err)
	}
	return decisionID
}

func newUser(t *testing.T, service *users.Service) users.User {
	t.Helper()
	tag := testdb.Unique("u")
	user, err := service.SignUp(context.Background(), users.SignUpForm{
		Email: tag + "@example.com", Tag: tag, Name: "Test", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestReplayUsesTheRulesOfItsVersion(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := fraud.NewRules(app)
	ctx := context.Background()
	decisionID := sendAndDecide(t, app, time.Second, "12.34")

	replay, err := rules.Replay(ctx, decisionID)
	if err != nil || !replay.Matches || replay.ReplayedAnswer != fraud.Allow {
		t.Fatalf("Replay = %+v, %v; want the same allow", replay, err)
	}

	adminID := newAdmin(t, users.NewService(app))
	ruleID := testdb.Unique("r")
	if _, err := rules.Save(ctx, fraud.Rule{RuleID: ruleID, Priority: 1, Action: fraud.Decline, When: fraud.When{All: []fraud.Condition{
		{Metric: fraud.Amount, Op: "==", Value: json.Number("12.34")},
	}}}, adminID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rules.Disable(context.Background(), ruleID, adminID) })

	later, err := rules.Replay(ctx, decisionID)
	if err != nil || !later.Matches {
		t.Errorf("after a new rule, Replay = %+v, %v; want the decision's own version to still give allow", later, err)
	}
}

func TestFallbackDecisionsAreNotReplayed(t *testing.T) {
	app, _ := testdb.Open(t)
	decisionID := sendAndDecide(t, app, time.Nanosecond, "3")

	if _, err := fraud.NewRules(app).Replay(context.Background(), decisionID); !errors.Is(err, fraud.ErrNotReplayable) {
		t.Errorf("replaying a fallback decision: error = %v, want %v", err, fraud.ErrNotReplayable)
	}
	if _, err := fraud.NewRules(app).Replay(context.Background(), -1); !errors.Is(err, fraud.ErrDecisionNotFound) {
		t.Errorf("replaying a missing decision: error = %v, want %v", err, fraud.ErrDecisionNotFound)
	}
}

func TestDraftRule(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := fraud.NewRules(app)
	ctx := context.Background()
	sendAndDecide(t, app, time.Second, "5")

	declineEverything := fraud.Rule{RuleID: testdb.Unique("d"), Priority: 1, Action: fraud.Decline, When: fraud.When{All: []fraud.Condition{
		{Metric: fraud.Amount, Op: ">", Value: json.Number("0.01")},
	}}}
	result, err := rules.TestDraft(ctx, declineEverything, 50)
	if err != nil || result.Checked == 0 || result.Changed == 0 {
		t.Errorf("TestDraft(decline everything) = %+v, %v; want some decisions checked and changed", result, err)
	}

	unknownWindow := fraud.Rule{RuleID: testdb.Unique("d"), Priority: 1, Action: fraud.Decline, When: fraud.When{All: []fraud.Condition{
		{Metric: fraud.TransferSum, WindowSeconds: 12345, Op: ">", Value: json.Number("1")},
	}}}
	result, err = rules.TestDraft(ctx, unknownWindow, 50)
	if err != nil || result.Checked != 0 || result.Skipped == 0 {
		t.Errorf("TestDraft(a metric no decision has) = %+v, %v; want every decision skipped", result, err)
	}

	invalid := declineEverything
	invalid.Action = "block"
	if _, err := rules.TestDraft(ctx, invalid, 50); !errors.Is(err, fraud.ErrInvalidRule) {
		t.Errorf("an invalid draft: error = %v, want %v", err, fraud.ErrInvalidRule)
	}
}
