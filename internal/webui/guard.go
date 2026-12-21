package webui

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultBind is where the web UI listens unless web.bind says otherwise.
const DefaultBind = "127.0.0.1:8765"

// IsLoopbackBind reports whether a host:port only accepts connections from
// this computer.
func IsLoopbackBind(bind string) bool {
	host, _, err := net.SplitHostPort(bind)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ErrNeedPassword: a bind reachable from other devices needs a password.
var ErrNeedPassword = errors.New("web.bind is reachable from other devices, but no remote access password is set; run `rdl web password` at the PC first (or bind to 127.0.0.1 and use a tunnel, see docs/TUNNELS.md)")

// CheckStart refuses a non-loopback bind without a password.
func CheckStart(bind string, hasPassword bool) error {
	if _, _, err := net.SplitHostPort(bind); err != nil {
		return fmt.Errorf("web.bind %q must be host:port, e.g. %s", bind, DefaultBind)
	}
	if !IsLoopbackBind(bind) && !hasPassword {
		return ErrNeedPassword
	}
	return nil
}

// tunnelHeaders are set by reverse proxies and tunnels (Cloudflare,
// Tailscale serve, ngrok, nginx...). A browser on this PC never sends them.
var tunnelHeaders = []string{
	"CF-Connecting-IP", "CF-Ray", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-IP",
	"Tailscale-User-Login", "Tailscale-User-Name", "Tailscale-Funnel-Request", "Ngrok-Trace-Id", "Ngrok-Skip-Browser-Warning",
	"X-Forwarded-Proto", "X-Forwarded-Port", "Via",
}

// ViaTunnel reports whether the request came through a proxy or tunnel.
// A header counts when present at all, even empty: a client can send an
// empty one first, and a proxy that appends its own line after it (HAProxy's
// forwardfor) would hide behind Header.Get's first, empty value.
func ViaTunnel(r *http.Request) bool {
	for _, h := range tunnelHeaders {
		if _, ok := r.Header[http.CanonicalHeaderKey(h)]; ok {
			return true
		}
	}
	return false
}

// IsHTTPS reports whether the browser talks HTTPS to us (directly, or to a
// tunnel that says so).
func IsHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ---- one-time login codes ----

// CodeTTL is how long a login link works.
const CodeTTL = 5 * time.Minute

// Codes are single-use login codes (256-bit, 5 minutes).
type Codes struct {
	Now func() time.Time
	mu  sync.Mutex
	m   map[string]loginCode
}

type loginCode struct {
	exp   time.Time
	owner bool
}

func (c *Codes) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Issue returns a new code. owner codes (made for a link opened at the PC)
// start sessions that may change settings.
func (c *Codes) Issue(owner bool) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]loginCode{}
	}
	for k, lc := range c.m {
		if now.After(lc.exp) {
			delete(c.m, k)
		}
	}
	c.m[code] = loginCode{exp: now.Add(CodeTTL), owner: owner}
	return code, nil
}

// Use consumes a code: ok once, if it was issued and has not expired;
// owner says whether it was an at-the-PC code.
func (c *Codes) Use(code string) (ok, owner bool) {
	if code == "" {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	lc, found := c.m[code]
	if !found {
		return false, false
	}
	delete(c.m, code)
	if c.now().After(lc.exp) {
		return false, false
	}
	return true, lc.owner
}

// ---- failed-login backoff ----

// Limiter slows down failed logins per remote address: the first
// FreeFailures are free, then each failure doubles the wait (1 s, 2 s,
// 4 s... up to MaxWait). A success clears it.
type Limiter struct {
	Now          func() time.Time
	FreeFailures int           // default 5
	MaxWait      time.Duration // default 15 min

	mu sync.Mutex
	m  map[string]*failures
}

type failures struct {
	n     int
	until time.Time
	last  time.Time
}

func (l *Limiter) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Wait returns how long key must wait before its next attempt (0 = go).
func (l *Limiter) Wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.m[key]
	if f == nil {
		return 0
	}
	if d := f.until.Sub(l.now()); d > 0 {
		return d
	}
	return 0
}

// Fail records a failed attempt and returns the wait it starts.
func (l *Limiter) Fail(key string) time.Duration {
	free, max := l.FreeFailures, l.MaxWait
	if free <= 0 {
		free = 5
	}
	if max <= 0 {
		max = 15 * time.Minute
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*failures{}
	}
	for k, f := range l.m {
		if now.Sub(f.last) > 24*time.Hour {
			delete(l.m, k)
		}
	}
	f := l.m[key]
	if f == nil {
		f = &failures{}
		l.m[key] = f
	}
	f.n++
	f.last = now
	if f.n <= free {
		return 0
	}
	wait := max
	if shift := f.n - free - 1; shift < 20 {
		if d := time.Second << shift; d < max {
			wait = d
		}
	}
	f.until = now.Add(wait)
	return wait
}

// Success forgets key's failures.
func (l *Limiter) Success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

// remoteKey is the rate-limit key: the remote IP. Behind a tunnel every
// browser arrives from the tunnel's address and shares one budget; that
// only slows an attacker down more (the owner can still use a login link
// at the PC).
func remoteKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// One IPv6 client usually owns a whole /64: count it as one address,
	// or it could rotate addresses to reset its budget.
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return host
}
