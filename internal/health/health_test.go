package health_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/health"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/metrics"
	"digitalwallet/internal/testdb"
)

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func monitor(t *testing.T) (*health.Monitor, *ledger.Service, *metrics.Metrics) {
	app, _ := testdb.Open(t)
	stats := metrics.New()
	rules := fraud.NewRules(app).WithMetrics(stats)
	if err := rules.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	wallets := ledger.NewService(app, fraud.NewChecker(app, rules, time.Second, fraud.Hold)).WithMetrics(stats)
	return health.NewMonitor(app, rules, wallets, stats, health.Settings{RulesReload: time.Minute, DriftCheck: time.Minute, HoldExpiry: time.Hour}), wallets, stats
}

func find(t *testing.T, report health.Report, name string) health.Component {
	t.Helper()
	for _, c := range report.Components {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no component %q in %+v", name, report.Components)
	return health.Component{}
}

func TestReadyAndReport(t *testing.T) {
	m, _, _ := monitor(t)
	if err := m.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	report := m.Report(context.Background())
	if c := find(t, report, "PostgreSQL"); c.Status != health.OK {
		t.Errorf("PostgreSQL = %+v", c)
	}
	if c := find(t, report, "Redis"); c.Status != health.Off {
		t.Errorf("Redis without REDIS_URL = %+v, want off", c)
	}
	if c := find(t, report, "Kafka"); c.Status != health.Off {
		t.Errorf("Kafka without brokers = %+v, want off", c)
	}
	if c := find(t, report, "Fraud rules"); c.Status != health.OK {
		t.Errorf("Fraud rules = %+v", c)
	}
	if report.Status == health.Fail {
		t.Errorf("a healthy system reports %q: %+v", report.Status, report.Components)
	}
}

func TestRedisPart(t *testing.T) {
	m, _, _ := monitor(t)
	if c := find(t, m.WithRedis(pinger{}).Report(context.Background()), "Redis"); c.Status != health.OK {
		t.Errorf("Redis answering = %+v", c)
	}
	report := m.WithRedis(pinger{errors.New("connection refused")}).Report(context.Background())
	if c := find(t, report, "Redis"); c.Status != health.Fail {
		t.Errorf("Redis down = %+v, want fail", c)
	}
	if report.Status != health.Fail {
		t.Errorf("overall = %q, want fail when a part fails", report.Status)
	}
}

func TestLedgerCheckReportsItsResult(t *testing.T) {
	m, wallets, _ := monitor(t)
	if c := find(t, m.Report(context.Background()), "Ledger check"); c.Status != health.Warn {
		t.Errorf("before the first run = %+v, want warn", c)
	}
	if _, err := wallets.CheckDrift(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := find(t, m.Report(context.Background()), "Ledger check")
	if c.Status != health.OK && c.Status != health.Fail {
		t.Errorf("after a run = %+v", c)
	}
	if last := wallets.LastDrift(); last == nil || last.FinishedAt.IsZero() {
		t.Errorf("LastDrift = %+v", last)
	}
}

func TestSampleFeedsTheGauges(t *testing.T) {
	m, _, stats := monitor(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx, time.Hour) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		recorder := scrape(stats)
		if contains(recorder, "outbox_unpublished ") && contains(recorder, "holds_pending ") {
			cancel()
			<-done
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	t.Error("the outbox and holds gauges were never sampled")
}
