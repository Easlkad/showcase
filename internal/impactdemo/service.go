package impactdemo

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// State is where a job is.
type State string

const (
	StateQueued    State = "queued"
	StateFetching  State = "fetching"
	StateAnalyzing State = "analyzing"
	StateFailed    State = "failed"
)

// Job is an analysis that has not finished, or failed for a reason that is
// not stored (GitHub unreachable, a bug). Finished analyses live in Store.
type Job struct {
	ID       string
	Target   Target
	State    State
	Position int    // jobs ahead in the queue, for StateQueued
	Error    string // for StateFailed, shown to the visitor
	seq      int
	ended    time.Time
}

// ErrBusy means the queue is full.
var ErrBusy = errInput("The demo is busy with other analyses right now. Try again in a minute, or open one of the examples.")

// Service resolves requests, queues analyses and runs them one at a time.
type Service struct {
	// Durable replaces the in-memory queue when Postgres is configured.
	Durable AnalysisQueue
	GitHub  *GitHub
	Git     *Git
	Impact  *Impact
	Store   *Store
	Limits  Limits
	// WorkDir holds the fetched repositories while they are analyzed. On a
	// tmpfs in production; emptied on start.
	WorkDir string
	// Remote builds the git URL of a repository; default github.com.
	Remote    func(owner, repo string) string
	QueueSize int // default 8
	Logger    *slog.Logger

	once     sync.Once
	queue    chan *Job
	mu       sync.Mutex
	jobs     map[string]*Job
	seq      int
	resolved map[Request]resolved
	apiSlots chan struct{}
}

// AnalysisQueue persists submissions and exposes their status after restarts.
type AnalysisQueue interface {
	Submit(Target) (string, bool, error)
	Job(string) (Job, bool)
	Run(context.Context)
}

type resolved struct {
	target Target
	at     time.Time
}

// resolveTTL is how long a resolved pull request is reused. Short, because
// a pull request can get new commits.
const resolveTTL = 5 * time.Minute

// failedTTL is how long a job that failed for a transient reason is shown.
const failedTTL = 10 * time.Minute

func (s *Service) init() {
	s.once.Do(func() {
		if s.QueueSize <= 0 {
			s.QueueSize = 8
		}
		if s.Remote == nil {
			s.Remote = func(owner, repo string) string { return "https://github.com/" + owner + "/" + repo + ".git" }
		}
		if s.Logger == nil {
			s.Logger = slog.New(slog.DiscardHandler)
		}
		if s.Limits == (Limits{}) {
			s.Limits = DefaultLimits
		}
		s.queue = make(chan *Job, s.QueueSize)
		s.jobs = map[string]*Job{}
		s.resolved = map[Request]resolved{}
		s.apiSlots = make(chan struct{}, 4)
	})
}

