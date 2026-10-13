package impactdemo

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Easlkad/showcase/internal/theme"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// WebConfig configures the demo's HTTP handler.
type WebConfig struct {
	Version  string // shown in the footer
	SiteURL  string // the showcase home, linked from the header
	Examples []Example
	// ClientIPHeader names the header holding the visitor's IP when a proxy
	// sets it (CF-Connecting-IP). Empty: use the socket peer.
	ClientIPHeader string
	// NewPerWindow analyses one visitor may start per Window. Examples and
	// cached reports do not count.
	NewPerWindow int
	Window       time.Duration
	Logger       *slog.Logger
}

type web struct {
	cfg     WebConfig
	svc     *Service
	pages   map[string]*template.Template
	limit   *limiter
	tries   *limiter // all form submissions, cached or not: bounds API use
	example map[string]Example
}

// NewHandler returns the demo's HTTP handler.
func NewHandler(svc *Service, cfg WebConfig) (http.Handler, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.NewPerWindow <= 0 {
		cfg.NewPerWindow = 5
	}
	if cfg.Window <= 0 {
		cfg.Window = 10 * time.Minute
	}
	if cfg.SiteURL == "" {
		cfg.SiteURL = "https://lab.easlkad.live"
	}
	w := &web{
		cfg:     cfg,
		svc:     svc,
		pages:   map[string]*template.Template{},
		limit:   newLimiter(cfg.NewPerWindow, cfg.Window),
		tries:   newLimiter(4*cfg.NewPerWindow, cfg.Window),
		example: map[string]Example{},
	}
	for _, e := range cfg.Examples {
		w.example[e.Slug] = e
	}
	for _, name := range []string{"index", "job", "report", "refused", "notfound"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		w.pages[name] = t
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", w.index)
	mux.HandleFunc("POST /analyze", w.analyze)
	mux.HandleFunc("GET /r/{id}", w.result)
	mux.HandleFunc("GET /r/{id}/status", w.status)
	mux.HandleFunc("GET /r/{id}/report.json", w.reportJSON)
	mux.Handle("GET /static/style.css", http.StripPrefix("/static/", theme.Static()))
	mux.Handle("GET /static/", theme.CacheFor(24*time.Hour, http.StripPrefix("/static/", http.FileServerFS(static))))
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(rw, "ok")
	})
	mux.HandleFunc("/", w.notFound)
	return w.logRequests(securityHeaders(mux)), nil
}

type pageData struct {
	Title    string
	Version  string
	SiteURL  string
	Examples []exampleView
	Form     formValues
	Error    string
	Job      Job
	Record   *Record
	Report   *reportView
}

type formValues struct{ URL, Base, Head string }

type exampleView struct {
	Example
	ID string
}

func (w *web) index(rw http.ResponseWriter, r *http.Request) {
	w.renderIndex(rw, http.StatusOK, formValues{}, "")
}

func (w *web) renderIndex(rw http.ResponseWriter, status int, form formValues, msg string) {
	views := make([]exampleView, len(w.cfg.Examples))
	for i, e := range w.cfg.Examples {
		views[i] = exampleView{e, e.Target.ID()}
	}
	w.render(rw, status, "index", pageData{Examples: views, Form: form, Error: msg})
}

func (w *web) analyze(rw http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(rw, "cross-site request refused", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "bad form", http.StatusBadRequest)
		return
	}

	if slug := r.PostForm.Get("example"); slug != "" {
		e, ok := w.example[slug]
		if !ok {
			w.renderIndex(rw, http.StatusBadRequest, formValues{}, "Unknown example.")
			return
		}
		id, _, err := w.svc.Submit(e.Target)
		if err != nil {
			w.renderIndex(rw, http.StatusServiceUnavailable, formValues{}, visitorMessage(err))
			return
		}
		http.Redirect(rw, r, "/r/"+id, http.StatusSeeOther)
		return
	}

	form := formValues{URL: r.PostForm.Get("url"), Base: r.PostForm.Get("base"), Head: r.PostForm.Get("head")}
	req, err := ParseInput(form.URL, form.Base, form.Head)
	if err != nil {
		w.renderIndex(rw, http.StatusBadRequest, form, visitorMessage(err))
		return
	}
	ip := clientIP(r, w.cfg.ClientIPHeader)
	if !w.tries.Allow(ip) {
		w.renderIndex(rw, http.StatusTooManyRequests, form, "That is a lot of requests in a short time. Wait a few minutes, or open one of the examples.")
		return
	}
	t, err := w.svc.Resolve(r.Context(), req)
	if err != nil {
		var in errInput
		if !errors.As(err, &in) {
			w.cfg.Logger.Error("resolve", "request", req.String(), "err", err)
		}
		w.renderIndex(rw, statusFor(err), form, visitorMessage(err))
		return
	}

	id := t.ID()
	if _, err := w.svc.Store.Get(id); err == nil {
		http.Redirect(rw, r, "/r/"+id, http.StatusSeeOther)
		return
	}
	if _, ok := w.svc.Job(id); !ok && !w.limit.Allow(ip) {
		w.renderIndex(rw, http.StatusTooManyRequests, form,
			fmt.Sprintf("You can start %d new analyses every %d minutes. Reports that already exist open at any time.", w.cfg.NewPerWindow, int(w.cfg.Window.Minutes())))
		return
	}
	id, _, err = w.svc.Submit(t)
	if err != nil {
		w.renderIndex(rw, statusFor(err), form, visitorMessage(err))
		return
	}
	http.Redirect(rw, r, "/r/"+id, http.StatusSeeOther)
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, ErrBusy), errors.Is(err, errRateLimit):
		return http.StatusServiceUnavailable
	case errors.Is(err, errNotFound):
		return http.StatusNotFound
	}
	var in errInput
	if errors.As(err, &in) {
		return http.StatusUnprocessableEntity
	}
	return http.StatusBadGateway
}

