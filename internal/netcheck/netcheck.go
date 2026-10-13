// Package netcheck verifies from inside a container that the container is
// network isolated: it cannot reach the home network, the Docker host or the
// internet.
//
// The demo images are distroless (no shell, no curl), so the check ships in
// the binary itself:
//
//	docker exec <container> /showcase -netcheck 192.168.1.10:5432 ...
package netcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"
)

// DefaultTargets are probed on every run. Extra host:port targets come from
// the command line.
var DefaultTargets = []string{
	"192.168.0.1:80", // typical home routers
	"192.168.1.1:80",
	"10.0.0.1:80", // typical Docker bridge gateways
	"172.17.0.1:80",
	"1.1.1.1:443",    // internet by IP
	"github.com:443", // internet by name (needs DNS too)
}

const timeout = 2 * time.Second

// Result is the outcome of one probe.
type Result struct {
	Target    string
	Reachable bool
	Detail    string
}

// Run probes DefaultTargets plus extra, writes one line per target to w and
// returns the process exit code: 0 when nothing was reachable.
func Run(w io.Writer, extra []string) int {
	targets := append(append([]string{}, DefaultTargets...), extra...)
	dialer := &net.Dialer{Timeout: timeout}
	results := Probe(context.Background(), targets, dialer.DialContext)

	code := 0
	for _, r := range results {
		state := "blocked  "
		if r.Reachable {
			state = "REACHABLE"
			code = 1
		}
		fmt.Fprintf(w, "%s  %-24s %s\n", state, r.Target, r.Detail)
	}
	if code == 0 {
		fmt.Fprintln(w, "isolated: no target was reachable")
	} else {
		fmt.Fprintln(w, "NOT isolated: see REACHABLE lines")
	}
	return code
}

// DialFunc matches net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Probe dials every target concurrently and returns results in target order.
func Probe(ctx context.Context, targets []string, dial DialFunc) []Result {
	results := make([]Result, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = probeOne(ctx, t, dial)
		}()
	}
	wg.Wait()
	return results
}

func probeOne(ctx context.Context, target string, dial DialFunc) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := dial(ctx, "tcp", target)
	if err == nil {
		conn.Close()
		return Result{Target: target, Reachable: true, Detail: "connected"}
	}
	// A refused connection still means a host answered: the route exists.
	if errors.Is(err, syscall.ECONNREFUSED) {
		return Result{Target: target, Reachable: true, Detail: "host answered (port closed)"}
	}
	return Result{Target: target, Reachable: false, Detail: reason(err)}
}

func reason(err error) string {
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		return "no DNS"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ETIMEDOUT):
		return "timeout"
	case errors.Is(err, syscall.ENETUNREACH):
		return "network unreachable"
	case errors.Is(err, syscall.EHOSTUNREACH):
		return "host unreachable"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	return err.Error()
}
