package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/api"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

type testServer struct {
	url   string
	owner *pgxpool.Pool
}

type browser struct {
	t      *testing.T
	server testServer
	client *http.Client
}

type answer struct {
	status int
	body   map[string]any
}

func start(t *testing.T) testServer {
	app, owner := testdb.Open(t)
	wallets := ledger.NewService(app, fraud.NewChecker(app, time.Second, fraud.Hold))
	handler := api.New(users.NewService(app), wallets, fraud.NewRules(app), slog.New(slog.NewTextHandler(io.Discard, nil)),
		api.Settings{FraudTimeLimit: time.Second, FraudFallback: fraud.Hold, HoldExpiry: 24 * time.Hour}).Handler()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return testServer{url: server.URL, owner: owner}
}

func (s testServer) browser(t *testing.T) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, server: s, client: &http.Client{Jar: jar}}
}

func (b *browser) call(method, path string, body any, headers ...string) answer {
	b.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	}
	request, _ := http.NewRequest(method, b.server.url+path, reader)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Requested-With", "test")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}

	response, err := b.client.Do(request)
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	result := answer{status: response.StatusCode, body: map[string]any{}}
	json.NewDecoder(response.Body).Decode(&result.body)
	return result
}

func (b *browser) signUp() (tag string) {
	b.t.Helper()
	tag = testdb.Unique("u")
	got := b.call("POST", "/v1/sign-up", map[string]string{"email": tag + "@example.com", "tag": tag, "name": "Test", "password": "correct horse"})
	if got.status != http.StatusCreated {
		b.t.Fatalf("sign-up: %d %v", got.status, got.body)
	}
	return tag
}

func (b *browser) openWallet(currency, topUp string) string {
	b.t.Helper()
	wallet := b.call("POST", "/v1/wallets", map[string]string{"currency": currency})
	if wallet.status != http.StatusCreated {
		b.t.Fatalf("open wallet: %d %v", wallet.status, wallet.body)
	}
	id := wallet.body["id"].(string)
	if topUp != "" {
		if got := b.call("POST", "/v1/wallets/"+id+"/top-ups", map[string]string{"amount": topUp}, "Idempotency-Key", testdb.Unique("k")); got.status != http.StatusCreated {
			b.t.Fatalf("top-up: %d %v", got.status, got.body)
		}
	}
	return id
}

func expect(t *testing.T, what string, got answer, status int) {
	t.Helper()
	if got.status != status {
		t.Errorf("%s: status %d %v, want %d", what, got.status, got.body, status)
	}
}

func errorCode(got answer) string {
	if failure, ok := got.body["error"].(map[string]any); ok {
		return failure["code"].(string)
	}
	return ""
}

func TestSignInAndSessions(t *testing.T) {
	server := start(t)
	ana := server.browser(t)

	expect(t, "wallets before signing in", ana.call("GET", "/v1/wallets", nil), http.StatusUnauthorized)
	request, _ := http.NewRequest("POST", server.url+"/v1/sign-in", bytes.NewReader([]byte(`{}`)))
	if response, _ := http.DefaultClient.Do(request); response.StatusCode != http.StatusForbidden {
		t.Errorf("a POST without X-Requested-With: status %d, want 403", response.StatusCode)
	}

	tag := ana.signUp()
	if me := ana.call("GET", "/v1/me", nil); me.status != http.StatusOK || me.body["tag"] != tag || me.body["is_admin"] != false {
		t.Errorf("GET /v1/me = %d %v", me.status, me.body)
	}
	expect(t, "sign-up with a taken usertag",
		server.browser(t).call("POST", "/v1/sign-up", map[string]string{"email": "x" + tag + "@example.com", "tag": tag, "name": "X", "password": "correct horse"}),
		http.StatusConflict)
	expect(t, "an unknown JSON field", ana.call("PUT", "/v1/me", map[string]string{"nickname": "A"}), http.StatusBadRequest)

	phone := server.browser(t)
	expect(t, "wrong password", phone.call("POST", "/v1/sign-in", map[string]any{"email": tag + "@example.com", "password": "nope nope"}), http.StatusUnauthorized)
	expect(t, "sign in on a phone", phone.call("POST", "/v1/sign-in", map[string]any{"email": tag + "@example.com", "password": "correct horse", "remember": true}), http.StatusOK)

	sessions := ana.call("GET", "/v1/me/sessions", nil)
	if list := sessions.body["sessions"].([]any); len(list) != 2 {
		t.Fatalf("%d sessions, want 2", len(list))
	}
	expect(t, "change password", ana.call("POST", "/v1/me/password", map[string]string{"current_password": "correct horse", "new_password": "battery staple"}), http.StatusNoContent)
	expect(t, "the phone after the password change", phone.call("GET", "/v1/me", nil), http.StatusUnauthorized)
	expect(t, "sign out", ana.call("POST", "/v1/sign-out", nil), http.StatusNoContent)
	expect(t, "after signing out", ana.call("GET", "/v1/me", nil), http.StatusUnauthorized)
}