func (w *web) result(rw http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if rec, err := w.svc.Store.Get(id); err == nil {
		w.renderRecord(rw, rec)
		return
	} else if !errors.Is(err, fs.ErrNotExist) {
		w.cfg.Logger.Error("store", "id", id, "err", err)
	}
	if j, ok := w.svc.Job(id); ok {
		w.render(rw, http.StatusOK, "job", pageData{Title: "Analyzing", Job: j})
		return
	}
	w.notFound(rw, r)
}

func (w *web) renderRecord(rw http.ResponseWriter, rec *Record) {
	title := rec.Target.Owner + "/" + rec.Target.Repo
	if rec.Error != "" {
		w.render(rw, http.StatusOK, "refused", pageData{Title: title, Record: rec})
		return
	}
	view, err := newReportView(rec)
	if err != nil {
		w.cfg.Logger.Error("report", "id", rec.ID, "err", err)
		http.Error(rw, "internal error", http.StatusInternalServerError)
		return
	}
	if rec.Target.PR > 0 {
		title = fmt.Sprintf("%s#%d", title, rec.Target.PR)
	}
	rw.Header().Set("Cache-Control", "public, max-age=3600")
	w.render(rw, http.StatusOK, "report", pageData{Title: title, Record: rec, Report: view})
}

// status is polled by the job page. When the job is gone (finished, or
// forgotten), the page reloads and shows whatever /r/{id} has.
func (w *web) status(rw http.ResponseWriter, r *http.Request) {
	j, ok := w.svc.Job(r.PathValue("id"))
	if !ok || j.State == StateFailed {
		rw.Header().Set("HX-Refresh", "true")
		rw.WriteHeader(http.StatusOK)
		return
	}
	w.renderFragment(rw, "job", "progress", pageData{Job: j})
}

func (w *web) reportJSON(rw http.ResponseWriter, r *http.Request) {
	rec, err := w.svc.Store.Get(r.PathValue("id"))
	if err != nil || rec.Error != "" {
		w.notFound(rw, r)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Cache-Control", "public, max-age=3600")
	rw.Write(rec.Report)
}

func (w *web) notFound(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, http.StatusNotFound, "notfound", pageData{Title: "Not found"})
}

// render executes into a buffer first so a template error never sends a
// half-written page with a 200 status.
func (w *web) render(rw http.ResponseWriter, status int, page string, data pageData) {
	data.Version, data.SiteURL = w.cfg.Version, w.cfg.SiteURL
	var buf bytes.Buffer
	if err := w.pages[page].Execute(&buf, data); err != nil {
		w.cfg.Logger.Error("render", "page", page, "err", err)
		http.Error(rw, "internal error", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.WriteHeader(status)
	rw.Write(buf.Bytes())
}

func (w *web) renderFragment(rw http.ResponseWriter, page, block string, data pageData) {
	var buf bytes.Buffer
	if err := w.pages[page].ExecuteTemplate(&buf, block, data); err != nil {
		w.cfg.Logger.Error("render", "page", page, "block", block, "err", err)
		http.Error(rw, "internal error", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.Write(buf.Bytes())
}

// sameOrigin refuses form posts from other sites, which could otherwise
// spend the demo's limits from visitors' browsers. Browsers send
// Sec-Fetch-Site; requests without it (curl) are allowed.
func sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(rw, r)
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

// logRequests logs method, path, status and duration, never client IPs.
func (w *web) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: rw, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" || strings.HasSuffix(r.URL.Path, "/status") {
			return
		}
		w.cfg.Logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}
