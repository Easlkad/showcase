package queuedemo

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Easlkad/conveyor"
	"github.com/Easlkad/showcase/internal/theme"
	"github.com/Easlkad/showcase/internal/workerstate"
	"github.com/jackc/pgx/v5"
)

//go:embed dashboard.html static
var pages embed.FS

type Monitor interface {
	Stats(context.Context) ([]conveyor.QueueStat, error)
	ListJobs(context.Context, conveyor.JobFilter) ([]conveyor.Job, error)
	GetJob(context.Context, int64) (*conveyor.Job, error)
	JobErrors(context.Context, int64) ([]conveyor.JobError, error)
}
type Controller interface {
	Kill() error
	Status() (bool, int, int)
}
type WebConfig struct {
	Presence func(context.Context) (map[string]workerstate.Presence, error)
}
type counter struct {
	Name  string
	Count int64
}
type workerView struct {
	Name, Queue, State string
	JobID              int64
	Generation         int
	ReturnedAt         time.Time
	Interrupted        bool
}
type jobView struct {
	conveyor.Job
	Status, Duration string
}
type event struct {
	Name string
	At   time.Time
}
type crashRecord struct {
	JobID                         int64
	Attempt, Generation           int
	StartedAt, CrashedAt, LeaseAt time.Time
}
type view struct {
	Counters          []counter
	Workers           []workerView
	Jobs              []jobView
	Job               *conveyor.Job
	Errors            []conveyor.JobError
	Timeline          []event
	Kills, Cooldown   int
	Token, RefreshURL string
	CrashID           int64
	CanKill           bool
}

func displayState(state conveyor.State) string {
	switch state {
	case conveyor.StateAvailable, conveyor.StateScheduled:
		return "queued"
	case conveyor.StateRetryable:
		return "retrying"
	case conveyor.StateCancelled, conveyor.StateDiscarded:
		return "failed"
	default:
		return string(state)
	}
}
func counters(stats []conveyor.QueueStat) []counter {
	totals := map[string]int64{}
	for _, s := range stats {
		totals[displayState(s.State)] += s.Count
	}
	out := make([]counter, 0, 5)
	for _, name := range []string{"queued", "running", "retrying", "completed", "failed"} {
		out = append(out, counter{name, totals[name]})
	}
	return out
}
func duration(j conveyor.Job, now time.Time) string {
	if j.StartedAt == nil {
		return "—"
	}
	end := now
	if j.FinishedAt != nil {
		end = *j.FinishedAt
	}
	return fmt.Sprintf("%.1fs", max(0, end.Sub(*j.StartedAt).Seconds()))
}
func timeline(c crashRecord, j *conveyor.Job, history []conveyor.JobError, now time.Time) []event {
	steps := []event{{Name: "started", At: c.StartedAt}, {Name: "worker crashed", At: c.CrashedAt}, {Name: "lease expired"}, {Name: "rescued"}, {Name: "retry"}, {Name: "completed"}}
	if !c.LeaseAt.IsZero() && !now.Before(c.LeaseAt) {
		steps[2].At = c.LeaseAt
	}
	for _, e := range history {
		if e.Attempt == c.Attempt && strings.Contains(e.Error, "lease expired") {
			steps[3].At = e.OccurredAt
			break
		}
	}
	if j != nil && j.Attempt > c.Attempt && j.StartedAt != nil {
		steps[4].At = *j.StartedAt
	}
	if j != nil && j.State == conveyor.StateCompleted && j.FinishedAt != nil {
		steps[5].At = *j.FinishedAt
	}
	return steps
}

