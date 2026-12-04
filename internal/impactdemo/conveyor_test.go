package impactdemo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Easlkad/conveyor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func queuePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; real Postgres integration test")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("showcase_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close(); _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); admin.Close() })
	return pool
}

func TestConveyorDurableAdmissionAndRestart(t *testing.T) {
	pool := queuePool(t)
	e := newEnv(t, envOpts{noWorker: true, queueSize: 1})
	q, err := NewConveyorQueue(context.Background(), pool, e.svc)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Durable = q
	target := Target{Key: Key{Owner: "Owner", Repo: "repo", Base: e.repo.base, Head: e.repo.head}}
	var wg sync.WaitGroup
	created := make(chan bool, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, new, err := e.svc.Submit(target)
			if err != nil {
				t.Error(err)
			}
			created <- new
		}()
	}
	wg.Wait()
	close(created)
	n := 0
	for new := range created {
		if new {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("created %d duplicate jobs", n)
	}
	second := target
	second.Head = sha('e')
	if _, _, err = q.Submit(second); err != nil {
		t.Fatal(err)
	}
	third := target
	third.Head = sha('f')
	if _, _, err = q.Submit(third); !errors.Is(err, ErrBusy) {
		t.Fatalf("capacity: %v", err)
	}
	// A fresh service has no memory of the original producer.
	fresh := &Service{Git: e.svc.Git, Impact: e.svc.Impact, Store: e.svc.Store, WorkDir: t.TempDir(), Remote: e.svc.Remote}
	restarted, err := NewConveyorQueue(context.Background(), pool, fresh)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Durable = restarted
	if j, ok := fresh.Job(target.ID()); !ok || j.State != StateQueued {
		t.Fatalf("lost queued job: %+v %v", j, ok)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); fresh.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = fresh.Store.Get(target.ID()); err == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if _, err = fresh.Store.Get(target.ID()); err != nil {
		t.Fatalf("restarted worker did not persist report: %v", err)
	}
	if _, new, err := fresh.Submit(target); err != nil || new {
		t.Fatalf("cache miss: %v %v", new, err)
	}
}

func TestConveyorTransientRetryAndPermanentRefusal(t *testing.T) {
	for _, mode := range []string{"fail", "report"} {
		t.Run(mode, func(t *testing.T) {
			pool := queuePool(t)
			limits := DefaultLimits
			if mode == "report" {
				limits.GoBytes = 1
			}
			e := newEnv(t, envOpts{noWorker: true, impact: mode, limits: &limits})
			q, err := NewConveyorQueue(context.Background(), pool, e.svc)
			if err != nil {
				t.Fatal(err)
			}
			e.svc.Durable = q
			target := Target{Key: Key{Owner: "Owner", Repo: "repo", Base: e.repo.base, Head: e.repo.head}}
			if _, _, err = e.svc.Submit(target); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); e.svc.Run(ctx) }()
			defer func() { cancel(); <-done }()
			var jobs []conveyor.Job
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				jobs, err = q.client.ListJobs(ctx, conveyor.JobFilter{Queue: "impact"})
				if err != nil {
					t.Fatal(err)
				}
				if len(jobs) == 1 && (jobs[0].State == conveyor.StateCompleted || jobs[0].State == conveyor.StateDiscarded) {
					break
				}
				time.Sleep(30 * time.Millisecond)
			}
			if len(jobs) != 1 {
				t.Fatalf("jobs: %+v", jobs)
			}
			if mode == "fail" {
				if jobs[0].State != conveyor.StateDiscarded || jobs[0].Attempt != 3 {
					t.Fatalf("retry budget: %+v", jobs[0])
				}
				es, err := q.client.JobErrors(ctx, jobs[0].ID)
				if err != nil || len(es) != 3 {
					t.Fatalf("error history: %+v %v", es, err)
				}
			} else {
				rec, err := e.svc.Store.Get(target.ID())
				if err != nil || rec.Error == "" || jobs[0].Attempt != 1 {
					t.Fatalf("permanent refusal retried or not cached: %+v %v %+v", rec, err, jobs[0])
				}
			}
		})
	}
}
