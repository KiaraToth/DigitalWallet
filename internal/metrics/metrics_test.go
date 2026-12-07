package metrics_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"digitalwallet/internal/metrics"
)

func scrape(m *metrics.Metrics) string {
	recorder := httptest.NewRecorder()
	m.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	return recorder.Body.String()
}

func TestEveryMetricOfThePlanIsReported(t *testing.T) {
	m := metrics.New()
	m.HTTPRequest("/v1/x", "GET", 200, time.Millisecond)
	m.Transfer("transfer", "declined", "insufficient_funds")
	m.HoldsExpired(2)
	m.SetHoldsPending(3)
	m.FraudChecked("hold", "rule-1", true, time.Millisecond)
	m.BehaviourError("read")
	m.RulesLoaded("notify", 7)
	m.OutboxPublished(4)
	m.OutboxPublishError()
	m.SetOutbox(5, 12*time.Second)
	m.DriftRun(map[string]int{"balance_matches_entries": 1, "no_negative_wallet": 0}, time.Unix(1000, 0))

	text := scrape(m)
	for _, want := range []string{
		`http_requests_total{method="GET",route="/v1/x",status="200"} 1`,
		`http_request_duration_seconds_count{route="/v1/x"} 1`,
		`wallet_transfers_total{kind="transfer",reason="insufficient_funds",status="declined"} 1`,
		`holds_expired_total 2`,
		`holds_pending 3`,
		`fraud_check_duration_seconds_count 1`,
		`fraud_decisions_total{answer="hold",rule_id="rule-1"} 1`,
		`fraud_fallbacks_total 1`,
		`fraud_rules_version 7`,
		`fraud_rule_reloads_total{trigger="notify"} 1`,
		`behaviour_errors_total{op="read"} 1`,
		`outbox_published_total 4`,
		`outbox_publish_errors_total 1`,
		`outbox_unpublished 5`,
		`outbox_oldest_unpublished_seconds 12`,
		`ledger_drift_problems{check="balance_matches_entries"} 1`,
		`ledger_drift_problems{check="no_negative_wallet"} 0`,
		`ledger_drift_last_run_timestamp_seconds 1000`,
		`go_goroutines`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}

func TestFallbackRateCountsTheLastMinutes(t *testing.T) {
	m := metrics.New()
	for i := range 10 {
		m.FraudChecked("allow", "", i < 3, time.Millisecond)
	}
	if checks, fallbacks := m.FallbackRate(); checks != 10 || fallbacks != 3 {
		t.Errorf("FallbackRate = %d, %d; want 10, 3", checks, fallbacks)
	}
}

func TestNilMetricsDoNothing(t *testing.T) {
	var m *metrics.Metrics
	m.HTTPRequest("/x", "GET", 200, 0)
	m.Transfer("a", "b", "")
	m.FraudChecked("allow", "", false, 0)
	m.RulesLoaded("timer", 1)
	m.SetOutbox(1, 0)
	m.DriftRun(nil, time.Now())
	m.WatchPool(nil)
	if checks, fallbacks := m.FallbackRate(); checks != 0 || fallbacks != 0 {
		t.Error("nil metrics report numbers")
	}
}