// Resolve pins a request to commits with the GitHub API, reusing recent
// answers.
func (s *Service) Resolve(ctx context.Context, req Request) (Target, error) {
	s.init()
	s.mu.Lock()
	if r, ok := s.resolved[req]; ok && time.Since(r.at) < resolveTTL {
		s.mu.Unlock()
		return r.target, nil
	}
	s.mu.Unlock()

	select {
	case s.apiSlots <- struct{}{}:
		defer func() { <-s.apiSlots }()
	case <-ctx.Done():
		return Target{}, ctx.Err()
	}
	t, err := s.GitHub.Resolve(ctx, req)
	if err != nil {
		return Target{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.resolved {
		if time.Since(r.at) >= resolveTTL {
			delete(s.resolved, k)
		}
	}
	s.resolved[req] = resolved{t, time.Now()}
	return t, nil
}

// Submit queues an analysis of t unless it is stored or already queued,
// and returns its ID. It reports whether a new job was created.
func (s *Service) Submit(t Target) (id string, created bool, err error) {
	s.init()
	id = t.ID()
	if _, err := s.Store.Get(id); err == nil {
		return id, false, nil
	}
	if s.Durable != nil {
		return s.Durable.Submit(t)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[id]; ok && j.State != StateFailed {
		return id, false, nil
	}
	s.seq++
	j := &Job{ID: id, Target: t, State: StateQueued, seq: s.seq}
	select {
	case s.queue <- j:
	default:
		return "", false, ErrBusy
	}
	s.jobs[id] = j
	return id, true, nil
}

// Job returns a copy of the job with id, if it is queued, running or
// recently failed.
func (s *Service) Job(id string) (Job, bool) {
	s.init()
	if s.Durable != nil {
		return s.Durable.Job(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	c := *j
	if c.State == StateQueued {
		for _, o := range s.jobs {
			if o.State == StateQueued && o.seq < j.seq {
				c.Position++
			}
		}
	}
	return c, true
}

// Run processes the queue until ctx is done.
func (s *Service) Run(ctx context.Context) {
	s.init()
	if s.WorkDir != "" {
		cleanDir(s.WorkDir)
	}
	if s.Durable != nil {
		s.Durable.Run(ctx)
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-s.queue:
			s.process(ctx, j)
		}
	}
}

func (s *Service) setState(j *Job, st State) {
	s.mu.Lock()
	j.State = st
	s.mu.Unlock()
}

func (s *Service) process(ctx context.Context, j *Job) {
	start := time.Now()
	report, err := s.analyze(ctx, j)
	log := s.Logger.With("id", j.ID, "repo", j.Target.Owner+"/"+j.Target.Repo, "pr", j.Target.PR, "duration_ms", time.Since(start).Milliseconds())

	var perm permanent
	refused := false
	switch {
	case err == nil:
		err = s.Store.Put(&Record{ID: j.ID, Target: j.Target, Created: time.Now().UTC(), Report: report})
	case errors.As(err, &perm):
		log.Info("analysis refused", "reason", err)
		refused = true
		err = s.Store.Put(&Record{ID: j.ID, Target: j.Target, Created: time.Now().UTC(), Error: err.Error()})
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Error("analysis failed", "err", err)
		}
		s.mu.Lock()
		j.State, j.Error, j.ended = StateFailed, visitorMessage(err), time.Now()
		s.mu.Unlock()
		s.forgetOld()
		return
	}
	if !refused {
		log.Info("analysis done", "bytes", len(report))
	}
	s.mu.Lock()
	delete(s.jobs, j.ID)
	s.mu.Unlock()
	s.forgetOld()
}

// forgetOld drops failed jobs that have been shown long enough.
func (s *Service) forgetOld() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, j := range s.jobs {
		if j.State == StateFailed && time.Since(j.ended) > failedTTL {
			delete(s.jobs, id)
		}
	}
}

func (s *Service) analyze(ctx context.Context, j *Job) ([]byte, error) {
	dir := filepath.Join(s.WorkDir, j.ID)
	return s.analyzeAt(ctx, j, dir)
}

func (s *Service) analyzeAt(ctx context.Context, j *Job, dir string) ([]byte, error) {
	defer os.RemoveAll(dir)

	s.setState(j, StateFetching)
	k := j.Target.Key
	err := s.Git.Fetch(ctx, dir, s.Remote(k.Owner, k.Repo), []string{k.Base, k.Head}, s.Limits)
	if errors.Is(err, errFetchTooBig) {
		return nil, permanent{err}
	}
	if err != nil {
		return nil, err
	}
	for _, c := range []string{k.Base, k.Head} {
		st, err := s.Git.Stats(ctx, dir, c)
		if errors.Is(err, errGitOutput) {
			return nil, permanent{err}
		}
		if err != nil {
			return nil, err
		}
		// The base may predate the Go code; only the head must have some.
		if st.GoFiles == 0 && c == k.Base {
			continue
		}
		if err := st.Check(s.Limits); err != nil {
			return nil, permanent{err}
		}
	}

	s.setState(j, StateAnalyzing)
	report, err := s.Impact.Analyze(ctx, dir, k, s.Limits)
	if errors.Is(err, errAnalyzeTooSlow) || errors.Is(err, errReportTooBig) {
		return nil, permanent{err}
	}
	return report, err
}

// permanent marks a failure caused by the input itself: retrying would
// fail the same way, so it is stored like a report.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

const internalError = "Something went wrong on the demo's side. Try again in a minute."

// visitorMessage returns what a visitor may see about err.
func visitorMessage(err error) string {
	var in errInput
	if errors.As(err, &in) {
		return string(in)
	}
	return internalError
}

// cleanDir removes everything inside dir, keeping dir.
func cleanDir(dir string) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		os.MkdirAll(dir, 0o700)
		return
	}
	for _, e := range entries {
		os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}
