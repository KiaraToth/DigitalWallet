package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"digitalwallet/internal/api"
	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/health"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/metrics"
	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

// monitored is a server with metrics, a health monitor and a fake Grafana.
type monitored struct {
	testServer
	stats   *metrics.Metrics
	grafana *recordingGrafana
}

// recordingGrafana stands in for Grafana and remembers what reached it.
type recordingGrafana struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (g *recordingGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r)
	g.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain")
	io.WriteString(w, "grafana says hello to "+r.URL.Path)
}

func (g *recordingGrafana) last() *http.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return nil
	}
	return g.requests[len(g.requests)-1]
}

func startMonitored(t *testing.T, withGrafana bool) monitored {
	app, owner := testdb.Open(t)
	stats := metrics.New()
	rules := fraud.NewRules(app).WithMetrics(stats)
	if err := rules.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	checker := fraud.NewChecker(app, rules, time.Second, fraud.Hold).WithMetrics(stats)
	wallets := ledger.NewService(app, checker).WithMetrics(stats)
	monitor := health.NewMonitor(app, rules, wallets, stats, health.Settings{RulesReload: time.Minute, DriftCheck: time.Minute, HoldExpiry: 24 * time.Hour})

	grafana := &recordingGrafana{}
	settings := api.Settings{FraudTimeLimit: time.Second, FraudFallback: fraud.Hold, HoldExpiry: 24 * time.Hour, Metrics: stats, Health: monitor}
	if withGrafana {
		upstream := httptest.NewServer(grafana)
		t.Cleanup(upstream.Close)
		settings.GrafanaURL, _ = url.Parse(upstream.URL)
	}
	handler := api.New(users.NewService(app), apikeys.NewService(app), wallets, rules, slog.New(slog.NewTextHandler(io.Discard, nil)), settings).Handler()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return monitored{testServer: testServer{url: server.URL, owner: owner}, stats: stats, grafana: grafana}
}

func (m monitored) scrape(t *testing.T) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	m.stats.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/metrics answered %d", recorder.Code)
	}
	return recorder.Body.String()
}

