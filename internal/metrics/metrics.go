// Package metrics holds the numbers the program reports to Prometheus.
package metrics

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const fallbackWindowMinutes = 5

type Metrics struct {
	registry *prometheus.Registry

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec

	transfers    *prometheus.CounterVec
	holdsPending prometheus.Gauge
	holdsExpired prometheus.Counter

	fraudTimeLimit  prometheus.Gauge
	fraudDuration   prometheus.Histogram
	fraudDecisions  *prometheus.CounterVec
	fraudFallbacks  prometheus.Counter
	rulesVersion    prometheus.Gauge
	rulesReloads    *prometheus.CounterVec
	behaviourErrors *prometheus.CounterVec

	outboxUnpublished prometheus.Gauge
	outboxOldest      prometheus.Gauge
	outboxPublished   prometheus.Counter
	outboxErrors      prometheus.Counter

	driftProblems *prometheus.GaugeVec
	driftLastRun  prometheus.Gauge

	window fallbackWindow
}

func New() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	factory := func(c prometheus.Collector) { m.registry.MustRegister(c) }

	m.httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total", Help: "HTTP requests, by route pattern, method and status."},
		[]string{"route", "method", "status"})
	m.httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "http_request_duration_seconds", Help: "Time to answer an HTTP request, by route pattern.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}},
		[]string{"route"})

	m.transfers = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "wallet_transfers_total", Help: "Transfers by how they ended."},
		[]string{"kind", "status", "reason"})
	m.holdsPending = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "holds_pending", Help: "Transfers held for review right now."})
	m.holdsExpired = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "holds_expired_total", Help: "Held transfers declined because nobody reviewed them in time."})

	m.fraudTimeLimit = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "fraud_time_limit_seconds", Help: "The longest a fraud check may take (FRAUD_TIME_LIMIT_MS)."})
	m.fraudDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "fraud_check_duration_seconds", Help: "Time a fraud check took.",
		Buckets: []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1}})
	m.fraudDecisions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fraud_decisions_total", Help: "Fraud decisions by answer and the rule that decided (empty for allow)."},
		[]string{"answer", "rule_id"})
	m.fraudFallbacks = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "fraud_fallbacks_total", Help: "Checks answered with the fallback action because they ran out of time or could not read recent behaviour."})
	m.rulesVersion = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "fraud_rules_version", Help: "Version of the rule set in memory."})
	m.rulesReloads = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fraud_rule_reloads_total", Help: "Reloads of the rule set, by what started them."},
		[]string{"trigger"})
	m.behaviourErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "behaviour_errors_total", Help: "Failures to read (read) or record (write) recent behaviour."},
		[]string{"op"})

	m.outboxUnpublished = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "outbox_unpublished", Help: "Events waiting in the outbox."})
	m.outboxOldest = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "outbox_oldest_unpublished_seconds", Help: "Age of the oldest event waiting in the outbox; 0 if none."})
	m.outboxPublished = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "outbox_published_total", Help: "Events sent to Kafka."})
	m.outboxErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "outbox_publish_errors_total", Help: "Failed attempts to send events to Kafka."})

	m.driftProblems = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "ledger_drift_problems", Help: "Problems the last ledger check found, by check."},
		[]string{"check"})
	m.driftLastRun = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "ledger_drift_last_run_timestamp_seconds", Help: "When the ledger check last finished."})

	for _, c := range []prometheus.Collector{
		m.httpRequests, m.httpDuration, m.transfers, m.holdsPending, m.holdsExpired,
		m.fraudTimeLimit, m.fraudDuration, m.fraudDecisions, m.fraudFallbacks, m.rulesVersion, m.rulesReloads, m.behaviourErrors,
		m.outboxUnpublished, m.outboxOldest, m.outboxPublished, m.outboxErrors, m.driftProblems, m.driftLastRun,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	} {
		factory(c)
	}
	return m
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// WatchPool reports the statistics of the database pool.
func (m *Metrics) WatchPool(db *pgxpool.Pool) {
	if m == nil {
		return
	}
	gauge := func(name, help string, value func(*pgxpool.Stat) float64) {
		m.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: name, Help: help},
			func() float64 { return value(db.Stat()) }))
	}
	counter := func(name, help string, value func(*pgxpool.Stat) float64) {
		m.registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help},
			func() float64 { return value(db.Stat()) }))
	}
	gauge("db_pool_connections", "Connections in the pool, open now.", func(s *pgxpool.Stat) float64 { return float64(s.TotalConns()) })
	gauge("db_pool_connections_in_use", "Connections a query is using now.", func(s *pgxpool.Stat) float64 { return float64(s.AcquiredConns()) })
	gauge("db_pool_connections_max", "The most connections the pool opens.", func(s *pgxpool.Stat) float64 { return float64(s.MaxConns()) })
	counter("db_pool_acquires_total", "Connections taken from the pool.", func(s *pgxpool.Stat) float64 { return float64(s.AcquireCount()) })
	counter("db_pool_acquires_waited_total", "Times a query had to wait because every connection was in use.", func(s *pgxpool.Stat) float64 { return float64(s.EmptyAcquireCount()) })
	counter("db_pool_acquire_wait_seconds_total", "Time spent waiting for a connection.", func(s *pgxpool.Stat) float64 { return s.AcquireDuration().Seconds() })
}

