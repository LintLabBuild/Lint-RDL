package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// AtPC decides, per request, whether settings may change: only a browser
// on this PC itself (loopback, no tunnel header, a local host name).
func TestAtPC(t *testing.T) {
	h := &Handler{Bind: "127.0.0.1:8765", Hosts: []string{"rdl.example.ts.net", "rdl.example.com"}}
	mk := func(remote, host string, hdr ...string) *http.Request {
		r := httptest.NewRequest("GET", "/session", nil)
		r.RemoteAddr, r.Host = remote, host
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		return r
	}
	type tc struct {
		name string
		r    *http.Request
		want bool
	}
	cases := []tc{
		{"loopback, localhost", mk("127.0.0.1:50000", "localhost:8765"), true},
		{"loopback, 127.0.0.1", mk("127.0.0.1:50000", "127.0.0.1:8765"), true},
		{"loopback v6, [::1]", mk("[::1]:50000", "[::1]:8765"), true},
		{"other loopback address", mk("127.0.0.2:50000", "127.0.0.1:8765"), true},
		{"tunnel host name", mk("127.0.0.1:50000", "rdl.example.ts.net"), false},
		{"tunnel host name, other case", mk("127.0.0.1:50000", "RDL.example.COM"), false},
		{"unknown host name", mk("127.0.0.1:50000", "evil.example"), false},
		{"empty host", mk("127.0.0.1:50000", ""), false},
		{"LAN address", mk("192.168.1.20:50000", "127.0.0.1:8765"), false},
		{"Tailscale address", mk("100.101.102.103:50000", "127.0.0.1:8765"), false},
		{"bad remote address", mk("garbage", "127.0.0.1:8765"), false},
	}
	for _, hd := range tunnelHeaders {
		cases = append(cases, tc{"header " + hd, mk("127.0.0.1:50000", "127.0.0.1:8765", hd, "1"), false})
	}
	for _, c := range cases {
		if got := AtPC(c.r, h); got != c.want {
			t.Errorf("%s: AtPC = %v, want %v", c.name, got, c.want)
		}
	}
	// A loopback bind host other than 127.0.0.1 counts; a LAN bind host
	// (reachable from other devices) does not.
	if !AtPC(mk("127.0.0.1:1", "127.0.0.5:8765"), &Handler{Bind: "127.0.0.5:8765"}) {
		t.Error("loopback bind host not at the PC")
	}
	if AtPC(mk("127.0.0.1:1", "192.168.1.20:8765"), &Handler{Bind: "192.168.1.20:8765"}) {
		t.Error("LAN bind host counted as at the PC")
	}
}

// GET /session tells the page, per request, whether it is at the PC; the
// same session through a tunnel is remote.
func TestSessionAtPC(t *testing.T) {
	f := newFx(t)
	f.setTestPassword(t, "correct horse battery")
	c, _ := f.login(t)
	get := func(mod func(*http.Request)) string {
		r := req("GET", "/session", "")
		r.RemoteAddr = "127.0.0.1:50000"
		r.AddCookie(c)
		mod(r)
		return f.do(r).Body.String()
	}
	if b := get(func(*http.Request) {}); !strings.Contains(b, `"at_pc":true`) {
		t.Errorf("local: %s", b)
	}
	if b := get(func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") }); !strings.Contains(b, `"at_pc":false`) {
		t.Errorf("tunnel: %s", b)
	}
	if b := get(func(r *http.Request) { r.Host = "rdl.example.ts.net" }); !strings.Contains(b, `"at_pc":false`) {
		t.Errorf("tunnel host: %s", b)
	}
}

// A tunnel header counts even when empty or when a proxy appended its own
// value after an empty one the client sent (HAProxy's forwardfor adds a
// second header line): Header.Get would only see the empty first value.
func TestAtPCEmptyTunnelHeader(t *testing.T) {
	h := &Handler{Bind: "127.0.0.1:8765"}
	for _, hd := range tunnelHeaders {
		r := httptest.NewRequest("GET", "/session", nil)
		r.RemoteAddr, r.Host = "127.0.0.1:50000", "localhost:8765"
		r.Header[http.CanonicalHeaderKey(hd)] = []string{""}
		if AtPC(r, h) {
			t.Errorf("empty %s: at the PC", hd)
		}
		r.Header[http.CanonicalHeaderKey(hd)] = []string{"", "203.0.113.9"}
		if AtPC(r, h) {
			t.Errorf("%s with an empty first value: at the PC", hd)
		}
	}
}
