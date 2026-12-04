package impactdemo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Easlkad/conveyor"
	"github.com/Easlkad/showcase/internal/workerstate"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type analysisArgs struct{ Target Target }

func (analysisArgs) Kind() string { return "impact.analysis" }

// ConveyorQueue uses one analysis worker, bounded durable admission and
// permanent deduplication keys. Reports remain in the bounded file cache.
type ConveyorQueue struct {
	pool   *pgxpool.Pool
	client *conveyor.Client
	svc    *Service
}

func NewConveyorQueue(ctx context.Context, pool *pgxpool.Pool, svc *Service) (*ConveyorQueue, error) {
	svc.init()
	q := &ConveyorQueue{pool: pool, svc: svc}
	if err := conveyor.Migrate(ctx, pool); err != nil {
		return nil, err
	}
	if err := workerstate.Ensure(ctx, pool); err != nil {
		return nil, err
	}
	var workers conveyor.Workers
	if err := conveyor.Register(&workers, q.perform); err != nil {
		return nil, err
	}
	c, err := conveyor.NewClient(pool, &workers, conveyor.Config{
		Queues: map[string]int{"impact": 1}, Logger: svc.Logger,
		LeaseDuration: 15 * time.Second, HeartbeatInterval: 3 * time.Second,
		ShutdownTimeout: 75 * time.Second, RetryBase: time.Second, RetryMax: 10 * time.Second,
	})
	q.client = c
	return q, err
}

func (q *ConveyorQueue) Submit(t Target) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := t.ID()
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(context.Background())
	// All producers share this lock: queue capacity and deduplication are atomic.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(72493201)`); err != nil {
		return "", false, err
	}
	var oldID int64
	var state string
	err = tx.QueryRow(ctx, `SELECT id,state FROM conveyor_jobs WHERE kind='impact.analysis' AND queue='impact' AND unique_key=$1`, id).Scan(&oldID, &state)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if err == nil {
		if state != "completed" && state != "discarded" && state != "cancelled" {
			return id, false, tx.Commit(ctx)
		}
		// A failed job may be resubmitted; an evicted cached result recomputed.
		if _, err = tx.Exec(ctx, `DELETE FROM conveyor_jobs WHERE id=$1`, oldID); err != nil {
			return "", false, err
		}
	}
	var pending int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM conveyor_jobs WHERE queue='impact' AND state IN ('available','scheduled','retryable','running')`).Scan(&pending); err != nil {
		return "", false, err
	}
	if pending >= q.svc.QueueSize+1 {
		return "", false, ErrBusy
	}
	if _, err = q.client.EnqueueTx(ctx, tx, analysisArgs{t}, conveyor.EnqueueOptions{Queue: "impact", UniqueKey: id, MaxAttempts: 3}); err != nil {
		return "", false, err
	}
	err = tx.Commit(ctx)
	return id, err == nil, err
}

func (q *ConveyorQueue) Job(id string) (Job, bool) {
	if !idRE.MatchString(id) {
		return Job{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var jobID int64
	if err := q.pool.QueryRow(ctx, `SELECT id FROM conveyor_jobs WHERE kind='impact.analysis' AND queue='impact' AND unique_key=$1`, id).Scan(&jobID); err != nil {
		return Job{}, false
	}
	j, err := q.client.GetJob(ctx, jobID)
	if err != nil {
		return Job{}, false
	}
	var args analysisArgs
	if json.Unmarshal(j.Args, &args) != nil {
		return Job{}, false
	}
	out := Job{ID: id, Target: args.Target, State: StateQueued}
	switch j.State {
	case conveyor.StateCompleted:
		return Job{}, false
	case conveyor.StateCancelled, conveyor.StateDiscarded:
		out.State, out.Error = StateFailed, internalError
	case conveyor.StateRunning:
		out.State = StateFetching
		q.svc.mu.Lock()
		if local := q.svc.jobs[id]; local != nil {
			out.State = local.State
		}
		q.svc.mu.Unlock()
	default:
		_ = q.pool.QueryRow(ctx, `SELECT count(*) FROM conveyor_jobs WHERE queue='impact' AND state IN ('available','retryable','scheduled') AND id<$1`, j.ID).Scan(&out.Position)
	}
	return out, true
}

func (q *ConveyorQueue) Run(ctx context.Context) {
	if err := workerstate.Run(ctx, q.pool, "impact-1", q.client.Run); err != nil {
		q.svc.Logger.Error("analysis queue stopped", "err", err)
	}
}

func (q *ConveyorQueue) perform(ctx context.Context, job *conveyor.TypedJob[analysisArgs]) error {
	s := q.svc
	t := job.Args.Target
	if _, err := s.Store.Get(t.ID()); err == nil {
		return nil
	}
	// Attempts have separate directories, including after lease loss.
	j := &Job{ID: t.ID(), Target: t, State: StateFetching}
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.jobs[j.ID] == j {
			delete(s.jobs, j.ID)
		}
		s.mu.Unlock()
	}()
	workID := fmt.Sprintf("%s-%d-%d", j.ID, job.ID, job.Attempt)
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	report, err := s.analyzeAt(ctx, j, filepath.Join(s.WorkDir, workID))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	rec := &Record{ID: j.ID, Target: t, Created: time.Now().UTC(), Report: report}
	var perm permanent
	if errors.As(err, &perm) {
		rec.Error = visitorMessage(err)
		rec.Report = nil
	} else if err != nil {
		return err
	}
	return s.Store.Put(rec)
}

// Client exposes durable monitoring APIs.
func (q *ConveyorQueue) Client() *conveyor.Client { return q.client }
