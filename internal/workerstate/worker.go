// Package workerstate reports the presence of showcase's two dedicated workers.
package workerstate

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

func Ensure(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS showcase_worker_pulses (name text PRIMARY KEY, state text NOT NULL, seen_at timestamptz NOT NULL)`)
	if err == nil {
		_, err = pool.Exec(ctx, `ALTER TABLE showcase_worker_pulses ADD COLUMN IF NOT EXISTS started_at timestamptz NOT NULL DEFAULT clock_timestamp()`)
	}
	return err
}

type Presence struct {
	Name, State string
	SeenAt      time.Time
	StartedAt   time.Time
}

func List(ctx context.Context, pool *pgxpool.Pool) (map[string]Presence, error) {
	rows, err := pool.Query(ctx, `SELECT name,state,seen_at,started_at FROM showcase_worker_pulses`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Presence{}
	for rows.Next() {
		var p Presence
		if err = rows.Scan(&p.Name, &p.State, &p.SeenAt, &p.StartedAt); err != nil {
			return nil, err
		}
		if p.State == "running" && time.Since(p.SeenAt) > 6*time.Second {
			p.State = "crashed"
		}
		out[p.Name] = p
	}
	return out, rows.Err()
}

// Run keeps presence fresh throughout graceful drain, then marks restarting.
func Run(ctx context.Context, pool *pgxpool.Pool, name string, run func(context.Context) error) error {
	pulseCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	startedAt := time.Now().UTC()
	update := func(state string) {
		op, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = pool.Exec(op, `INSERT INTO showcase_worker_pulses(name,state,seen_at,started_at) VALUES($1,$2,clock_timestamp(),$3) ON CONFLICT(name) DO UPDATE SET state=EXCLUDED.state,seen_at=EXCLUDED.seen_at,started_at=EXCLUDED.started_at`, name, state, startedAt)
	}
	update("running")
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pulseCtx.Done():
				return
			case <-ticker.C:
				update("running")
			}
		}
	}()
	err := run(ctx)
	stop()
	<-done
	update("restarting")
	return err
}