func (m monitored) admin(t *testing.T) *browser {
	b := m.browser(t)
	tag := b.signUp()
	if err := users.SetAdmin(context.Background(), m.owner, tag, true); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestHealthIsPublicAndMinimal(t *testing.T) {
	server := startMonitored(t, false)
	got := plain(t, server.testServer, "GET", "/v1/health", "")
	if got.status != http.StatusOK || got.body["status"] != "ok" || len(got.body) != 1 {
		t.Errorf("GET /v1/health = %d %v, want only status ok", got.status, got.body)
	}
}

func TestAdminHealthListsEveryPartForAdminsOnly(t *testing.T) {
	server := startMonitored(t, false)
	user, admin := server.browser(t), server.admin(t)
	user.signUp()

	expect(t, "admin health, signed out", plain(t, server.testServer, "GET", "/v1/admin/health", ""), http.StatusUnauthorized)
	got := user.call("GET", "/v1/admin/health", nil)
	expect(t, "admin health for a normal user", got, http.StatusForbidden)
	if errorCode(got) != "not_admin" {
		t.Errorf("error code %q, want not_admin", errorCode(got))
	}

	report := admin.call("GET", "/v1/admin/health", nil)
	expect(t, "admin health for an admin", report, http.StatusOK)
	statuses := map[string]string{}
	for _, c := range report.body["components"].([]any) {
		component := c.(map[string]any)
		statuses[component["name"].(string)] = component["status"].(string)
		if component["detail"] == "" {
			t.Errorf("%v has no detail", component["name"])
		}
	}
	want := map[string]string{"PostgreSQL": "ok", "Redis": "off", "Kafka": "off", "Fraud rules": "ok"}
	for name, status := range want {
		if statuses[name] != status {
			t.Errorf("%s is %q, want %q (all: %v)", name, statuses[name], status, statuses)
		}
	}
	for _, name := range []string{"Outbox", "Fraud checks", "Ledger check", "Held transfers"} {
		if _, ok := statuses[name]; !ok {
			t.Errorf("the report has no %s", name)
		}
	}
	if report.body["checked_at"] == nil || report.body["status"] == nil {
		t.Errorf("report = %v", report.body)
	}
}

func TestMetricsAfterASend(t *testing.T) {
	server := startMonitored(t, false)
	ana, bob := server.browser(t), server.browser(t)
	ana.signUp()
	bobTag := bob.signUp()
	from := ana.openWallet("EUR", "50")
	if got := ana.call("POST", "/v1/transfers", map[string]string{"from_wallet": from, "to_user": bobTag, "amount": "5"}, "Idempotency-Key", testdb.Unique("k")); got.status != http.StatusCreated {
		t.Fatalf("send: %d %v", got.status, got.body)
	}
	ana.call("GET", "/v1/no-such-thing/"+testdb.Unique("x"), nil)

	text := server.scrape(t)
	for _, name := range []string{
		"http_requests_total", "http_request_duration_seconds_bucket", "wallet_transfers_total",
		"fraud_check_duration_seconds_bucket", "fraud_decisions_total", "fraud_rules_version", "fraud_rule_reloads_total",
		"go_goroutines", "process_cpu_seconds_total",
	} {
		if !strings.Contains(text, name) {
			t.Errorf("/metrics has no %s", name)
		}
	}
	for _, want := range []string{
		`http_requests_total{method="POST",route="/v1/transfers",status="201"} 1`,
		`wallet_transfers_total{kind="transfer",reason="",status="posted"} 1`,
		`wallet_transfers_total{kind="top_up",reason="",status="posted"} 1`,
		`route="/v1/*"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
	if strings.Contains(text, from) || strings.Contains(text, "no-such-thing") || strings.Contains(text, bobTag) {
		t.Error("/metrics contains an id, a user tag or a raw path")
	}
}

func TestGrafanaIsForAdminsAndLosesTheirCredentials(t *testing.T) {
	server := startMonitored(t, true)
	user, admin := server.browser(t), server.admin(t)
	user.signUp()

	expect(t, "Grafana, signed out", plain(t, server.testServer, "GET", "/grafana/", ""), http.StatusUnauthorized)
	expect(t, "Grafana for a normal user", user.call("GET", "/grafana/d/wallet", nil), http.StatusForbidden)
	expect(t, "a Grafana POST for a normal user", user.call("POST", "/grafana/api/ds/query", map[string]any{}), http.StatusForbidden)
	if server.grafana.last() != nil {
		t.Fatal("a request from a non-admin reached Grafana")
	}

	request, _ := http.NewRequest("POST", server.url+"/grafana/api/ds/query?x=1", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer should-not-arrive")
	admin.client.Jar.SetCookies(mustURL(server.url), []*http.Cookie{{Name: "grafana_session", Value: "g", Path: "/"}})
	response, err := admin.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a wrong key got %d %s, want 401", response.StatusCode, body)
	}

	request, _ = http.NewRequest("POST", server.url+"/grafana/api/ds/query?x=1", strings.NewReader("{}"))
	response, err = admin.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), "/grafana/api/ds/query") {
		t.Fatalf("an admin's Grafana POST got %d %s", response.StatusCode, body)
	}

	seen := server.grafana.last()
	if seen == nil {
		t.Fatal("nothing reached Grafana")
	}
	if seen.URL.Path != "/grafana/api/ds/query" || seen.URL.RawQuery != "x=1" {
		t.Errorf("Grafana got %s?%s, want the path kept as it was", seen.URL.Path, seen.URL.RawQuery)
	}
	if _, err := seen.Cookie("session"); err == nil {
		t.Error("the wallet session cookie reached Grafana")
	}
	if seen.Header.Get("Authorization") != "" {
		t.Error("an Authorization header reached Grafana")
	}
	if cookie, err := seen.Cookie("grafana_session"); err != nil || cookie.Value != "g" {
		t.Error("Grafana's own cookie was removed too")
	}
	if seen.Host != mustURL(server.url).Host {
		t.Errorf("Grafana saw the host %s, want the one the browser used (%s)", seen.Host, mustURL(server.url).Host)
	}
}

func TestGrafanaNotConfigured(t *testing.T) {
	server := startMonitored(t, false)
	got := server.admin(t).call("GET", "/grafana/", nil)
	if got.status != http.StatusNotFound || errorCode(got) != "grafana_not_configured" {
		t.Errorf("GET /grafana/ = %d %v, want 404 grafana_not_configured", got.status, got.body)
	}
}

func mustURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}
