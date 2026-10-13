package netcheck

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestProbeClassifiesErrors(t *testing.T) {
	dial := func(_ context.Context, _, addr string) (net.Conn, error) {
		switch addr {
		case "open:1":
			c1, c2 := net.Pipe()
			c2.Close()
			return c1, nil
		case "refused:1":
			return nil, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
		case "unreach:1":
			return nil, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}
		case "nodns:1":
			return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "nodns"}}
		default:
			return nil, context.DeadlineExceeded
		}
	}

	got := Probe(context.Background(), []string{"open:1", "refused:1", "unreach:1", "nodns:1", "slow:1"}, dial)
	want := []Result{
		{"open:1", true, "connected"},
		{"refused:1", true, "host answered (port closed)"},
		{"unreach:1", false, "network unreachable"},
		{"nodns:1", false, "no DNS"},
		{"slow:1", false, "timeout"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("result %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRunReportsLocalListenerAsReachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	saved := DefaultTargets
	DefaultTargets = nil
	defer func() { DefaultTargets = saved }()

	var out bytes.Buffer
	if code := Run(&out, []string{ln.Addr().String()}); code != 1 {
		t.Fatalf("exit code = %d, want 1\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "REACHABLE") {
		t.Errorf("output lacks REACHABLE:\n%s", out.String())
	}
}

func TestReasonFallsBackToErrorText(t *testing.T) {
	if got := reason(errors.New("boom")); got != "boom" {
		t.Errorf("reason = %q", got)
	}
}
