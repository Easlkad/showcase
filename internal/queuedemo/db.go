package queuedemo

import (
	"context"
	"github.com/Easlkad/conveyor"
	"github.com/Easlkad/showcase/internal/workerstate"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 8
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err == nil {
		err = conveyor.Migrate(ctx, pool)
	}
	if err == nil {
		err = workerstate.Ensure(ctx, pool)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func DemoConfig() conveyor.Config {
	return conveyor.Config{Queues: map[string]int{"demo": 1},
		LeaseDuration: 6 * time.Second, HeartbeatInterval: time.Second,
		RescueInterval: 500 * time.Millisecond, ShutdownTimeout: 8 * time.Second,
		RetryBase: time.Second, RetryMax: 3 * time.Second}
}

type Args struct {
	Slot  int64
	Retry bool
}

func (Args) Kind() string { return "showcase.demo" }
