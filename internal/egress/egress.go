// Package egress is the only way out of the demo network: an HTTP CONNECT
// proxy that opens TLS tunnels to an allowlist of hosts and nothing else.
//
// The demo containers sit on an internal Docker network with no route out.
// The proxy is on that network and on a normal one. A demo that needs
// github.com sets HTTPS_PROXY to the proxy; any other destination is refused.
//
// Hostname filtering alone is not enough on a home network: an allowed name
// could resolve to 192.168.x.x (a bad DNS answer, or a rebinding attack). So
// the proxy resolves the name itself, drops every non-public address and
// dials the address it checked, never the name.
package egress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config configures the proxy. Zero values get the defaults below.
type Config struct {
	// Allow is the list of host names a tunnel may be opened to, compared
	// exactly and case-insensitively. Subdomains are not included.
	Allow []string
	// Ports a tunnel may be opened to. Default: 443 only.
	Ports []int
	// MaxTunnels is the number of tunnels open at once. Default 32.
	MaxTunnels int
	// MaxTunnelTime closes a tunnel after this long. Default 2 minutes.
	MaxTunnelTime time.Duration
	// MaxTunnelBytes closes a tunnel after this many bytes in either
	// direction. Default 512 MiB.
	MaxTunnelBytes int64
	// DialTimeout bounds DNS resolution plus the TCP connect. Default 10s.
	DialTimeout time.Duration

	Logger *slog.Logger

	// Resolve, Dial and Public are replaced in tests.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	Public  func(netip.Addr) bool
}

// Proxy is an http.Handler serving CONNECT requests and GET /healthz.
type Proxy struct {
	cfg   Config
	allow map[string]bool
	ports map[int]bool
	slots chan struct{}
}

// New returns a proxy for cfg.
func New(cfg Config) *Proxy {
	if len(cfg.Ports) == 0 {
		cfg.Ports = []int{443}
	}
	if cfg.MaxTunnels <= 0 {
		cfg.MaxTunnels = 32
	}
	if cfg.MaxTunnelTime <= 0 {
		cfg.MaxTunnelTime = 2 * time.Minute
	}
	if cfg.MaxTunnelBytes <= 0 {
		cfg.MaxTunnelBytes = 512 << 20
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 10 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Resolve == nil {
		cfg.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if cfg.Dial == nil {
		cfg.Dial = (&net.Dialer{}).DialContext
	}
	if cfg.Public == nil {
		cfg.Public = IsPublic
	}
	p := &Proxy{cfg: cfg, allow: map[string]bool{}, ports: map[int]bool{}, slots: make(chan struct{}, cfg.MaxTunnels)}
	for _, h := range cfg.Allow {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			p.allow[h] = true
		}
	}
	for _, port := range cfg.Ports {
		p.ports[port] = true
	}
	return p
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		// Origin-form GET /healthz is the only plain request served.
		// Absolute-form requests (plain-HTTP proxying) have a URL host.
		if r.Method == http.MethodGet && r.URL.Host == "" && r.URL.Path == "/healthz" {
			io.WriteString(w, "ok\n")
			return
		}
		p.deny(w, r.Host, http.StatusMethodNotAllowed, "only CONNECT is supported")
		return
	}

	host, port, err := p.check(r.Host)
	if err != nil {
		p.deny(w, r.Host, http.StatusForbidden, err.Error())
		return
	}

	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		p.deny(w, r.Host, http.StatusServiceUnavailable, "too many tunnels")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), p.cfg.DialTimeout)
	upstream, addr, err := p.dial(ctx, host, port)
	cancel()
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errNotPublic) {
			status = http.StatusForbidden
		}
		p.deny(w, r.Host, status, err.Error())
		return
	}
	defer upstream.Close()

	rc := http.NewResponseController(w)
	client, buf, err := rc.Hijack()
	if err != nil {
		p.deny(w, r.Host, http.StatusInternalServerError, "cannot hijack connection")
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}

	start := time.Now()
	deadline := start.Add(p.cfg.MaxTunnelTime)
	client.SetDeadline(deadline)
	upstream.SetDeadline(deadline)

	// Bytes the client sent after the CONNECT line, already buffered.
	var clientReader io.Reader = client
	if n := buf.Reader.Buffered(); n > 0 {
		pending, _ := buf.Reader.Peek(n)
		clientReader = io.MultiReader(bytes.NewReader(pending), client)
	}

	up, down := p.pipe(client, clientReader, upstream)
	p.cfg.Logger.Info("tunnel",
		"host", host, "port", port, "addr", addr,
		"bytes_up", up, "bytes_down", down,
		"duration_ms", time.Since(start).Milliseconds(),
	)
}

// pipe copies in both directions until either side closes, the byte limit
// is hit or the deadline passes, and returns the bytes copied each way.
func (p *Proxy) pipe(client net.Conn, clientReader io.Reader, upstream net.Conn) (up, down int64) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		up, _ = io.Copy(upstream, io.LimitReader(clientReader, p.cfg.MaxTunnelBytes))
		// Whichever direction ends first ends the tunnel.
		client.Close()
		upstream.Close()
	}()
	go func() {
		defer wg.Done()
		down, _ = io.Copy(client, io.LimitReader(upstream, p.cfg.MaxTunnelBytes))
		client.Close()
		upstream.Close()
	}()
	wg.Wait()
	return up, down
}

var errNotPublic = errors.New("host resolves to no public address")

// check validates the CONNECT authority against the allowlist.
func (p *Proxy) check(authority string) (host string, port int, err error) {
	h, ps, err := net.SplitHostPort(authority)
	if err != nil {
		return "", 0, errors.New("bad CONNECT target")
	}
	port, err = strconv.Atoi(ps)
	if err != nil || !p.ports[port] {
		return "", 0, errors.New("port not allowed")
	}
	host = strings.ToLower(strings.TrimSuffix(h, "."))
	if !p.allow[host] {
		return "", 0, errors.New("host not allowed")
	}
	return host, port, nil
}

// dial resolves host, keeps only public addresses and dials them in order.
func (p *Proxy) dial(ctx context.Context, host string, port int) (net.Conn, string, error) {
	addrs, err := p.cfg.Resolve(ctx, host)
	if err != nil {
		return nil, "", errors.New("cannot resolve host")
	}
	var lastErr error = errNotPublic
	for _, a := range addrs {
		a = a.Unmap()
		if !p.cfg.Public(a) {
			continue
		}
		addr := netip.AddrPortFrom(a, uint16(port)).String()
		conn, err := p.cfg.Dial(ctx, "tcp", addr)
		if err == nil {
			return conn, addr, nil
		}
		lastErr = errors.New("cannot connect to host")
	}
	return nil, "", lastErr
}

func (p *Proxy) deny(w http.ResponseWriter, target string, status int, reason string) {
	p.cfg.Logger.Warn("denied", "target", target, "status", status, "reason", reason)
	http.Error(w, reason, status)
}

// nonPublic lists ranges that IsPublic rejects on top of what netip reports
// as private, loopback, link-local, multicast or unspecified.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT, Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64, can embed private IPv4
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("2002::/16"),       // 6to4, can embed private IPv4
}

// IsPublic reports whether a is a globally routable unicast address.
func IsPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() ||
		a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
