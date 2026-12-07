package fraud_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// redisServers lists the Redis servers a test runs against: an in-memory one always, and a real one when REDIS_TEST_URL is set (CI sets it).
func redisServers(t *testing.T) map[string]*redis.Client {
	t.Helper()
	mini := miniredis.RunT(t)
	servers := map[string]*redis.Client{"miniredis": redis.NewClient(&redis.Options{Addr: mini.Addr()})}
	if url := os.Getenv("REDIS_TEST_URL"); url != "" {
		options, err := redis.ParseURL(url)
		if err != nil {
			t.Fatalf("REDIS_TEST_URL: %v", err)
		}
		servers["real redis"] = redis.NewClient(options)
	}
	for _, client := range servers {
		t.Cleanup(func() { client.Close() })
	}
	return servers
}

func eachRedis(t *testing.T, test func(t *testing.T, client *redis.Client)) {
	t.Helper()
	for name, client := range redisServers(t) {
		t.Run(name, func(t *testing.T) { test(t, client) })
	}
}

// readyRedis is behaviour on top of an empty Redis that is marked ready.
func readyRedis(t *testing.T, app *pgxpool.Pool, client *redis.Client) *fraud.RedisBehaviour {
	t.Helper()
	behaviour := fraud.NewRedisBehaviour(client, app, quiet)
	if err := behaviour.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return behaviour
}

func TestRedisRecentWindows(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		behaviour := readyRedis(t, app, client)
		account := testdb.Unique("acct")
		now := time.Now()

		for i, send := range []struct {
			ago    time.Duration
			amount int64
		}{{30 * time.Second, 100}, {90 * time.Second, 250}, {50 * time.Minute, 1000}} {
			if err := behaviour.Add(ctx, account, fmt.Sprintf("t%d", i), send.amount, now.Add(-send.ago)); err != nil {
				t.Fatal(err)
			}
		}

		got, err := behaviour.Recent(ctx, account, []int{60, 120, 3600})
		want := map[int]fraud.Recent{60: {Count: 1, Sum: 100}, 120: {Count: 2, Sum: 350}, 3600: {Count: 3, Sum: 1350}}
		if err != nil || !equalRecent(got, want) {
			t.Errorf("Recent = %v, %v; want %v", got, err, want)
		}

		if err := behaviour.Add(ctx, account, "t0", 100, now.Add(-30*time.Second)); err != nil {
			t.Fatal(err)
		}
		if again, _ := behaviour.Recent(ctx, account, []int{60}); again[60].Count != 1 {
			t.Errorf("adding the same send twice made the count %d, want 1", again[60].Count)
		}

		other, err := behaviour.Recent(ctx, testdb.Unique("nobody"), []int{60, 3600})
		if err != nil || other[60] != (fraud.Recent{}) || other[3600] != (fraud.Recent{}) {
			t.Errorf("an account with no sends: %v, %v; want zeros", other, err)
		}
		if got, err := behaviour.Recent(ctx, account, nil); err != nil || len(got) != 0 {
			t.Errorf("no windows: %v, %v; want an empty answer", got, err)
		}
	})
}

func TestRedisSumsAreExactForHugeAmounts(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		behaviour := readyRedis(t, app, client)
		account := testdb.Unique("acct")
		const most = 1_000_000_000_000_000 // money.MaxUnits

		for i, amount := range []int64{most, most, most, most, most, most, most, most, most, most, 7} {
			if err := behaviour.Add(ctx, account, fmt.Sprintf("t%d", i), amount, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		got, err := behaviour.Recent(ctx, account, []int{60})
		if want := (fraud.Recent{Count: 11, Sum: 10*most + 7}); err != nil || got[60] != want {
			t.Errorf("Recent = %v, %v; want %v exactly, which a floating-point sum would lose", got[60], err, want)
		}
	})
}

func TestRedisForgetsSendsOlderThanTheLongestWindow(t *testing.T) {
	app, _ := testdb.Open(t)
	ctx := context.Background()
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		behaviour := readyRedis(t, app, client)
		account := testdb.Unique("acct")

		if err := behaviour.Add(ctx, account, "old", 5, time.Now().Add(-25*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := behaviour.Add(ctx, account, "new", 7, time.Now()); err != nil {
			t.Fatal(err)
		}
		if size := client.ZCard(ctx, "behaviour:"+account).Val(); size != 1 {
			t.Errorf("%d sends kept after adding one, want 1: the 25-hour-old one is cut", size)
		}
		got, _ := behaviour.Recent(ctx, account, []int{86400})
		if got[86400] != (fraud.Recent{Count: 1, Sum: 7}) {
			t.Errorf("Recent over 24 h = %v, want only the new send", got[86400])
		}
		if ttl := client.TTL(ctx, "behaviour:"+account).Val(); ttl <= 24*time.Hour {
			t.Errorf("the set expires in %v, want a little over 24 h", ttl)
		}
	})
}