func TestMoneyThroughTheAPI(t *testing.T) {
	server := start(t)
	ana, bob := server.browser(t), server.browser(t)
	ana.signUp()
	bobTag := bob.signUp()
	from := ana.openWallet("EUR", "100")

	expect(t, "top-up without a key", ana.call("POST", "/v1/wallets/"+from+"/top-ups", map[string]string{"amount": "1"}), http.StatusBadRequest)
	key := testdb.Unique("k")
	expect(t, "first top-up with a key", ana.call("POST", "/v1/wallets/"+from+"/top-ups", map[string]string{"amount": "5"}, "Idempotency-Key", key), http.StatusCreated)
	expect(t, "the same key again", ana.call("POST", "/v1/wallets/"+from+"/top-ups", map[string]string{"amount": "5"}, "Idempotency-Key", key), http.StatusCreated)
	if got := ana.call("POST", "/v1/wallets/"+from+"/top-ups", map[string]string{"amount": "6"}, "Idempotency-Key", key); got.status != http.StatusUnprocessableEntity || errorCode(got) != "idempotency_key_reused" {
		t.Errorf("same key, different amount: %d %v", got.status, got.body)
	}
	if got := ana.call("POST", "/v1/wallets/"+from+"/withdrawals", map[string]string{"amount": "1000"}, "Idempotency-Key", testdb.Unique("k")); got.status != http.StatusOK || got.body["status"] != "declined" {
		t.Errorf("withdrawing too much: %d %v, want 200 declined", got.status, got.body)
	}

	sent := ana.call("POST", "/v1/transfers", map[string]string{"from_wallet": from, "to_user": "@" + bobTag, "amount": "25.5"}, "Idempotency-Key", testdb.Unique("k"))
	if sent.status != http.StatusCreated || sent.body["amount"] != "25.50" || sent.body["rate"] != "1" {
		t.Fatalf("send: %d %v, want 201 with amount 25.50 at rate 1", sent.status, sent.body)
	}

	wallets := ana.call("GET", "/v1/wallets", nil)
	if wallets.body["total"] != "79.50" || wallets.body["base_currency"] != "EUR" {
		t.Errorf("GET /v1/wallets = %v, want a total of 79.50 EUR", wallets.body)
	}
	incoming := bob.call("GET", "/v1/transfers", nil).body["transfers"].([]any)
	if len(incoming) != 1 || incoming[0].(map[string]any)["to_tag"] != bobTag {
		t.Errorf("bob's transfers = %v, want the one send to him", incoming)
	}
	expect(t, "someone else's wallet history", bob.call("GET", "/v1/wallets/"+from+"/transfers", nil), http.StatusNotFound)
	expect(t, "closing a wallet with money", ana.call("DELETE", "/v1/wallets/"+from, nil), http.StatusConflict)
}

