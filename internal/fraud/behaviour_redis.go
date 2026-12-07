package fraud

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// Redis keeps one sorted set per account, `behaviour:{account}`.
const (
	redisKeyPrefix = "behaviour:"
	redisMarkerKey = "behaviour:ready"

	// Sets are cut to the longest window a rule may use, and expire a little after it, so an account that stops sending leaves nothing behind.
	redisKeepFor   = maxWindowSeconds * time.Second
	redisExpireIn  = redisKeepFor + time.Hour
	redisBatchSize = 1000
	redisAddLimit  = 2 * time.Second
)

// The script cuts old members, then answers for each window with the count and the sum.
var recentScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 0 then
	return redis.error_reply('COLD')
end
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', '(' .. ARGV[2])
local now = tonumber(ARGV[1])
local out = {}
for i = 3, #ARGV do
	local members = redis.call('ZRANGEBYSCORE', KEYS[1], '(' .. (now - tonumber(ARGV[i])), '+inf')
	local hi, lo = 0, 0
	for _, member in ipairs(members) do
		local amount = tonumber(string.match(member, ':(%d+)$'))
		hi = hi + math.floor(amount / 1000000000)
		lo = lo + amount % 1000000000
	end
	out[#out + 1] = #members
	out[#out + 1] = hi
	out[#out + 1] = lo
end
return out
`)

// RedisBehaviour reads recent behaviour from Redis, as the architecture plan describes.
type RedisBehaviour struct {
	client *redis.Client
	db     *pgxpool.Pool
	logger *slog.Logger

	rebuilding atomic.Bool
}

func NewRedisBehaviour(client *redis.Client, db *pgxpool.Pool, logger *slog.Logger) *RedisBehaviour {
	return &RedisBehaviour{client: client, db: db, logger: logger}
}

func redisKey(account string) string { return redisKeyPrefix + account }

// Prepare fills Redis from PostgreSQL if it does not hold the marker, and waits for it.
func (b *RedisBehaviour) Prepare(ctx context.Context) error {
	exists, err := b.client.Exists(ctx, redisMarkerKey).Result()
	if err != nil {
		return fmt.Errorf("asking Redis for its state: %w", err)
	}
	if exists == 1 {
		return nil
	}
	return b.rebuild(ctx)
}

func (b *RedisBehaviour) Recent(ctx context.Context, account string, windows []int) (map[int]Recent, error) {
	recent := make(map[int]Recent, len(windows))
	if len(windows) == 0 {
		return recent, nil
	}

	now := time.Now().UnixMilli()
	args := []any{now, now - redisKeep()}
	for _, window := range windows {
		args = append(args, int64(window)*1000)
	}
	answer, err := recentScript.Run(ctx, b.client, []string{redisKey(account), redisMarkerKey}, args...).Int64Slice()
	if err != nil {
		if strings.Contains(err.Error(), "COLD") {
			b.rebuildInBackground()
			return nil, ErrNotReady
		}
		return nil, err
	}
	if len(answer) != 3*len(windows) {
		return nil, fmt.Errorf("Redis answered %d numbers for %d windows", len(answer), len(windows))
	}
	for i, window := range windows {
		hi, lo := answer[3*i+1], answer[3*i+2]
		recent[window] = Recent{Count: answer[3*i], Sum: addCapped(hi, 1_000_000_000, lo)}
	}
	return recent, nil
}

func (b *RedisBehaviour) Add(ctx context.Context, account, transferID string, amount int64, postedAt time.Time) error {
	key := redisKey(account)
	pipe := b.client.Pipeline()
	pipe.ZAdd(ctx, key, redis.Z{Score: float64(postedAt.UnixMilli()), Member: member(transferID, amount)})
	pipe.ZRemRangeByScore(ctx, key, "-inf", "("+strconv.FormatInt(time.Now().UnixMilli()-redisKeep(), 10))
	pipe.Expire(ctx, key, redisExpireIn)
	_, err := pipe.Exec(ctx)
	return err
}

func member(transferID string, amount int64) string {
	return transferID + ":" + strconv.FormatInt(amount, 10)
}

func redisKeep() int64 { return redisKeepFor.Milliseconds() }

// addCapped returns hi*scale + lo, or the largest int64 if that does not fit.
func addCapped(hi, scale, lo int64) int64 {
	if hi > (math.MaxInt64-lo)/scale {
		return math.MaxInt64
	}
	return hi*scale + lo
}

// rebuildInBackground fills Redis again after it lost its data.
func (b *RedisBehaviour) rebuildInBackground() {
	if !b.rebuilding.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer b.rebuilding.Store(false)
		b.logger.Warn("Redis has lost its recent behaviour; filling it again from PostgreSQL")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := b.rebuild(ctx); err != nil {
			b.logger.Error("filling Redis from PostgreSQL failed", "error", err)
			return
		}
		b.logger.Info("Redis is filled again")
	}()
}

// rebuild adds every send posted within the longest window, then sets the marker.
func (b *RedisBehaviour) rebuild(ctx context.Context) error {
	rows, err := b.db.Query(ctx,
		`SELECT from_account::text, id::text, amount, posted_at FROM transfers
		WHERE kind = 'transfer' AND status = 'posted' AND posted_at > now() - make_interval(secs => $1)`,
		maxWindowSeconds)
	if err != nil {
		return err
	}
	defer rows.Close()

	pipe := b.client.Pipeline()
	queued, total := 0, 0
	flush := func() error {
		if queued == 0 {
			return nil
		}
		_, err := pipe.Exec(ctx)
		queued = 0
		return err
	}
	touched := map[string]bool{}
	for rows.Next() {
		var account, id string
		var amount int64
		var postedAt time.Time
		if err := rows.Scan(&account, &id, &amount, &postedAt); err != nil {
			return err
		}
		pipe.ZAdd(ctx, redisKey(account), redis.Z{Score: float64(postedAt.UnixMilli()), Member: member(id, amount)})
		if !touched[account] {
			touched[account] = true
			pipe.Expire(ctx, redisKey(account), redisExpireIn)
			queued++
		}
		queued++
		total++
		if queued >= redisBatchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}

	if err := b.client.Set(ctx, redisMarkerKey, time.Now().UTC().Format(time.RFC3339), 0).Err(); err != nil {
		return err
	}
	b.logger.Info("Redis filled from PostgreSQL", "sends", total, "accounts", len(touched))
	return nil
}

// Ping asks Redis whether it answers; the health report uses it.
func (b *RedisBehaviour) Ping(ctx context.Context) error {
	return b.client.Ping(ctx).Err()
}
