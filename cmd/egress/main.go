// Command egress is the allowlist CONNECT proxy that gives the demo
// containers their only way out of the internal network.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Easlkad/showcase/internal/egress"
	"github.com/Easlkad/showcase/internal/health"
)

func main() {
	addr := flag.String("addr", envOr("ADDR", ":3128"), "listen address")
	allow := flag.String("allow", envOr("EGRESS_ALLOW", "github.com,api.github.com"), "comma-separated host names tunnels may be opened to")
	healthcheck := flag.Bool("healthcheck", false, "probe the running proxy's /healthz and exit (for Docker HEALTHCHECK)")
	flag.Parse()

	if *healthcheck {
		os.Exit(health.Probe(*addr, os.Stderr))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	hosts := strings.Split(*allow, ",")
	proxy := egress.New(egress.Config{Allow: hosts, Logger: logger})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           proxy,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", *addr, "allow", hosts)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		logger.Error("proxy stopped", "err", err)
		os.Exit(1)
	case <-ctx.Done():
	}
	// Open tunnels are hijacked connections, which Shutdown does not wait
	// for; they end with the process.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("shutdown", "err", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
