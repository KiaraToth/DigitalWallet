package fraud

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

// These tests are inside the package, to reach the hooks that say when a reload happened and why.

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type reloaded struct {
	trigger string
	version int64
}

func adminID(t *testing.T, app *pgxpool.Pool) string {
	t.Helper()
	tag := testdb.Unique("a")
	admin, err := users.NewService(app).SignUp(context.Background(), users.SignUpForm{
		Email: tag + "@example.com", Tag: tag, Name: "Admin", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return admin.ID
}

// holdAt is a rule that holds one exact amount in EUR and beats the defaults.
func holdAt(amount string) Rule {
	return Rule{RuleID: testdb.Unique("r"), Priority: 1, Action: Hold, When: When{All: []Condition{
		{Metric: Amount, Op: "==", Value: json.Number(amount)},
	}}}
}

// saveForTest saves a rule and disables it when the test ends.
func saveForTest(t *testing.T, rules *Rules, rule Rule, admin string) int64 {
	t.Helper()
	version, err := rules.Save(context.Background(), rule, admin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rules.Disable(context.Background(), rule.RuleID, admin) })
	return version
}

func watch(rules *Rules) chan reloaded {
	events := make(chan reloaded, 64)
	rules.afterReload = func(trigger string, version int64) {
		select {
		case events <- reloaded{trigger, version}:
		default:
		}
	}
	return events
}

func waitFor(t *testing.T, events chan reloaded, what string, match func(reloaded) bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-events:
			if match(event) {
				return
			}
		case <-deadline:
			t.Fatalf("no reload for %s within 5 s", what)
		}
	}
}

func (set RuleSet) has(ruleID string) bool {
	return slices.ContainsFunc(set.rules, func(rule compiledRule) bool { return rule.id == ruleID })
}

func TestSavedRuleTakesEffectAtOnce(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := NewRules(app)
	ctx := context.Background()
	admin := adminID(t, app)
	if err := rules.Load(ctx); err != nil {
		t.Fatal(err)
	}
	before := rules.Info()
	if before.Version == 0 || before.LoadedAt.IsZero() {
		t.Fatalf("Info after Load = %+v, want a loaded version", before)
	}

	rule := holdAt("55.55")
	version := saveForTest(t, rules, rule, admin)
	if got := rules.Info().Version; got < version {
		t.Errorf("version in memory after Save = %d, want %d or later", got, version)
	}
	set, err := rules.Active(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if answer, id := set.Evaluate(Inputs{"amount": 5555}); answer != Hold || id != rule.RuleID {
		t.Errorf("Evaluate(55.55) = %s by %q, want hold by %q", answer, id, rule.RuleID)
	}

	disabled, err := rules.Disable(ctx, rule.RuleID, admin)
	if err != nil {
		t.Fatal(err)
	}
	set, _ = rules.Active(ctx)
	if set.Version < disabled || set.has(rule.RuleID) {
		t.Errorf("after Disable the set is version %d with the rule present = %v, want version %d or later without it", set.Version, set.has(rule.RuleID), disabled)
	}

	bad := rule
	bad.Action = "block"
	if _, err := rules.Save(ctx, bad, admin); err == nil {
		t.Fatal("saving an invalid rule succeeded")
	}
	if got := rules.Info().Version; got < disabled {
		t.Errorf("an invalid Save changed the version in memory to %d, want %d or later", got, disabled)
	}
}

func TestActiveNeedsNoDatabaseOnceLoaded(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := NewRules(app)
	ctx := context.Background()
	if err := rules.Load(ctx); err != nil {
		t.Fatal(err)
	}

	app.Close()
	set, err := rules.Active(ctx)
	if err != nil || set.Version == 0 {
		t.Fatalf("Active with the database closed = version %d, %v; want the set in memory", set.Version, err)
	}
	if err := rules.Refresh(ctx); err == nil {
		t.Error("Refresh with the database closed succeeded")
	}
	if got, _ := rules.Active(ctx); got.Version != set.Version {
		t.Error("a failed reload replaced the set in memory")
	}
}

func TestActiveLoadsOnFirstUse(t *testing.T) {
	app, _ := testdb.Open(t)
	rules := NewRules(app)
	if rules.Info().Version != 0 {
		t.Fatal("a new Rules already has a version")
	}
	set, err := rules.Active(context.Background())
	if err != nil || set.Version == 0 || rules.Info().Version != set.Version {
		t.Errorf("Active on a new Rules = version %d, %v; want it loaded", set.Version, err)
	}
}

func TestOtherConnectionsChangesArriveByNotification(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	admin := adminID(t, app)

	server, editor := NewRules(app), NewRules(app)
	events := watch(server)
	if err := server.Load(ctx); err != nil {
		t.Fatal(err)
	}
	go server.Listen(ctx, quiet)
	waitFor(t, events, "the listener to start", func(e reloaded) bool { return e.trigger == "listen_start" })

	rule := holdAt("66.66")
	version := saveForTest(t, editor, rule, admin)
	waitFor(t, events, "the notification", func(e reloaded) bool { return e.trigger == "notify" && e.version >= version })

	set, _ := server.Active(ctx)
	if set.Version < version || !set.has(rule.RuleID) {
		t.Errorf("server's set = version %d, has rule = %v; want version %d or later with the rule", set.Version, set.has(rule.RuleID), version)
	}
}

func TestTimerCatchesAMissedNotification(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	admin := adminID(t, app)

	server, editor := NewRules(app), NewRules(app)
	events := watch(server)
	if err := server.Load(ctx); err != nil {
		t.Fatal(err)
	}
	checked := server.Info().CheckedAt

	rule := holdAt("77.77")
	version := saveForTest(t, editor, rule, admin)
	if got := server.Info().Version; got >= version {
		t.Fatal("the server saw the change without a listener or a reload")
	}
	if err := server.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, events, "the timer reload", func(e reloaded) bool { return e.trigger == "timer" && e.version >= version })
	if info := server.Info(); info.Version < version || !info.CheckedAt.After(checked) {
		t.Errorf("Info after Refresh = %+v, want version %d or later, checked after %v", info, version, checked)
	}
}

