// Package health answers "is the system working?", for the container healthcheck (is PostgreSQL there?) and for the admin Health page (one entry per part, with how it is doing).
package health

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/metrics"
	"digitalwallet/internal/outbox"
)

const (
	OK   = "ok"
	Warn = "warn"
	Fail = "fail"
	// Off is a part that is not set up, as REDIS_URL being empty: it is not a problem, and the detail says what is used instead.
	Off = "off"

	pingLimit = 2 * time.Second
)

type Component struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type Report struct {
	Status     string      `json:"status"`
	CheckedAt  time.Time   `json:"checked_at"`
	Components []Component `json:"components"`
}

// Pinger is anything that can say whether it answers, such as Redis.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Settings are the values the report judges against.
type Settings struct {
	RulesReload time.Duration
	DriftCheck  time.Duration
	HoldExpiry  time.Duration
}

type Monitor struct {
	db       *pgxpool.Pool
	rules    *fraud.Rules
	ledger   *ledger.Service
	metrics  *metrics.Metrics
	settings Settings

	redis Pinger        // nil if Redis is not used
	relay *outbox.Relay // nil if Kafka is not used
}

func NewMonitor(db *pgxpool.Pool, rules *fraud.Rules, wallets *ledger.Service, m *metrics.Metrics, settings Settings) *Monitor {
	return &Monitor{db: db, rules: rules, ledger: wallets, metrics: m, settings: settings}
}

// WithRedis adds Redis to the report.
func (m *Monitor) WithRedis(redis Pinger) *Monitor {
	m.redis = redis
	return m
}

// WithRelay adds the Kafka relay to the report.
func (m *Monitor) WithRelay(relay *outbox.Relay) *Monitor {
	m.relay = relay
	return m
}

// Ready says whether the program can serve: PostgreSQL answers.
func (m *Monitor) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pingLimit)
	defer cancel()
	return m.db.Ping(ctx)
}

