package egress

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestIsPublic(t *testing.T) {
	tests := map[string]bool{
		"140.82.121.4":        true, // github.com
		"1.1.1.1":             true,
		"2606:4700::1111":     true,
		"192.168.1.132":       false,
		"10.0.1.1":            false,
		"172.17.0.1":          false,
		"127.0.0.1":           false,
		"169.254.169.254":     false, // cloud metadata
		"100.100.1.1":         false, // CGNAT / Tailscale
		"0.0.0.0":             false,
		"255.255.255.255":     false,
		"224.0.0.1":           false,
		"::1":                 false,
		"fe80::1":             false,
		"fd00::1":             false,
		"::ffff:192.168.1.1":  false, // IPv4-mapped private
		"::ffff:140.82.121.4": true,
		"64:ff9b::c0a8:101":   false, // NAT64 of 192.168.1.1
		"2002:c0a8:101::1":    false, // 6to4 of 192.168.1.1
	}
	for s, want := range tests {
		if got := IsPublic(netip.MustParseAddr(s)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestCheck(t *testing.T) {
	p := New(Config{Allow: []string{"github.com", " API.GitHub.com "}})
	ok := []string{"github.com:443", "GitHub.com:443", "github.com.:443", "api.github.com:443"}
	bad := []string{
		"github.com:80", "github.com:22", "github.com", "evil.com:443",
		"gist.github.com:443", "github.com.evil.com:443", "192.168.1.1:443",
		"[::1]:443", "github.com:0443x",
	}
	for _, a := range ok {
		if _, _, err := p.check(a); err != nil {
			t.Errorf("check(%q) = %v, want allowed", a, err)
		}
	}
	for _, a := range bad {
		if _, _, err := p.check(a); err == nil {
			t.Errorf("check(%q) allowed, want denied", a)
		}
	}
}

// echoServer accepts connections on loopback and echoes what it reads.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String()
}

// testProxy routes "allowed.test" to the echo server. public decides
// whether loopback counts as public, to test both sides of the IP check.
func testProxy(t *testing.T, echo string, public bool, mod func(*Config)) *httptest.Server {
	t.Helper()
	ap := netip.MustParseAddrPort(echo)
	cfg := Config{
		Allow: []string{"allowed.test"},
		Ports: []int{int(ap.Port())},
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return []netip.Addr{ap.Addr()}, nil
		},
		Public: func(a netip.Addr) bool { return public && a.IsLoopback() },
	}
	if mod != nil {
		mod(&cfg)
	}
	srv := httptest.NewServer(New(cfg))
	t.Cleanup(srv.Close)
	return srv
}

// connect opens a CONNECT tunnel through the proxy and returns the
// connection and the proxy's status code.
func connect(t *testing.T, proxy, target string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(proxy, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	return c, br, resp.StatusCode
}

func TestTunnel(t *testing.T) {
	echo := echoServer(t)
	srv := testProxy(t, echo, true, nil)
	port := echo[strings.LastIndex(echo, ":"):]

	c, br, status := connect(t, srv.URL, "allowed.test"+port)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	io.WriteString(c, "hello\n")
	line, err := br.ReadString('\n')
	if err != nil || line != "hello\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
}

func TestTunnelRefusesPrivateAddress(t *testing.T) {
	echo := echoServer(t)
	srv := testProxy(t, echo, false, nil) // loopback is not public
	port := echo[strings.LastIndex(echo, ":"):]
	if _, _, status := connect(t, srv.URL, "allowed.test"+port); status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
}

func TestTunnelRefusesOtherHosts(t *testing.T) {
	echo := echoServer(t)
	srv := testProxy(t, echo, true, nil)
	port := echo[strings.LastIndex(echo, ":"):]
	for _, target := range []string{"other.test" + port, echo, "allowed.test:443"} {
		if _, _, status := connect(t, srv.URL, target); status != http.StatusForbidden {
			t.Errorf("CONNECT %s: status = %d, want 403", target, status)
		}
	}
}

func TestByteLimit(t *testing.T) {
	echo := echoServer(t)
	srv := testProxy(t, echo, true, func(c *Config) { c.MaxTunnelBytes = 8 })
	port := echo[strings.LastIndex(echo, ":"):]
	c, br, status := connect(t, srv.URL, "allowed.test"+port)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	io.WriteString(c, strings.Repeat("x", 64))
	got, _ := io.ReadAll(br)
	if len(got) > 8 {
		t.Fatalf("read %d bytes through an 8-byte tunnel", len(got))
	}
}

func TestTunnelLimit(t *testing.T) {
	echo := echoServer(t)
	srv := testProxy(t, echo, true, func(c *Config) { c.MaxTunnels = 1 })
	port := echo[strings.LastIndex(echo, ":"):]
	if _, _, status := connect(t, srv.URL, "allowed.test"+port); status != http.StatusOK {
		t.Fatalf("first tunnel: status = %d", status)
	}
	if _, _, status := connect(t, srv.URL, "allowed.test"+port); status != http.StatusServiceUnavailable {
		t.Fatalf("second tunnel: status = %d, want 503", status)
	}
}

func TestPlainRequests(t *testing.T) {
	srv := httptest.NewServer(New(Config{Allow: []string{"github.com"}}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/healthz: %d", resp.StatusCode)
	}

	// Plain-HTTP proxying: the request line carries an absolute URL.
	c, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "GET http://github.com/healthz HTTP/1.1\r\nHost: github.com\r\n\r\n")
	r, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("absolute-form GET: %d, want 405", r.StatusCode)
	}
}