type tester struct {
	t      *testing.T
	app    *pgxpool.Pool
	people *users.Service
	rules  *fraud.Rules
}

func (x tester) service(behaviour fraud.Behaviour, onError func(string, error)) *ledger.Service {
	checker := fraud.NewChecker(x.app, x.rules, time.Second, fraud.Hold)
	if behaviour != nil {
		checker.WithBehaviour(behaviour, onError)
	}
	return ledger.NewService(x.app, checker)
}

// wallet makes a user with a funded EUR wallet.
func (x tester) wallet(money *ledger.Service, topUp string) (users.User, ledger.Wallet) {
	x.t.Helper()
	ctx := context.Background()
	user := newUser(x.t, x.people)
	wallet, err := money.OpenWallet(ctx, user.ID, "EUR")
	if err != nil {
		x.t.Fatal(err)
	}
	if _, err := money.TopUp(ctx, user.ID, testdb.Unique("k"), wallet.ID, topUp); err != nil {
		x.t.Fatal(err)
	}
	return user, wallet
}

func (x tester) send(money *ledger.Service, from users.User, wallet ledger.Wallet, to users.User, amount string) ledger.Transfer {
	x.t.Helper()
	sent, err := money.Send(context.Background(), from.ID, testdb.Unique("k"), ledger.SendRequest{FromWallet: wallet.ID, ToUser: to.Tag, Amount: amount})
	if err != nil {
		x.t.Fatal(err)
	}
	return sent
}

func newTester(t *testing.T) tester {
	app, _ := testdb.Open(t)
	return tester{t: t, app: app, people: users.NewService(app), rules: fraud.NewRules(app)}
}

func TestRedisAndPostgresGiveTheSameAnswers(t *testing.T) {
	x := newTester(t)
	ctx := context.Background()
	admin := newAdmin(t, x.people)
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		x.t = t
		behaviour := readyRedis(t, x.app, client)
		money := x.service(behaviour, nil)
		postgres := fraud.NewPostgresBehaviour(x.app)

		ruleID := testdb.Unique("hold")
		if _, err := x.rules.Save(ctx, fraud.Rule{RuleID: ruleID, Priority: 1, Action: fraud.Hold, When: fraud.When{All: []fraud.Condition{
			{Metric: fraud.Amount, Op: "==", Value: json.Number("33.33")},
		}}}, admin); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { x.rules.Disable(ctx, ruleID, admin) })

		ana, wallet := x.wallet(money, "1000")
		bob := newUser(t, x.people)
		windows := []int{60, 3600, 86400}
		compare := func(step string, wantCount, wantSum int64) {
			t.Helper()
			fromRedis, err := behaviour.Recent(ctx, wallet.ID, windows)
			if err != nil {
				t.Fatal(err)
			}
			fromPostgres, err := postgres.Recent(ctx, wallet.ID, windows)
			if err != nil {
				t.Fatal(err)
			}
			if !equalRecent(fromRedis, fromPostgres) {
				t.Errorf("%s: Redis says %v, PostgreSQL says %v", step, fromRedis, fromPostgres)
			}
			if got := fromRedis[60]; got.Count != wantCount || got.Sum != wantSum {
				t.Errorf("%s: %v, want %d sends totalling %d", step, got, wantCount, wantSum)
			}
		}

		compare("before any send", 0, 0)
		x.send(money, ana, wallet, bob, "10")
		x.send(money, ana, wallet, bob, "2.50")
		compare("after two sends", 2, 1250)

		held := x.send(money, ana, wallet, bob, "33.33")
		if held.Status != ledger.Held {
			t.Fatalf("send of 33.33 = %s, want held", held.Status)
		}
		compare("a held send does not count", 2, 1250)

		if _, err := money.ApproveHold(ctx, admin, held.ID); err != nil {
			t.Fatal(err)
		}
		compare("an approved send counts", 3, 4583)

		if _, err := money.TopUp(ctx, ana.ID, testdb.Unique("k"), wallet.ID, "5"); err != nil {
			t.Fatal(err)
		}
		compare("a top-up does not count", 3, 4583)
	})
}

func TestVelocityRuleCountsSendsInRedis(t *testing.T) {
	x := newTester(t)
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		x.t = t
		money := x.service(readyRedis(t, x.app, client), nil)
		ana, wallet := x.wallet(money, "100")
		bob := newUser(t, x.people)

		for i := range 5 {
			if sent := x.send(money, ana, wallet, bob, "1"); sent.Status != ledger.Posted {
				t.Fatalf("send %d = %s, want posted", i+1, sent.Status)
			}
		}
		sixth := x.send(money, ana, wallet, bob, "1")
		if sixth.Status != ledger.Declined || sixth.Reason == nil || *sixth.Reason != ledger.DeclinedByRule {
			t.Errorf("sixth send in a minute = %s (%v), want declined by a rule", sixth.Status, sixth.Reason)
		}
	})
}

