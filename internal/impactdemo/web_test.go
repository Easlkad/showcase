package impactdemo

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a fake impact CLI, so the tests need neither
// the real binary nor a network.
func TestMain(m *testing.M) {
	switch os.Getenv("IMPACTDEMO_FAKE_IMPACT") {
	case "":
		os.Exit(m.Run())
	case "report":
		fmt.Print(fakeReport)
		os.Exit(0)
	case "slow":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "impact: something broke")
		os.Exit(1)
	case "schema":
		fmt.Print(`{"schemaVersion":99}`)
		os.Exit(0)
	}
	os.Exit(3)
}

const fakeReport = `{
  "schemaVersion": 1,
  "tool": {"name": "impact", "version": "v0.1.1"},
  "changedFiles": [{"path": "main.go", "status": "modified"}],
  "changed": [{"id": "example.com/m.helper", "name": "helper", "package": "example.com/m", "file": "main.go", "line": 5, "impact": "changed", "distance": 0, "change": "modified"}],
  "directImpact": [{"id": "example.com/m.main", "name": "main", "package": "example.com/m", "file": "main.go", "line": 3, "impact": "direct", "distance": 1, "path": ["example.com/m.main", "example.com/m.helper"]}],
  "transitiveImpact": [],
  "packages": [{"id": "example.com/m", "dir": ".", "changed": 1, "direct": 1, "transitive": 0}],
  "endpoints": [{"method": "POST", "path": "/things", "handler": {"id": "example.com/m.main", "name": "main", "package": "example.com/m", "file": "main.go", "line": 3, "distance": 1}}],
  "workers": [], "tests": [], "warnings": [],
  "summary": {"changedFiles": 1, "changed": 1, "directImpact": 1, "transitiveImpact": 0, "packages": 1, "endpoints": 1, "workers": 0, "tests": 0},
  "risk": {"value": 42, "level": "MODERATE", "factors": [{"name": "endpoints", "delta": 20, "reason": "affects 1 endpoint: POST /things"}]},
  "confidence": {"value": 90, "level": "HIGH", "factors": []}
}`

type env struct {
	t    *testing.T
	repo testRepo
	gh   *fakeGitHub
	svc  *Service
	srv  *httptest.Server
	run  context.CancelFunc
}

type envOpts struct {
	impact    string // fake impact mode
	queueSize int
	perWindow int
	noWorker  bool
	limits    *Limits
}

func newEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	repo := newTestRepo(t)
	if o.impact == "" {
		o.impact = "report"
	}
	gh := &fakeGitHub{
		commits:   map[string]string{"main": repo.base, "fix": repo.head},
		mergeBase: repo.base,
		prs:       map[int][2]string{8: {repo.base, sha('d')}},
	}
	lim := DefaultLimits
	if o.limits != nil {
		lim = *o.limits
	}
	svc := &Service{
		GitHub:    newFakeGitHub(t, gh),
		Git:       testGit(),
		Impact:    &Impact{Path: os.Args[0], Env: []string{"IMPACTDEMO_FAKE_IMPACT=" + o.impact}},
		Store:     &Store{Dir: filepath.Join(t.TempDir(), "reports")},
		Limits:    lim,
		WorkDir:   filepath.Join(t.TempDir(), "work"),
		Remote:    func(owner, name string) string { return repo.remote() },
		QueueSize: o.queueSize,
	}
	example := Example{Slug: "ex", Title: "Example", Target: Target{Key: Key{Owner: "Owner", Repo: "repo", Base: repo.base, Head: repo.head}, PR: 7}}
	h, err := NewHandler(svc, WebConfig{Examples: []Example{example}, NewPerWindow: o.perWindow})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !o.noWorker {
		go svc.Run(ctx)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { cancel(); srv.Close() })
	return &env{t: t, repo: repo, gh: gh, svc: svc, srv: srv, run: cancel}
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// post submits the form and returns the status and the Location or body.
func (e *env) post(form url.Values, header ...string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/analyze", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "" {
		return resp.StatusCode, loc
	}
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func (e *env) get(path string) (int, string, http.Header) {
	e.t.Helper()
	resp, err := http.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

// wait polls the status endpoint like the job page does, until it asks
// for a reload, then returns the result page.
func (e *env) wait(loc string) (int, string) {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, _, h := e.get(loc + "/status")
		if h.Get("HX-Refresh") == "true" {
			code, body, _ := e.get(loc)
			return code, body
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("analysis did not finish")
	return 0, ""
}

func TestAnalyzePullRequest(t *testing.T) {
	e := newEnv(t, envOpts{})
	code, loc := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/r/") {
		t.Fatalf("POST: %d %s", code, loc)
	}
	code, body := e.wait(loc)
	if code != http.StatusOK {
		t.Fatalf("report: %d\n%s", code, body)
	}
	for _, want := range []string{"Owner/repo", "#7", "Fix it", "MODERATE", "helper", "via helper", "/things", "affects 1 endpoint",
		"https://github.com/Owner/repo/blob/" + e.repo.head + "/main.go#L5"} {
		if !strings.Contains(body, want) {
			t.Errorf("report page lacks %q", want)
		}
	}

	code, js, h := e.get(loc + "/report.json")
	if code != http.StatusOK || !strings.Contains(h.Get("Content-Type"), "json") || !strings.Contains(js, `"schemaVersion":1`) {
		t.Errorf("report.json: %d %s", code, h.Get("Content-Type"))
	}

	// The same request again: cached resolution, stored report, no new job.
	calls := e.gh.calls
	code, loc2 := e.post(url.Values{"url": {"github.com/owner/repo/pull/7/files"}})
	if code != http.StatusSeeOther || loc2 != loc {
		t.Errorf("repeat: %d %s, want %s", code, loc2, loc)
	}
	if e.gh.calls != calls {
		t.Errorf("repeat made %d GitHub calls", e.gh.calls-calls)
	}
	// The example pins the same commits, so it opens the same report.
	if code, loc3 := e.post(url.Values{"example": {"ex"}}); code != http.StatusSeeOther || loc3 != loc {
		t.Errorf("example: %d %s, want %s", code, loc3, loc)
	}
}

func TestIndexAndNotFound(t *testing.T) {
	e := newEnv(t, envOpts{noWorker: true})
	code, body, h := e.get("/")
	if code != http.StatusOK || !strings.Contains(body, "Example") || !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("index: %d", code)
	}
	for _, p := range []string{"/r/0123456789abcdef", "/r/../../etc/passwd", "/r/x/report.json", "/nope"} {
		if code, _, _ := e.get(p); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
	for _, p := range []string{"/static/style.css", "/static/demo.css", "/static/htmx.min.js", "/healthz"} {
		if code, _, _ := e.get(p); code != http.StatusOK {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestBadInput(t *testing.T) {
	e := newEnv(t, envOpts{noWorker: true})
	tests := []struct {
		form url.Values
		code int
		text string
	}{
		{url.Values{"url": {"https://gitlab.com/a/b/pull/1"}}, 400, "Only public repositories on github.com"},
		{url.Values{"url": {""}}, 400, "Paste a GitHub pull request link"},
		{url.Values{"url": {"https://github.com/nobody/x/pull/1"}}, 404, "no public repository"},
		{url.Values{"url": {"https://github.com/owner/repo"}, "base": {"main"}, "head": {"nope"}}, 422, "could not find"},
		{url.Values{"example": {"missing"}}, 400, "Unknown example"},
	}
	for _, tt := range tests {
		code, body := e.post(tt.form)
		if code != tt.code || !strings.Contains(body, tt.text) {
			t.Errorf("%v: %d, want %d with %q", tt.form, code, tt.code, tt.text)
		}
	}
	// The submitted link is shown again, escaped.
	_, body := e.post(url.Values{"url": {`https://gitlab.com/"><script>`}})
	if strings.Contains(body, "<script>") {
		t.Error("form value is not escaped")
	}
}

func TestCrossSitePostRefused(t *testing.T) {
	e := newEnv(t, envOpts{noWorker: true})
	code, _ := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}}, "Sec-Fetch-Site", "cross-site")
	if code != http.StatusForbidden {
		t.Errorf("cross-site POST: %d, want 403", code)
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t, envOpts{noWorker: true, perWindow: 1})
	if code, _ := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}}); code != http.StatusSeeOther {
		t.Fatalf("first: %d", code)
	}
	// Asking for the queued job again is free.
	if code, _ := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}}); code != http.StatusSeeOther {
		t.Fatalf("same job again: %d", code)
	}
	code, body := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/8"}})
	if code != http.StatusTooManyRequests || !strings.Contains(body, "new analyses every") {
		t.Fatalf("second new analysis: %d", code)
	}
	// Examples do not count.
	if code, _ := e.post(url.Values{"example": {"ex"}}); code != http.StatusSeeOther {
		t.Errorf("example: %d", code)
	}
}

func TestQueueFull(t *testing.T) {
	e := newEnv(t, envOpts{noWorker: true, queueSize: 1})
	if code, loc := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}}); code != http.StatusSeeOther {
		t.Fatalf("first: %d %s", code, loc)
	} else if code, body, _ := e.get(loc); code != http.StatusOK || !strings.Contains(body, "Queued") || !strings.Contains(body, `hx-get="`+loc+`/status"`) {
		t.Errorf("job page: %d", code)
	}
	code, body := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/8"}})
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "busy") {
		t.Fatalf("second: %d", code)
	}
}

func TestAnalysisFailures(t *testing.T) {
	fast := DefaultLimits
	fast.AnalyzeTime = 500 * time.Millisecond
	tiny := DefaultLimits
	tiny.GoFiles = 0
	tests := []struct {
		name   string
		opts   envOpts
		text   string
		stored bool
	}{
		{"impact fails", envOpts{impact: "fail"}, internalError, false},
		{"unknown schema", envOpts{impact: "schema"}, internalError, false},
		{"too slow", envOpts{impact: "slow", limits: &fast}, "took too long", true},
		{"too many files", envOpts{limits: &tiny}, "Go files; the demo stops at 0", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.opts)
			_, loc := e.post(url.Values{"url": {"https://github.com/owner/repo/pull/7"}})
			code, body := e.wait(loc)
			if code != http.StatusOK || !strings.Contains(body, html.EscapeString(tt.text)) {
				t.Fatalf("%d, want a page with %q\n%s", code, tt.text, body)
			}
			_, err := e.svc.Store.Get(strings.TrimPrefix(loc, "/r/"))
			if stored := err == nil; stored != tt.stored {
				t.Errorf("stored = %v, want %v", stored, tt.stored)
			}
			// Work directories are removed after every job.
			if entries, _ := os.ReadDir(e.svc.WorkDir); len(entries) != 0 {
				t.Errorf("work dir not cleaned: %v", entries)
			}
		})
	}
}
