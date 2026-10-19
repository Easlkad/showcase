// Package site renders the showcase pages.
package site

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/Easlkad/showcase/internal/theme"
)

//go:embed templates/*.html
var templateFS embed.FS

// Config configures the handler.
type Config struct {
	Version string // shown in the footer, e.g. a commit hash
	Logger  *slog.Logger
	// DemoURLs replaces the demo links of projects by slug, e.g. to point
	// at a local demo during development.
	DemoURLs map[string]string
}

type server struct {
	cfg      Config
	pages    map[string]*template.Template
	projects []Project
	demos    map[string]string // DemoURL by slug
}

// New returns the HTTP handler for the whole site.
func New(cfg Config) (http.Handler, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	s := &server{cfg: cfg, pages: map[string]*template.Template{}, projects: append([]Project(nil), projects...),
		demos: map[string]string{}}
	for i, p := range s.projects {
		if u, ok := cfg.DemoURLs[p.Slug]; ok {
			s.projects[i].DemoURL = u
		}
		s.demos[p.Slug] = s.projects[i].DemoURL
	}
	for _, name := range []string{"home", "project", "notfound"} {
		t, err := template.New("layout.html").ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		s.pages[name] = t
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /projects/{slug}", s.project)
	mux.Handle("GET /static/", http.StripPrefix("/static/", theme.Static()))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/", s.notFound)

	return s.logRequests(securityHeaders(mux)), nil
}

type pageData struct {
	Title    string
	Version  string
	Projects []Project
	Project  Project
	// Demos is every project's DemoURL by slug, for the home page's
	// diagram of how settle uses the others.
	Demos map[string]string
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "home", pageData{Projects: s.projects, Demos: s.demos})
}

func (s *server) project(w http.ResponseWriter, r *http.Request) {
	p, ok := findProject(s.projects, r.PathValue("slug"))
	if !ok {
		s.notFound(w, r)
		return
	}
	s.render(w, http.StatusOK, "project", pageData{Title: p.Name, Project: p})
}

func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusNotFound, "notfound", pageData{Title: "Not found"})
}

// render executes into a buffer first so a template error never sends a
// half-written page with a 200 status.
func (s *server) render(w http.ResponseWriter, status int, page string, data pageData) {
	data.Version = s.cfg.Version
	var buf bytes.Buffer
	if err := s.pages[page].Execute(&buf, data); err != nil {
		s.cfg.Logger.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs method, path, status and duration. Client IPs are not
// logged: the site collects no personal data.
func (s *server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" {
			return
		}
		s.cfg.Logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}