// Run samples the database-backed numbers for Prometheus until ctx ends.
func (m *Monitor) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		m.sample(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type backlog struct {
	count  int
	oldest time.Duration
}

func (m *Monitor) outboxBacklog(ctx context.Context) (backlog, error) {
	var b backlog
	var oldest *time.Time
	err := m.db.QueryRow(ctx,
		`SELECT (SELECT count(*) FROM outbox WHERE published_at IS NULL),
			(SELECT created_at FROM outbox WHERE published_at IS NULL ORDER BY id LIMIT 1)`).Scan(&b.count, &oldest)
	if oldest != nil {
		b.oldest = time.Since(*oldest)
	}
	return b, err
}

func (m *Monitor) heldTransfers(ctx context.Context) (backlog, error) {
	var b backlog
	var oldest *time.Time
	err := m.db.QueryRow(ctx,
		`SELECT (SELECT count(*) FROM transfers WHERE status = 'held'),
			(SELECT min(created_at) FROM transfers WHERE status = 'held')`).Scan(&b.count, &oldest)
	if oldest != nil {
		b.oldest = time.Since(*oldest)
	}
	return b, err
}

func (m *Monitor) sample(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if b, err := m.outboxBacklog(ctx); err == nil {
		m.metrics.SetOutbox(b.count, b.oldest)
	}
	if b, err := m.heldTransfers(ctx); err == nil {
		m.metrics.SetHoldsPending(b.count)
	}
}

// Report checks every part now.
func (m *Monitor) Report(ctx context.Context) Report {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	report := Report{Status: OK, CheckedAt: time.Now().UTC()}
	outboxPart, kafkaPart := m.outbox(ctx)
	report.Components = []Component{
		m.postgres(ctx),
		m.redisPart(ctx),
		kafkaPart,
		outboxPart,
		m.rulesPart(),
		m.fraudPart(),
		m.driftPart(),
		m.holdsPart(ctx),
	}
	for _, c := range report.Components {
		switch {
		case c.Status == Fail:
			report.Status = Fail
		case c.Status == Warn && report.Status == OK:
			report.Status = Warn
		}
	}
	return report
}

func (m *Monitor) postgres(ctx context.Context) Component {
	started := time.Now()
	if err := m.Ready(ctx); err != nil {
		return Component{"PostgreSQL", Fail, "does not answer: " + err.Error()}
	}
	took := time.Since(started)
	stat := m.db.Stat()
	detail := fmt.Sprintf("answers in %s; %d of %d connections in use", round(took), stat.AcquiredConns(), stat.MaxConns())
	if took > 200*time.Millisecond {
		return Component{"PostgreSQL", Warn, detail + " (slow)"}
	}
	return Component{"PostgreSQL", OK, detail}
}

func (m *Monitor) redisPart(ctx context.Context) Component {
	if m.redis == nil {
		return Component{"Redis", Off, "not used (REDIS_URL is empty); recent behaviour is read from PostgreSQL"}
	}
	ctx, cancel := context.WithTimeout(ctx, pingLimit)
	defer cancel()
	started := time.Now()
	if err := m.redis.Ping(ctx); err != nil {
		return Component{"Redis", Fail, "does not answer: " + err.Error() + "; fraud checks use the fallback action"}
	}
	return Component{"Redis", OK, "answers in " + round(time.Since(started))}
}

// outbox judges the backlog and, through it, Kafka: if events wait and nothing gets through, Kafka (or the relay) is the problem.
func (m *Monitor) outbox(ctx context.Context) (outboxPart, kafkaPart Component) {
	b, err := m.outboxBacklog(ctx)
	outboxPart = Component{Name: "Outbox"}
	switch {
	case err != nil:
		outboxPart.Status, outboxPart.Detail = Fail, "cannot read the outbox: "+err.Error()
	case b.count == 0:
		outboxPart.Status, outboxPart.Detail = OK, "empty: every event has been sent"
	default:
		outboxPart.Detail = fmt.Sprintf("%d events waiting, the oldest for %s", b.count, round(b.oldest))
		outboxPart.Status = outboxStatus(b.oldest, m.relay != nil)
		if outboxPart.Status == Off {
			outboxPart.Detail += " (not sent: KAFKA_BROKERS is empty)"
		}
	}

	kafkaPart = Component{Name: "Kafka"}
	if m.relay == nil {
		kafkaPart.Status, kafkaPart.Detail = Off, "not used (KAFKA_BROKERS is empty); events stay in the outbox"
		return outboxPart, kafkaPart
	}
	status := m.relay.Status()
	switch {
	case status.LastPublish.IsZero():
		kafkaPart.Detail = "nothing sent since the program started"
	default:
		kafkaPart.Detail = fmt.Sprintf("last event sent %s ago; %d sent, %d failed attempts since start",
			round(time.Since(status.LastPublish)), status.Published, status.Failures)
	}
	kafkaPart.Status = outboxPart.Status
	if kafkaPart.Status == Off {
		kafkaPart.Status = OK
	}
	if err != nil {
		kafkaPart.Status = Warn
	}
	return outboxPart, kafkaPart
}

// outboxStatus judges how long the oldest event has waited.
func outboxStatus(oldest time.Duration, relayRuns bool) string {
	switch {
	case !relayRuns:
		return Off
	case oldest > 2*time.Minute:
		return Fail
	case oldest > 30*time.Second:
		return Warn
	}
	return OK
}

func (m *Monitor) rulesPart() Component {
	info := m.rules.Info()
	if info.LoadedAt.IsZero() {
		return Component{"Fraud rules", Fail, "no rule set is loaded"}
	}
	detail := fmt.Sprintf("version %d in memory, loaded %s ago, confirmed by the database %s ago",
		info.Version, round(time.Since(info.LoadedAt)), round(time.Since(info.CheckedAt)))
	if m.settings.RulesReload > 0 && time.Since(info.CheckedAt) > 3*m.settings.RulesReload {
		return Component{"Fraud rules", Warn, detail + " (overdue: the timer reload is not running)"}
	}
	return Component{"Fraud rules", OK, detail}
}

func (m *Monitor) fraudPart() Component {
	checks, fallbacks := m.metrics.FallbackRate()
	if checks == 0 {
		return Component{"Fraud checks", OK, "no checks in the last 5 minutes"}
	}
	rate := float64(fallbacks) / float64(checks)
	detail := fmt.Sprintf("%d of %d checks in the last 5 minutes used the fallback action (%.1f%%)", fallbacks, checks, rate*100)
	return Component{"Fraud checks", fallbackStatus(checks, fallbacks), detail}
}

// fallbackStatus judges how many checks of the last minutes ran out of time or could not read recent behaviour.
func fallbackStatus(checks, fallbacks int64) string {
	if checks == 0 {
		return OK
	}
	rate := float64(fallbacks) / float64(checks)
	switch {
	case checks >= 20 && rate > 0.05:
		return Fail
	case fallbacks > 0 && rate > 0.01:
		return Warn
	}
	return OK
}

func (m *Monitor) driftPart() Component {
	last := m.ledger.LastDrift()
	switch {
	case last == nil:
		return Component{"Ledger check", Warn, "has not run yet since the program started"}
	case last.Err != nil:
		return Component{"Ledger check", Warn, fmt.Sprintf("failed %s ago: %v", round(time.Since(last.FinishedAt)), last.Err)}
	case len(last.Problems) > 0:
		return Component{"Ledger check", Fail, fmt.Sprintf("found %d problems %s ago, first: %s (%s)",
			len(last.Problems), round(time.Since(last.FinishedAt)), last.Problems[0].Check, last.Problems[0].Subject)}
	}
	detail := fmt.Sprintf("no problems; ran %s ago and took %s", round(time.Since(last.FinishedAt)), round(last.Duration))
	if m.settings.DriftCheck > 0 && time.Since(last.FinishedAt) > 3*m.settings.DriftCheck {
		return Component{"Ledger check", Warn, detail + " (overdue)"}
	}
	return Component{"Ledger check", OK, detail}
}

func (m *Monitor) holdsPart(ctx context.Context) Component {
	b, err := m.heldTransfers(ctx)
	switch {
	case err != nil:
		return Component{"Held transfers", Warn, "cannot read them: " + err.Error()}
	case b.count == 0:
		return Component{"Held transfers", OK, "none waiting for review"}
	}
	detail := fmt.Sprintf("%d waiting for review, the oldest for %s", b.count, round(b.oldest))
	if m.settings.HoldExpiry > 0 && b.oldest > m.settings.HoldExpiry+10*time.Minute {
		return Component{"Held transfers", Warn, detail + " (past the expiry: the expiry job is not running)"}
	}
	return Component{"Held transfers", OK, detail}
}

// round shortens a duration for reading.
func round(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		micro := d.Microseconds()
		if micro == 1 {
			return "1 microsecond"
		}
		return fmt.Sprintf("%d microseconds", micro)
	case d < time.Second:
		return d.Round(time.Millisecond).String()
	case d < time.Minute:
		return d.Round(100 * time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}
