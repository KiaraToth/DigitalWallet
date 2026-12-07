package fraud

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// notifyChannel is the PostgreSQL channel that carries "a rule changed".
const notifyChannel = "rules_changed"

const maxRetryDelay = 30 * time.Second

type loadedSet struct {
	set RuleSet
	at  time.Time
}

// Info says which rule set is in memory and how fresh it is.
type Info struct {
	Version   int64
	LoadedAt  time.Time // when this version was put in memory
	CheckedAt time.Time // when the database last confirmed it
}

// Load reads the active rules into memory.
func (r *Rules) Load(ctx context.Context) error {
	return r.reload(ctx, "start")
}

// Refresh reloads the rules whatever happened, in case a notification was missed.
func (r *Rules) Refresh(ctx context.Context) error {
	return r.reload(ctx, "timer")
}

// Active returns the rule set in memory, with no database query.
func (r *Rules) Active(ctx context.Context) (RuleSet, error) {
	if loaded := r.loaded.Load(); loaded != nil {
		return loaded.set, nil
	}
	if err := r.reload(ctx, "first_use"); err != nil {
		return RuleSet{}, err
	}
	return r.loaded.Load().set, nil
}

func (r *Rules) Info() Info {
	loaded := r.loaded.Load()
	if loaded == nil {
		return Info{}
	}
	return Info{Version: loaded.set.Version, LoadedAt: loaded.at, CheckedAt: time.Unix(0, r.checkedAt.Load())}
}

// reload reads the current rule set and puts it in memory.
func (r *Rules) reload(ctx context.Context, trigger string) error {
	r.reloading.Lock()
	defer r.reloading.Unlock()

	set, err := r.Current(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	// The same version is the same rules (inserts commit in ID order), so keep the set that is loaded and its load time.
	if old := r.loaded.Load(); old == nil || old.set.Version != set.Version {
		r.loaded.Store(&loadedSet{set: set, at: now})
	}
	r.checkedAt.Store(now.UnixNano())
	r.metrics.RulesLoaded(trigger, set.Version)

	if r.afterReload != nil {
		r.afterReload(trigger, set.Version)
	}
	return nil
}

// Listen reloads the rules whenever another connection changes one, until ctx ends.
func (r *Rules) Listen(ctx context.Context, logger *slog.Logger) {
	delay := r.retryDelay
	for ctx.Err() == nil {
		listened, err := r.listenOnce(ctx, logger)
		if ctx.Err() != nil {
			return
		}
		if listened {
			delay = r.retryDelay
		}
		logger.Warn("the rule change listener stopped; trying again", "error", err, "in", delay)

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, maxRetryDelay)
	}
}

func (r *Rules) listenOnce(ctx context.Context, logger *slog.Logger) (listened bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, r.db.Config().ConnConfig.Copy())
	if err != nil {
		return false, err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		conn.Close(closing)
	}()

	if _, err := conn.Exec(ctx, "LISTEN "+notifyChannel); err != nil {
		return false, err
	}
	if r.onListening != nil {
		r.onListening(conn.PgConn().PID())
	}
	if err := r.reload(ctx, "listen_start"); err != nil {
		logger.Error("reloading the rules failed", "trigger", "listen_start", "error", err)
	}

	for {
		if _, err := conn.WaitForNotification(ctx); err != nil {
			return true, err
		}
		if err := r.reload(ctx, "notify"); err != nil {
			logger.Error("reloading the rules failed", "trigger", "notify", "error", err)
		}
	}
}
