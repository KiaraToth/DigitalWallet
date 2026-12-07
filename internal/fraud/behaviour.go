package fraud

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Recent is what a sender did in one window: how many sends were posted and their total in the sender's own currency (the wallet's smallest unit).
type Recent struct {
	Count int64
	Sum   int64
}

// Behaviour is where the fraud check reads a sender's recent sends from, and where posted sends are recorded for the next check.
type Behaviour interface {
	// Recent returns, for each window in seconds, what the account posted in it.
	Recent(ctx context.Context, account string, windows []int) (map[int]Recent, error)
	// Add records a posted send.
	Add(ctx context.Context, account, transferID string, amount int64, postedAt time.Time) error
}

// ErrNotReady means the behaviour store cannot answer yet, for example Redis after it lost its data and while it is filled again from PostgreSQL.
var ErrNotReady = errors.New("the recent behaviour is not available yet")

// errBehaviour marks a failure to read recent behaviour.
var errBehaviour = errors.New("reading recent behaviour failed")

type postgresBehaviour struct {
	db *pgxpool.Pool
}

// NewPostgresBehaviour reads recent behaviour from the transfers table.
func NewPostgresBehaviour(db *pgxpool.Pool) Behaviour {
	return postgresBehaviour{db: db}
}

func (p postgresBehaviour) Recent(ctx context.Context, account string, windows []int) (map[int]Recent, error) {
	rows, _ := p.db.Query(ctx,
		`SELECT w, count(t.id), coalesce(sum(t.amount), 0)::bigint
		FROM unnest($2::int[]) AS w
		LEFT JOIN transfers t ON t.from_account = $1 AND t.kind = 'transfer' AND t.status = 'posted'
			AND t.posted_at > now() - make_interval(secs => w)
		GROUP BY w`,
		account, windows)
	type row struct {
		Window int
		Recent
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return nil, err
	}
	recent := make(map[int]Recent, len(found))
	for _, r := range found {
		recent[r.Window] = r.Recent
	}
	return recent, nil
}

// Add does nothing: the posted send is already in the transfers table.
func (postgresBehaviour) Add(context.Context, string, string, int64, time.Time) error {
	return nil
}
