// Command impactdemo serves impact.easlkad.live: paste a GitHub pull
// request, get impact's report.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Easlkad/showcase/internal/health"
	"github.com/Easlkad/showcase/internal/impactdemo"
	"github.com/Easlkad/showcase/internal/netcheck"
	"github.com/Easlkad/showcase/internal/queuedemo"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address")
	dataDir := flag.String("data", envOr("DATA_DIR", "data"), "directory for stored reports (a volume)")
	workDir := flag.String("work", envOr("WORK_DIR", filepath.Join(os.TempDir(), "impactdemo")), "directory for repositories being analyzed (a tmpfs)")
	impactBin := flag.String("impact", envOr("IMPACT_BIN", "impact"), "impact binary")
	memLimit := flag.String("impact-memlimit", envOr("IMPACT_MEMLIMIT", "384MiB"), "GOMEMLIMIT for impact")
	siteURL := flag.String("site", envOr("SITE_URL", "https://lab.easlkad.live"), "showcase home page")
	ipHeader := flag.String("client-ip-header", os.Getenv("CLIENT_IP_HEADER"), "header holding the visitor IP, set by the edge proxy (e.g. CF-Connecting-IP)")
	healthcheck := flag.Bool("healthcheck", false, "probe the running server's /healthz and exit (for Docker HEALTHCHECK)")
	isolation := flag.Bool("netcheck", false, "try to reach the home network and the internet directly, report what is reachable, and exit (0 = isolated)")
	flag.Parse()

	switch {
	case *healthcheck:
		os.Exit(health.Probe(*addr, os.Stderr))
	case *isolation:
		os.Exit(netcheck.Run(os.Stdout, flag.Args()))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	svc := &impactdemo.Service{
		GitHub: &impactdemo.GitHub{
			Token:     os.Getenv("GITHUB_TOKEN"),
			MaxRepoKB: 1 << 20, // 1 GB of history; the fetch watchdog is the real limit
		},
		// git gets a minimal environment; pass the proxy through.
		Git:     &impactdemo.Git{Env: proxyEnv()},
		Impact:  &impactdemo.Impact{Path: *impactBin, MemLimit: *memLimit},
		Store:   &impactdemo.Store{Dir: filepath.Join(*dataDir, "reports"), MaxRecords: 2000, MaxBytes: 1 << 30},
		Limits:  impactdemo.DefaultLimits,
		WorkDir: *workDir,
		Logger:  logger,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if url := os.Getenv("DATABASE_URL"); url != "" {
		connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		pool, err := queuedemo.Open(connectCtx, url)
		cancel()
		if err != nil {
			logger.Error("database", "err", err)
			os.Exit(1)
		}
		defer pool.Close()
		q, err := impactdemo.NewConveyorQueue(ctx, pool, svc)
		if err != nil {
			logger.Error("queue", "err", err)
			os.Exit(1)
		}
		svc.Durable = q
	}
	handler, err := impactdemo.NewHandler(svc, impactdemo.WebConfig{
		Version:        version,
		SiteURL:        *siteURL,
		Examples:       impactdemo.Examples,
		ClientIPHeader: *ipHeader,
		Logger:         logger,
	})
	if err != nil {
		logger.Error("handler", "err", err)
		os.Exit(1)
	}

	workerDone := make(chan struct{})
	go func() { defer close(workerDone); svc.Run(ctx) }()
	for _, e := range impactdemo.Examples {
		if _, _, err := svc.Submit(e.Target); err != nil {
			logger.Warn("example not queued", "example", e.Slug, "err", err)
		}
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// Resolving a pull request calls the GitHub API before answering.
		WriteTimeout:   45 * time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", *addr, "version", version)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	case <-ctx.Done():
	case <-workerDone:
		logger.Error("analysis worker stopped; shutting down HTTP")
		stop()
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("shutdown", "err", err)
	}
	<-workerDone
}

func proxyEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "HTTPS_PROXY", "NO_PROXY":
			env = append(env, kv)
		}
	}
	return env
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
