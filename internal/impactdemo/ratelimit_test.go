package impactdemo

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newLimiter(2, time.Minute)
	l.now = func() time.Time { return now }

	if !l.Allow("1.2.3.4") || !l.Allow("1.2.3.4") {
		t.Fatal("first two events should be allowed")
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("third event in the window should be refused")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("another IP has its own budget")
	}
	now = now.Add(61 * time.Second)
	if !l.Allow("1.2.3.4") {
		t.Fatal("the window should have moved on")
	}
	for k := range l.events {
		if string(k[:]) == "1.2.3.4" {
			t.Fatal("raw IPs must not be kept")
		}
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:1234"
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := clientIP(r, ""); got != "10.0.0.5" {
		t.Errorf("without a trusted header: %q", got)
	}
	if got := clientIP(r, "CF-Connecting-IP"); got != "203.0.113.9" {
		t.Errorf("with a trusted header: %q", got)
	}
	r.Header.Del("CF-Connecting-IP")
	if got := clientIP(r, "CF-Connecting-IP"); got != "10.0.0.5" {
		t.Errorf("trusted header missing: %q", got)
	}
}
