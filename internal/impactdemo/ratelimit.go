package impactdemo

import (
	"crypto/sha256"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// limiter allows Max events per Window for each key. Keys are hashes of
// client IPs: the demo keeps no IP, not even in memory, and logs none.
type limiter struct {
	Max    int
	Window time.Duration

	mu     sync.Mutex
	events map[[16]byte][]time.Time
	now    func() time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{Max: max, Window: window, events: map[[16]byte][]time.Time{}, now: time.Now}
}

// Allow records an event for ip and reports whether it is within the limit.
func (l *limiter) Allow(ip string) bool {
	sum := sha256.Sum256([]byte(ip))
	var key [16]byte
	copy(key[:], sum[:])

	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.Window)
	// Keep the map small: drop keys whose events have all expired.
	if len(l.events) > 10000 {
		for k, ev := range l.events {
			if len(ev) == 0 || !ev[len(ev)-1].After(cutoff) {
				delete(l.events, k)
			}
		}
	}
	ev := l.events[key]
	i := 0
	for i < len(ev) && !ev[i].After(cutoff) {
		i++
	}
	ev = ev[i:]
	if len(ev) >= l.Max {
		l.events[key] = ev
		return false
	}
	l.events[key] = append(ev, now)
	return true
}

// clientIP returns the visitor's IP. Behind Cloudflare and Traefik the
// socket peer is the proxy, so header names the header the edge sets
// (CF-Connecting-IP). It must only be trusted when every request comes
// through that edge.
func clientIP(r *http.Request, header string) string {
	if header != "" {
		if v := strings.TrimSpace(r.Header.Get(header)); v != "" {
			if i := strings.IndexByte(v, ','); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
			return v
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