func TestListenerReconnectsAndCatchesUp(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	admin := adminID(t, app)

	server, editor := NewRules(app), NewRules(app)
	server.retryDelay = 50 * time.Millisecond
	events := watch(server)
	pids := make(chan uint32, 8)
	server.onListening = func(pid uint32) { pids <- pid }
	if err := server.Load(ctx); err != nil {
		t.Fatal(err)
	}
	go server.Listen(ctx, quiet)
	first := <-pids

	if _, err := app.Exec(ctx, `SELECT pg_terminate_backend($1)`, int32(first)); err != nil {
		t.Fatal(err)
	}
	rule := holdAt("88.88")
	version := saveForTest(t, editor, rule, admin)

	select {
	case second := <-pids:
		if second == first {
			t.Errorf("the listener reconnected on the same backend %d", second)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listener did not reconnect within 5 s")
	}
	waitFor(t, events, "the set to catch up", func(e reloaded) bool { return e.version >= version })
	if set, _ := server.Active(ctx); !set.has(rule.RuleID) {
		t.Error("the rule saved while the listener was down is missing")
	}
}

func TestParallelSavesAreAllLoaded(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	admin := adminID(t, app)

	server := NewRules(app)
	events := watch(server)
	if err := server.Load(ctx); err != nil {
		t.Fatal(err)
	}
	go server.Listen(ctx, quiet)
	waitFor(t, events, "the listener to start", func(e reloaded) bool { return e.trigger == "listen_start" })

	const editors = 8
	var wg sync.WaitGroup
	saved := make([]Rule, editors)
	versions := make([]int64, editors)
	for i := range editors {
		saved[i] = holdAt("99.99")
		wg.Go(func() { versions[i] = saveForTest(t, NewRules(app), saved[i], admin) })
	}
	wg.Wait()

	latest := slices.Max(versions)
	waitFor(t, events, "the last change", func(e reloaded) bool { return e.version >= latest })
	set, _ := server.Active(ctx)
	for _, rule := range saved {
		if !set.has(rule.RuleID) {
			t.Errorf("rule %s was saved but is missing from the set in memory (version %d, latest %d)", rule.RuleID, set.Version, latest)
		}
	}
}
