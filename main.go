// Command showcase serves lab.easlkad.live, a live index of my projects.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Easlkad/showcase/internal/health"
	"github.com/Easlkad/showcase/internal/netcheck"
	"github.com/Easlkad/showcase/internal/site"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address")
	healthcheck := flag.Bool("healthcheck", false, "probe the running server's /healthz and exit (for Docker HEALTHCHECK)")
	isolation := flag.Bool("netcheck", false, "try to reach the home network and the internet, report what is reachable, and exit (0 = isolated)")
	flag.Parse()

	switch {
	case *healthcheck:
		os.Exit(health.Probe(*addr, os.Stderr))
	case *isolation:
		os.Exit(netcheck.Run(os.Stdout, flag.Args()))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := serve(*addr, logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func serve(addr string, logger *slog.Logger) error {
	cfg := site.Config{Version: version, Logger: logger}
	cfg.DemoURLs = map[string]string{}
	if u := os.Getenv("IMPACT_URL"); u != "" {
		cfg.DemoURLs["impact"] = u
	}
	if u := os.Getenv("CONVEYOR_URL"); u != "" {
		cfg.DemoURLs["conveyor"] = u
	}
	if u := os.Getenv("JOBRADAR_URL"); u != "" {
		cfg.DemoURLs["jobradar"] = u
	}
	if u := os.Getenv("RELAY_URL"); u != "" {
		cfg.DemoURLs["relay"] = u
	}
	if u := os.Getenv("THROTTLE_URL"); u != "" {
		cfg.DemoURLs["throttle"] = u
	}
	if u := os.Getenv("QUORUM_URL"); u != "" {
		cfg.DemoURLs["quorum"] = u
	}
	if u := os.Getenv("GATEWAY_URL"); u != "" {
		cfg.DemoURLs["gateway"] = u
	}
	if u := os.Getenv("SETTLE_URL"); u != "" {
		cfg.DemoURLs["settle"] = u
	}
	if u := os.Getenv("RUSH_URL"); u != "" {
		cfg.DemoURLs["rush"] = u
	}
	if u := os.Getenv("PULSE_URL"); u != "" {
		cfg.DemoURLs["pulse"] = u
	}
	handler, err := site.New(cfg)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", addr, "version", version)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