// Handler mounts monitoring plus one bounded mutation of the owned demo child.
func Handler(client Monitor, worker Controller, token string, configs ...WebConfig) (http.Handler, error) {
	var cfg WebConfig
	if len(configs) > 0 {
		cfg = configs[0]
	}
	t, err := template.New("dashboard.html").Funcs(template.FuncMap{
		"clock": func(t time.Time) string { return t.UTC().Format("15:04:05.000") },
		"stamp": func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) },
		"state": displayState,
	}).ParseFS(pages, "dashboard.html")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	var crashMu sync.Mutex
	var crash crashRecord
	mux.Handle("GET /static/queue.css", theme.CacheFor(time.Hour, http.FileServerFS(pages)))
	mux.Handle("GET /static/", http.StripPrefix("/static/", theme.Static()))
	render := func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		now := time.Now().UTC()
		v := view{Token: token, RefreshURL: "/live"}
		crashMu.Lock()
		c := crash
		crashMu.Unlock()
		v.CrashID = c.JobID
		alive, kills, cooldown := worker.Status()
		v.Kills, v.Cooldown = kills, cooldown
		stats, err := client.Stats(ctx)
		if err != nil {
			http.Error(w, "Queue temporarily unavailable", 503)
			return
		}
		v.Counters = counters(stats)
		jobs, err := client.ListJobs(ctx, conveyor.JobFilter{Limit: 15})
		if err != nil {
			http.Error(w, "Queue temporarily unavailable", 503)
			return
		}
		for i, j := range jobs {
			if i >= 15 {
				break
			}
			v.Jobs = append(v.Jobs, jobView{j, displayState(j.State), duration(j, now)})
		}
		presence := map[string]workerstate.Presence{}
		if cfg.Presence != nil {
			presence, err = cfg.Presence(ctx)
			if err != nil {
				http.Error(w, "Worker telemetry unavailable", 503)
				return
			}
		}
		for _, spec := range []struct{ name, queue string }{{"demo-1", "demo"}, {"impact-1", "impact"}} {
			wv := workerView{Name: spec.name, Queue: spec.queue, State: "restarting"}
			if p, ok := presence[spec.name]; ok {
				wv.State = p.State
			}
			if spec.queue == "demo" {
				wv.State = "restarting"
				if alive {
					wv.State = "running"
				}
				if provider, ok := worker.(interface{ Snapshot() WorkerSnapshot }); ok {
					s := provider.Snapshot()
					wv.State, wv.Generation = s.State, s.Generation
					if wv.State == "running" && cfg.Presence != nil {
						p, ok := presence[spec.name]
						if !ok || p.SeenAt.Before(s.StartedAt) || p.State != "running" {
							wv.State = "restarting"
						}
					}
					if c.JobID != 0 && s.Generation > c.Generation {
						wv.ReturnedAt = s.StartedAt
					}
				}
			}
			active, err := client.ListJobs(ctx, conveyor.JobFilter{Queue: spec.queue, State: conveyor.StateRunning, Limit: 1})
			if err != nil {
				http.Error(w, "Queue temporarily unavailable", 503)
				return
			}
			if len(active) > 0 {
				wv.JobID = active[0].ID
				wv.Interrupted = wv.State != "running"
				if p, ok := presence[spec.name]; ok && active[0].StartedAt != nil && active[0].StartedAt.Before(p.StartedAt) {
					wv.Interrupted = true
				}
				if spec.queue == "demo" && wv.State == "running" && !wv.Interrupted && cooldown == 0 {
					v.CanKill = true
				}
			}
			v.Workers = append(v.Workers, wv)
		}
		if raw := r.PathValue("id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				http.NotFound(w, r)
				return
			}
			v.RefreshURL = fmt.Sprintf("/jobs/%d/live", id)
			v.Job, err = client.GetJob(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "Queue temporarily unavailable", 503)
				return
			}
			v.Errors, err = client.JobErrors(ctx, id)
			if err != nil {
				http.Error(w, "History temporarily unavailable", 503)
				return
			}
			if v.Job.Queue != "demo" {
				for i := range v.Errors {
					v.Errors[i].Error = "Analysis attempt failed; transient failures are retried automatically."
				}
			}
		}
		if c.JobID != 0 {
			last, err := client.GetJob(ctx, c.JobID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, "Crash history temporarily unavailable", 503)
				return
			}
			var history []conveyor.JobError
			if err == nil {
				history, err = client.JobErrors(ctx, c.JobID)
				if err != nil {
					http.Error(w, "Crash history temporarily unavailable", 503)
					return
				}
			}
			v.Timeline = timeline(c, last, history, now)
		}
		var out bytes.Buffer
		name := "dashboard.html"
		if r.URL.Path == "/live" || strings.HasSuffix(r.URL.Path, "/live") {
			name = "live"
		}
		if err = t.ExecuteTemplate(&out, name, v); err != nil {
			http.Error(w, "Unable to render dashboard", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(out.Bytes())
	}
	mux.HandleFunc("GET /{$}", render)
	mux.HandleFunc("GET /live", render)
	mux.HandleFunc("GET /jobs/{id}", render)
	mux.HandleFunc("GET /jobs/{id}/live", render)
	mux.HandleFunc("POST /kill", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.ParseForm() != nil || token == "" || r.PostForm.Get("token") != token {
			http.Error(w, "Invalid form", 403)
			return
		}
		_, _, cooldown := worker.Status()
		if cooldown > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(cooldown))
			http.Error(w, "Wait between crashes", 429)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		jobs, err := client.ListJobs(ctx, conveyor.JobFilter{Queue: "demo", State: conveyor.StateRunning, Limit: 1})
		if err != nil {
			http.Error(w, "Queue temporarily unavailable", 503)
			return
		}
		if len(jobs) == 0 {
			http.Error(w, "No demo job is running yet. Try again in a few seconds.", 409)
			return
		}
		j := jobs[0]
		if cfg.Presence != nil {
			presence, err := cfg.Presence(ctx)
			if err != nil {
				http.Error(w, "Worker telemetry unavailable", 503)
				return
			}
			p, ok := presence["demo-1"]
			if !ok || p.State != "running" || j.StartedAt == nil || j.StartedAt.Before(p.StartedAt) {
				http.Error(w, "Waiting for a job on the restarted worker", 409)
				return
			}
		}
		c := crashRecord{JobID: j.ID, Attempt: j.Attempt}
		if j.StartedAt != nil {
			c.StartedAt = *j.StartedAt
		}
		if j.LeaseExpiresAt != nil {
			c.LeaseAt = *j.LeaseExpiresAt
		}
		if provider, ok := worker.(interface{ Snapshot() WorkerSnapshot }); ok {
			c.Generation = provider.Snapshot().Generation
		}
		if err = worker.Kill(); err != nil {
			if errors.Is(err, ErrCooldown) {
				w.Header().Set("Retry-After", "30")
				http.Error(w, "Wait 30 seconds between crashes", 429)
			} else {
				http.Error(w, "Worker is restarting; try again shortly", 503)
			}
			return
		}
		c.CrashedAt = time.Now().UTC()
		if provider, ok := worker.(interface{ Snapshot() WorkerSnapshot }); ok {
			c.CrashedAt = provider.Snapshot().CrashedAt
		}
		// Capture the last committed heartbeat after killing, not the earlier poll.
		if current, err := client.GetJob(ctx, j.ID); err == nil && current.LeaseExpiresAt != nil {
			c.LeaseAt = *current.LeaseExpiresAt
		}
		crashMu.Lock()
		crash = c
		crashMu.Unlock()
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if _, err := client.Stats(ctx); err != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.Write([]byte("ok\n"))
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		protected.ServeHTTP(w, r)
	}), nil
}
