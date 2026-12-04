package queuedemo

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Easlkad/conveyor"
)

type fakeMonitor struct{}

func (fakeMonitor) Stats(context.Context) ([]conveyor.QueueStat, error) {
	return []conveyor.QueueStat{{Queue: "demo", State: conveyor.StateRunning, Count: 1}}, nil
}

func TestTimelineUsesOriginalAttemptAndDurableRescue(t *testing.T) {
	start := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	crash := crashRecord{JobID: 7, Attempt: 1, StartedAt: start, CrashedAt: start.Add(time.Second), LeaseAt: start.Add(6 * time.Second)}
	retry := start.Add(7 * time.Second)
	finish := start.Add(11 * time.Second)
	j := &conveyor.Job{ID: 7, Attempt: 2, State: conveyor.StateCompleted, StartedAt: &retry, FinishedAt: &finish}
	history := []conveyor.JobError{{Attempt: 1, Error: "worker lease expired", OccurredAt: start.Add(6500 * time.Millisecond)}}
	before := timeline(crash, j, nil, start.Add(2*time.Second))
	if !before[2].At.IsZero() || !before[3].At.IsZero() {
		t.Fatal("future lease/rescue shown as completed")
	}
	steps := timeline(crash, j, history, finish)
	want := []time.Time{start, crash.CrashedAt, crash.LeaseAt, history[0].OccurredAt, retry, finish}
	for i, at := range want {
		if !steps[i].At.Equal(at) {
			t.Fatalf("%s time = %v, want %v", steps[i].Name, steps[i].At, at)
		}
	}
}

type manyJobs struct{ fakeMonitor }

func (manyJobs) ListJobs(_ context.Context, f conveyor.JobFilter) ([]conveyor.Job, error) {
	if f.State == conveyor.StateRunning {
		return nil, nil
	}
	if f.Limit != 15 {
		panic("recent job query is not bounded to fifteen")
	}
	jobs := make([]conveyor.Job, 20)
	for i := range jobs {
		jobs[i] = conveyor.Job{ID: int64(i + 1), State: conveyor.StateCompleted, Queue: "demo", Attempt: 2, MaxAttempts: 5}
	}
	return jobs, nil
}

func TestLiveFragmentAndSharedAssets(t *testing.T) {
	h, err := Handler(manyJobs{}, &fakeController{}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/live", "/jobs/1/live", "/static/style.css", "/static/demo.css", "/static/queue.css", "/static/htmx.min.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if path == "/" {
			for _, want := range []string{`class="button"`, `hx-trigger="every 2s"`, `<noscript><meta http-equiv="refresh" content="2">`, `/static/demo.css`} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %s", want)
				}
			}
		}
		if path == "/live" {
			if strings.Contains(body, "<!doctype") || strings.Count(body, "<tr>") != 16 {
				t.Fatalf("invalid bounded live fragment: %s", body)
			}
		}
		if path == "/jobs/1/live" && !strings.Contains(body, `hx-get="/jobs/1/live"`) {
			t.Error("detail page lost during polling")
		}
	}
}

func TestQueueCountersGroupEveryState(t *testing.T) {
	stats := []conveyor.QueueStat{{State: conveyor.StateAvailable, Count: 2}, {State: conveyor.StateScheduled, Count: 3}, {State: conveyor.StateRunning, Count: 1}, {State: conveyor.StateRetryable, Count: 4}, {State: conveyor.StateCompleted, Count: 9}, {State: conveyor.StateDiscarded, Count: 2}, {State: conveyor.StateCancelled, Count: 1}}
	got := counters(stats)
	want := []int64{5, 1, 4, 9, 3}
	for i, n := range want {
		if got[i].Count != n {
			t.Fatalf("%s = %d, want %d", got[i].Name, got[i].Count, n)
		}
	}
}
func (fakeMonitor) ListJobs(context.Context, conveyor.JobFilter) ([]conveyor.Job, error) {
	return []conveyor.Job{{ID: 1, Queue: "demo", State: conveyor.StateRunning}}, nil
}
func (fakeMonitor) GetJob(context.Context, int64) (*conveyor.Job, error) {
	return &conveyor.Job{ID: 1, Queue: "demo"}, nil
}
func (fakeMonitor) JobErrors(context.Context, int64) ([]conveyor.JobError, error) { return nil, nil }

type fakeController struct{ kills int }

func (f *fakeController) Kill() error {
	if f.kills > 0 {
		return ErrCooldown
	}
	f.kills++
	return nil
}
func (f *fakeController) Status() (bool, int, int) { return true, f.kills, 0 }

func TestPublicMutationBoundary(t *testing.T) {
	c := &fakeController{}
	h, err := Handler(fakeMonitor{}, c, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		method, path, body, origin string
		status                     int
	}{
		{"GET", "/", "", "", 200},
		{"GET", "/kill", "", "", 405},
		{"POST", "/jobs/1/retry", "", "", 404},
		{"POST", "/jobs/1/cancel", "", "", 404},
		{"POST", "/kill", "token=wrong", "", 403},
		{"POST", "/kill", "token=test-token", "https://evil.example", 403},
		{"POST", "/kill", "token=test-token", "", 303},
		{"POST", "/kill", "token=test-token", "", 429},
	} {
		t.Run(tt.method+tt.path+tt.body+tt.origin, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, "http://localhost"+tt.path, strings.NewReader(tt.body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.status {
				t.Fatalf("%d: %s", w.Code, w.Body.String())
			}
		})
	}
	if c.kills != 1 {
		t.Fatalf("unauthorized or duplicate kills: %d", c.kills)
	}
}