func TestAdminEndpoints(t *testing.T) {
	server := start(t)
	ana, bob, admin := server.browser(t), server.browser(t), server.browser(t)
	ana.signUp()
	bobTag := bob.signUp()
	adminTag := admin.signUp()
	from := ana.openWallet("EUR", "900")

	expect(t, "rules as a normal user", admin.call("GET", "/v1/rules", nil), http.StatusForbidden)
	if err := users.SetAdmin(context.Background(), server.owner, adminTag, true); err != nil {
		t.Fatal(err)
	}
	if rules := admin.call("GET", "/v1/rules", nil); rules.status != http.StatusOK || len(rules.body["rules"].([]any)) < 2 {
		t.Fatalf("GET /v1/rules = %d %v", rules.status, rules.body)
	}

	ruleID := testdb.Unique("hold")
	rule := map[string]any{"priority": 1, "action": "hold", "when": map[string]any{"all": []any{
		map[string]any{"metric": "amount", "op": "==", "value": 888.88},
	}}}
	expect(t, "saving a rule", admin.call("PUT", "/v1/rules/"+ruleID, rule), http.StatusOK)
	t.Cleanup(func() { admin.call("POST", "/v1/rules/"+ruleID+"/disable", nil) })
	expect(t, "an invalid rule", admin.call("PUT", "/v1/rules/bad", map[string]any{"action": "block"}), http.StatusBadRequest)

	held := ana.call("POST", "/v1/transfers", map[string]string{"from_wallet": from, "to_user": bobTag, "amount": "888.88"}, "Idempotency-Key", testdb.Unique("k"))
	if held.status != http.StatusAccepted || held.body["status"] != "held" {
		t.Fatalf("a send matching the hold rule: %d %v, want 202 held", held.status, held.body)
	}
	holdID := held.body["id"].(string)

	holds := admin.call("GET", "/v1/holds", nil).body["holds"].([]any)
	if len(holds) == 0 || holds[0].(map[string]any)["expires_at"] == nil {
		t.Errorf("GET /v1/holds = %v, want held transfers with an expiry", holds)
	}
	history := admin.call("GET", "/v1/rules/"+ruleID+"/history", nil).body["versions"].([]any)
	if len(history) != 1 || history[0].(map[string]any)["changed_by"] != adminTag {
		t.Errorf("rule history = %v, want one version saved by the admin", history)
	}
	overview := ana.call("GET", "/v1/overview", nil).body
	if fraudStats := overview["fraud"].(map[string]any); fraudStats["held"].(float64) != 1 || fraudStats["time_limit_ms"].(float64) != 1000 {
		t.Errorf("ana's overview = %v, want one held send and the 1 s time limit", overview)
	}

	decisions := admin.call("GET", "/v1/decisions?transfer="+holdID, nil).body["decisions"].([]any)
	if len(decisions) != 1 || decisions[0].(map[string]any)["rule_id"] != ruleID {
		t.Fatalf("decisions for the hold = %v", decisions)
	}
	decisionID := decisions[0].(map[string]any)["id"].(float64)
	if replay := admin.call("POST", "/v1/decisions/"+strconv.FormatInt(int64(decisionID), 10)+"/replay", nil); replay.body["matches"] != true {
		t.Errorf("replay = %d %v, want a match", replay.status, replay.body)
	}

	expect(t, "approving as a normal user", ana.call("POST", "/v1/holds/"+holdID+"/approve", nil), http.StatusForbidden)
	if approved := admin.call("POST", "/v1/holds/"+holdID+"/approve", nil); approved.status != http.StatusCreated || approved.body["status"] != "posted" {
		t.Errorf("approve = %d %v, want 201 posted", approved.status, approved.body)
	}
	expect(t, "approving twice", admin.call("POST", "/v1/holds/"+holdID+"/approve", nil), http.StatusNotFound)

	rule["rule_id"] = ruleID
	if test := admin.call("POST", "/v1/rules/test", rule); test.status != http.StatusOK || test.body["checked"] == nil {
		t.Errorf("rule test = %d %v", test.status, test.body)
	}
}
