package site

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(Config{Version: "test123"})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHomeListsEveryProject(t *testing.T) {
	rec := get(t, newTestServer(t), "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, p := range projects {
		if !strings.Contains(body, `href="/projects/`+p.Slug+`"`) {
			t.Errorf("home page lacks a link to %s", p.Slug)
		}
	}
	if !strings.Contains(body, "build test123") {
		t.Error("footer lacks the build version")
	}
}

func TestEveryProjectPageRenders(t *testing.T) {
	h := newTestServer(t)
	for _, p := range projects {
		rec := get(t, h, "/projects/"+p.Slug)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d", p.Slug, rec.Code)
			continue
		}
		body := rec.Body.String()
		for _, para := range p.Story {
			// html/template escapes quotes, so compare a quote-free prefix.
			prefix, _, _ := strings.Cut(para, `"`)
			if !strings.Contains(body, prefix[:min(len(prefix), 40)]) {
				t.Errorf("%s: story paragraph missing: %.40s", p.Slug, para)
			}
		}
		if p.RepoURL == "" && !strings.Contains(body, "Source is private") {
			t.Errorf("%s: private project should say so", p.Slug)
		}
	}
}

func TestUnknownPathsAre404(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/projects/nope", "/nope", "/projects/", "/static/nope.css"} {
		if rec := get(t, h, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", path, rec.Code)
		}
	}
}

func TestStaticAndHealth(t *testing.T) {
	h := newTestServer(t)

	rec := get(t, h, "/static/style.css")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("style.css: status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") == "" {
		t.Error("static files should be cacheable")
	}

	rec = get(t, h, "/healthz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Errorf("healthz: %d %q", rec.Code, rec.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := get(t, newTestServer(t), "/")
	for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
		if rec.Header().Get(name) == "" {
			t.Errorf("missing header %s", name)
		}
	}
}

func TestOnlyGetIsAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer(t).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/projects/impact", nil))
	if rec.Code == http.StatusOK {
		t.Errorf("POST returned 200")
	}
}

func TestDemoLinks(t *testing.T) {
	h := newTestServer(t)
	if body := get(t, h, "/projects/impact").Body.String(); !strings.Contains(body, `href="https://impact.easlkad.live"`) {
		t.Error("impact page lacks the live demo link")
	}

	local, err := New(Config{DemoURLs: map[string]string{"impact": "http://localhost:8081"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/projects/impact"} {
		if body := get(t, local, path).Body.String(); !strings.Contains(body, `href="http://localhost:8081"`) {
			t.Errorf("%s: demo link not overridden", path)
		}
	}
	// The override must not leak into the package-level list.
	if p, _ := findProject(projects, "impact"); p.DemoURL != "https://impact.easlkad.live" {
		t.Errorf("projects modified: %q", p.DemoURL)
	}
}

// The home page's diagram links rush, settle and every engine they run on to
// its demo, following the same overrides as the cards.
func TestFlowLinksEveryEngine(t *testing.T) {
	h, err := New(Config{DemoURLs: map[string]string{"rush": "http://localhost:8090", "settle": "http://localhost:8089",
		"quorum": "http://localhost:8086"}})
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/").Body.String()
	_, flow, ok := strings.Cut(body, `class="flow"`)
	if !ok {
		t.Fatal("home page lacks the diagram")
	}
	for _, slug := range []string{"gateway", "throttle", "conveyor", "relay", "pulse"} {
		p, _ := findProject(projects, slug)
		if p.DemoURL == "" || !strings.Contains(flow, `href="`+p.DemoURL+`"`) {
			t.Errorf("diagram lacks a link to %s's demo", slug)
		}
	}
	for _, u := range []string{"http://localhost:8090", "http://localhost:8089", "http://localhost:8086"} {
		if !strings.Contains(flow, `href="`+u+`"`) {
			t.Errorf("diagram lacks the overridden %s", u)
		}
	}
	if strings.Contains(flow, `href=""`) {
		t.Error("diagram has an empty link")
	}
}
