package health

import (
	"testing"
	"time"
)

func TestOutboxStatus(t *testing.T) {
	for _, c := range []struct {
		oldest time.Duration
		relay  bool
		want   string
	}{
		{0, true, OK},
		{10 * time.Second, true, OK},
		{45 * time.Second, true, Warn},
		{3 * time.Minute, true, Fail},
		{3 * time.Hour, false, Off},
	} {
		if got := outboxStatus(c.oldest, c.relay); got != c.want {
			t.Errorf("outboxStatus(%s, relay=%v) = %s, want %s", c.oldest, c.relay, got, c.want)
		}
	}
}

func TestFallbackStatus(t *testing.T) {
	for _, c := range []struct {
		checks, fallbacks int64
		want              string
	}{
		{0, 0, OK},
		{1000, 0, OK},
		{1000, 5, OK},    // 0.5 %
		{1000, 20, Warn}, // 2 %
		{1000, 100, Fail},
		{4, 4, Warn}, // too few checks to call it a failure
	} {
		if got := fallbackStatus(c.checks, c.fallbacks); got != c.want {
			t.Errorf("fallbackStatus(%d, %d) = %s, want %s", c.checks, c.fallbacks, got, c.want)
		}
	}
}
