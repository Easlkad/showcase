package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Easlkad/conveyor"
	"github.com/Easlkad/showcase/internal/health"
	"github.com/Easlkad/showcase/internal/netcheck"
	"github.com/Easlkad/showcase/internal/queuedemo"
	"github.com/Easlkad/showcase/internal/workerstate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	worker := flag.Bool("worker", false, "run the supervised demo worker")
	probe := flag.Bool("healthcheck", false, "probe local HTTP health")
	netcheckFlag := flag.Bool("netcheck", false, "check network isolation")
	flag.Parse()
	if *probe {
		os.Exit(health.Probe(":8080", os.Stderr))
	}
	if *netcheckFlag {
		os.Exit(netcheck.Run(os.Stdout, flag.Args()))
	}
	if err := run(*worker); err != nil {
		slog.Error("conveyor demo stopped", "err", err)
		os.Exit(1)
	}
}

func run(worker bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	pool, err := queuedemo.Open(connectCtx, os.Getenv("DATABASE_URL"))
	cancel()
	if err != nil {
		return err
	}
	defer pool.Close()
	var workers conveyor.Workers
	if worker {
		if err = conveyor.Register(&workers, func(ctx context.Context, j *conveyor.TypedJob[queuedemo.Args]) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(4 * time.Second):
			}
			if j.Args.Retry && j.Attempt == 1 {
				return errors.New("intentional first-attempt demo failure")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	client, err := conveyor.NewClient(pool, &workers, queuedemo.DemoConfig())
	if err != nil {
		return err
	}
	if worker {
		return workerstate.Run(ctx, pool, "demo-1", client.Run)
	}
	var supervisor queuedemo.Supervisor
	errc := make(chan error, 2)
	var background sync.WaitGroup
	background.Add(2)
	defer func() { stop(); background.Wait() }()
	go func() { defer background.Done(); errc <- supervisor.Run(ctx) }()
	go func() { defer background.Done(); produce(ctx, pool, client) }()
	var token [32]byte
	if _, err = rand.Read(token[:]); err != nil {
		return err
	}
	handler, err := queuedemo.Handler(client, &supervisor, hex.EncodeToString(token[:]), queuedemo.WebConfig{Presence: func(ctx context.Context) (map[string]workerstate.Presence, error) { return workerstate.List(ctx, pool) }})
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: ":8080", Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err = <-errc:
		stop()
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func produce(ctx context.Context, pool *pgxpool.Pool, client *conveyor.Client) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		op, cancel := context.WithTimeout(ctx, 3*time.Second)
		tx, err := pool.Begin(op)
		if err == nil {
			_, err = tx.Exec(op, `SELECT pg_advisory_xact_lock(72493202)`)
			var pending int
			var slot int64
			if err == nil {
				err = tx.QueryRow(op, `SELECT count(*),floor(extract(epoch from now())/5)::bigint FROM conveyor_jobs WHERE queue='demo' AND state IN ('available','running','retryable','scheduled')`).Scan(&pending, &slot)
			}
			if err == nil && pending < 8 {
				_, err = client.EnqueueTx(op, tx, queuedemo.Args{Slot: slot, Retry: slot%5 == 0}, conveyor.EnqueueOptions{Queue: "demo", MaxAttempts: 5, UniqueKey: fmt.Sprint(slot)})
			}
			if err == nil {
				_, err = tx.Exec(op, `DELETE FROM conveyor_jobs WHERE id IN (SELECT id FROM conveyor_jobs WHERE state IN ('completed','discarded','cancelled') AND finished_at < now()-interval '10 minutes' AND id NOT IN (SELECT id FROM conveyor_jobs ORDER BY id DESC LIMIT 500) LIMIT 100)`)
			}
			if err == nil {
				err = tx.Commit(op)
			} else {
				_ = tx.Rollback(context.Background())
			}
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("demo producer", "err", err)
		}
	}
}