func TestRedisRebuildsFromPostgres(t *testing.T) {
	x := newTester(t)
	ctx := context.Background()
	eachRedis(t, func(t *testing.T, client *redis.Client) {
		x.t = t
		money := x.service(nil, nil)
		ana, wallet := x.wallet(money, "100")
		bob := newUser(t, x.people)
		x.send(money, ana, wallet, bob, "4")
		x.send(money, ana, wallet, bob, "6")

		client.Del(ctx, "behaviour:ready")
		behaviour := fraud.NewRedisBehaviour(client, x.app, quiet)
		if _, err := behaviour.Recent(ctx, wallet.ID, []int{60}); !errors.Is(err, fraud.ErrNotReady) {
			t.Fatalf("Recent on a Redis with no marker: error = %v, want %v", err, fraud.ErrNotReady)
		}

		want := fraud.Recent{Count: 2, Sum: 1000}
		deadline := time.Now().Add(10 * time.Second)
		for {
			got, err := behaviour.Recent(ctx, wallet.ID, []int{60})
			if err == nil {
				if got[60] != want {
					t.Fatalf("after the rebuild: %v, want %v", got[60], want)
				}
				break
			}
			if !errors.Is(err, fraud.ErrNotReady) || time.Now().After(deadline) {
				t.Fatalf("waiting for the rebuild: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}

		client.Del(ctx, "behaviour:ready")
		if err := behaviour.Prepare(ctx); err != nil {
			t.Fatal(err)
		}
		if got, err := behaviour.Recent(ctx, wallet.ID, []int{60}); err != nil || got[60] != want {
			t.Errorf("after Prepare: %v, %v; want %v", got[60], err, want)
		}
	})
}

func TestCheckFallsBackWhenRedisCannotAnswer(t *testing.T) {
	x := newTester(t)
	ctx := context.Background()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	behaviour := readyRedis(t, x.app, client)

	var mu sync.Mutex
	var failures []string
	checker := fraud.NewChecker(x.app, x.rules, time.Second, fraud.Hold).WithBehaviour(behaviour, func(op string, err error) {
		mu.Lock()
		defer mu.Unlock()
		failures = append(failures, op)
	})

	decision, err := checker.Check(ctx, anySender, 2500, eur)
	if err != nil || decision.Fallback || decision.Answer != fraud.Allow {
		t.Fatalf("with Redis working: %+v, %v; want a plain allow", decision, err)
	}

	mini.Close()
	decision, err = checker.Check(ctx, anySender, 2500, eur)
	if err != nil || !decision.Fallback || decision.Answer != fraud.Hold || decision.Inputs != nil {
		t.Errorf("with Redis down: %+v, %v; want a fallback hold and no error", decision, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(failures, []string{"read"}) {
		t.Errorf("failures reported = %v, want one read failure", failures)
	}
}

func TestSendIsHeldWhenRedisHasLostItsData(t *testing.T) {
	x := newTester(t)
	ctx := context.Background()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { client.Close() })
	behaviour := readyRedis(t, x.app, client)
	money := x.service(behaviour, nil)
	ana, wallet := x.wallet(money, "100")
	bob := newUser(t, x.people)

	mini.FlushAll()
	held := x.send(money, ana, wallet, bob, "1")
	if held.Status != ledger.Held {
		t.Errorf("a send while Redis is empty and unmarked = %s, want held by the fallback", held.Status)
	}
	var fallback bool
	if err := x.app.QueryRow(ctx, `SELECT fallback FROM decisions WHERE transfer_id = $1`, held.ID).Scan(&fallback); err != nil || !fallback {
		t.Errorf("the decision's fallback flag = %v, %v; want true", fallback, err)
	}
}

// failingAdds reads from PostgreSQL but cannot record posted sends.
type failingAdds struct{ fraud.Behaviour }

func (failingAdds) Add(context.Context, string, string, int64, time.Time) error {
	return errors.New("Redis is unreachable")
}

func TestPostedSendSurvivesFailureToRecordIt(t *testing.T) {
	x := newTester(t)
	var reported []string
	money := x.service(failingAdds{fraud.NewPostgresBehaviour(x.app)}, func(op string, err error) { reported = append(reported, op) })
	ana, wallet := x.wallet(money, "100")
	bob := newUser(t, x.people)

	sent := x.send(money, ana, wallet, bob, "10")
	if sent.Status != ledger.Posted {
		t.Errorf("send = %s, want posted: the money moved, so the answer must say so", sent.Status)
	}
	if !slices.Equal(reported, []string{"write"}) {
		t.Errorf("failures reported = %v, want one write failure", reported)
	}
}

func equalRecent(a, b map[int]fraud.Recent) bool {
	if len(a) != len(b) {
		return false
	}
	for window, recent := range a {
		if other, ok := b[window]; !ok || other != recent {
			return false
		}
	}
	return true
}