func (m *Metrics) HTTPRequest(route, method string, status int, took time.Duration) {
	if m == nil {
		return
	}
	m.httpRequests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.httpDuration.WithLabelValues(route).Observe(took.Seconds())
}

// Transfer counts a transfer that ended as posted, held or declined.
func (m *Metrics) Transfer(kind, status, reason string) {
	if m == nil {
		return
	}
	m.transfers.WithLabelValues(kind, status, reason).Inc()
}

func (m *Metrics) HoldsExpired(n int) {
	if m == nil {
		return
	}
	m.holdsExpired.Add(float64(n))
}

func (m *Metrics) SetHoldsPending(n int) {
	if m == nil {
		return
	}
	m.holdsPending.Set(float64(n))
}

func (m *Metrics) SetFraudTimeLimit(limit time.Duration) {
	if m == nil {
		return
	}
	m.fraudTimeLimit.Set(limit.Seconds())
}

// FraudChecked records one fraud check. ruleID is empty when no rule matched.
func (m *Metrics) FraudChecked(answer, ruleID string, fallback bool, took time.Duration) {
	if m == nil {
		return
	}
	m.fraudDuration.Observe(took.Seconds())
	m.fraudDecisions.WithLabelValues(answer, ruleID).Inc()
	if fallback {
		m.fraudFallbacks.Inc()
	}
	m.window.add(time.Now(), fallback)
}

// FallbackRate is how many checks ran in the last five minutes and how many of them used the fallback action.
func (m *Metrics) FallbackRate() (checks, fallbacks int64) {
	if m == nil {
		return 0, 0
	}
	return m.window.total(time.Now())
}

func (m *Metrics) BehaviourError(op string) {
	if m == nil {
		return
	}
	m.behaviourErrors.WithLabelValues(op).Inc()
}

func (m *Metrics) RulesLoaded(trigger string, version int64) {
	if m == nil {
		return
	}
	m.rulesReloads.WithLabelValues(trigger).Inc()
	m.rulesVersion.Set(float64(version))
}

func (m *Metrics) OutboxPublished(n int) {
	if m == nil {
		return
	}
	m.outboxPublished.Add(float64(n))
}

func (m *Metrics) OutboxPublishError() {
	if m == nil {
		return
	}
	m.outboxErrors.Inc()
}

func (m *Metrics) SetOutbox(unpublished int, oldest time.Duration) {
	if m == nil {
		return
	}
	m.outboxUnpublished.Set(float64(unpublished))
	m.outboxOldest.Set(oldest.Seconds())
}

// DriftRun records the result of a ledger check: how many problems each check found (every check is listed, with 0 for none).
func (m *Metrics) DriftRun(problems map[string]int, finished time.Time) {
	if m == nil {
		return
	}
	for check, n := range problems {
		m.driftProblems.WithLabelValues(check).Set(float64(n))
	}
	m.driftLastRun.Set(float64(finished.Unix()))
}

// fallbackWindow counts checks and fallbacks per minute for the last few minutes.
type fallbackWindow struct {
	mu      sync.Mutex
	minutes [fallbackWindowMinutes]struct{ minute, checks, fallbacks int64 }
}

func (w *fallbackWindow) add(now time.Time, fallback bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	minute := now.Unix() / 60
	slot := &w.minutes[minute%fallbackWindowMinutes]
	if slot.minute != minute {
		*slot = struct{ minute, checks, fallbacks int64 }{minute: minute}
	}
	slot.checks++
	if fallback {
		slot.fallbacks++
	}
}

func (w *fallbackWindow) total(now time.Time) (checks, fallbacks int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	minute := now.Unix() / 60
	for _, slot := range w.minutes {
		if minute-slot.minute < fallbackWindowMinutes {
			checks += slot.checks
			fallbacks += slot.fallbacks
		}
	}
	return checks, fallbacks
}
