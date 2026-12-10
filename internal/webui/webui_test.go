package webui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// clock is a settable test clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

const testOrigin = "http://127.0.0.1:8765"

type fx struct {
	h    *Handler
	api  *api.Server
	clk  *clock
	pw   *Passwords
	logs *strings.Builder
}

func newFx(t *testing.T) *fx {
	clk := &clock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	sessions := &api.Sessions{Now: clk.Now}
	j, err := state.OpenJournal(filepath.Join(t.TempDir(), "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := engine.New(engine.Options{URLPolicy: &policy.URLPolicy{}, Paths: &policy.PathPolicy{Roots: []string{t.TempDir()}}, Journal: j, Disk: &policy.DiskGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	a := &api.Server{D: &command.Dispatcher{M: m}, Auth: []api.Authenticator{api.SessionAuth{Store: sessions, Owner: api.WebOwner}},
		NoStop: true, Heartbeat: 50 * time.Millisecond}
	pw := &Passwords{Path: filepath.Join(t.TempDir(), PasswordFile)}
	logs := &strings.Builder{}
	var mu sync.Mutex
	h := &Handler{Bind: "127.0.0.1:8765", Hosts: []string{"rdl.example.ts.net"}, API: a, Sessions: sessions,
		Codes: &Codes{Now: clk.Now}, Passwords: pw, Limiter: &Limiter{Now: clk.Now},
		Logf: func(f string, x ...any) { mu.Lock(); defer mu.Unlock(); logs.WriteString(strings.TrimSpace(f) + "\n") }}
	return &fx{h: h, api: a, clk: clk, pw: pw, logs: logs}
}

// setTestPassword stores a cheap hash (tests don't need 600 000 rounds).
func (f *fx) setTestPassword(t *testing.T, pw string) {
	h, err := hashWith(pw, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.pw.Path, []byte(h+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fx) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func req(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if !strings.HasPrefix(target, "http") {
		r.Host = "127.0.0.1:8765"
	}
	if method == http.MethodPost {
		r.Header.Set("Origin", testOrigin)
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

// login signs in with a fresh login link and returns the session cookie
// and CSRF token.
func (f *fx) login(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	link, err := f.h.LoginLink("")
	if err != nil {
		t.Fatal(err)
	}
	w := f.do(codeReq(link))
	if w.Code != 200 {
		t.Fatalf("login link: %d %s", w.Code, w.Body)
	}
	var c *http.Cookie
	for _, x := range w.Result().Cookies() {
		if x.Name == api.SessionCookie {
			c = x
		}
	}
	if c == nil {
		t.Fatal("no session cookie")
	}
	ss, ok := f.h.Sessions.Get(c.Value)
	if !ok {
		t.Fatal("session not stored")
	}
	return c, ss.CSRF
}

// codeReq is the POST the sign-in page sends for a login link.
func codeReq(link string) *http.Request {
	i := strings.Index(link, "/login?code=")
	return req("POST", link[:i]+"/login", `{"code":"`+link[i+len("/login?code="):]+`"}`)
}

func cmdReq(c *http.Cookie, csrf string) *http.Request {
	r := req("POST", "/v1/command", `{"name":"whoami"}`)
	if c != nil {
		r.AddCookie(c)
	}
	if csrf != "" {
		r.Header.Set(api.HeaderCSRF, csrf)
	}
	return r
}

func TestLoginCodeSingleUseAndExpiry(t *testing.T) {
	f := newFx(t)
	link, err := f.h.LoginLink("")
	if err != nil || !strings.HasPrefix(link, "http://127.0.0.1:8765/login?code=") {
		t.Fatalf("link %q %v", link, err)
	}
	if code := link[strings.Index(link, "code=")+5:]; len(code) < 43 {
		t.Fatalf("code too short: %q", code)
	}
	// Opening the link only shows the page: previews can't use it up.
	for i := 0; i < 2; i++ {
		if w := f.do(req("GET", link, "")); w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("GET of the link: %d %v", w.Code, w.Header())
		}
	}
	if w := f.do(codeReq(link)); w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), api.SessionCookie) {
		t.Fatalf("first use: %d", w.Code)
	}
	if w := f.do(codeReq(link)); w.Code != 401 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("second use accepted: %d", w.Code)
	}
	// Expired after 5 minutes.
	link2, _ := f.h.LoginLink("")
	f.clk.Add(CodeTTL + time.Second)
	if w := f.do(codeReq(link2)); w.Code != 401 {
		t.Fatalf("expired code accepted: %d", w.Code)
	}
	// A made-up code fails.
	if w := f.do(codeReq("/login?code=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")); w.Code != 401 {
		t.Fatalf("unknown code: %d", w.Code)
	}
	// Links: an unspecified bind becomes 127.0.0.1; tunnel hosts must be
	// listed and get https.
	h := &Handler{Bind: "0.0.0.0:9000", Hosts: []string{"rdl.example.ts.net"}}
	if l, _ := h.LoginLink(""); !strings.HasPrefix(l, "http://127.0.0.1:9000/login?code=") {
		t.Fatalf("0.0.0.0 link: %s", l)
	}
	if l, _ := h.LoginLink("RDL.example.ts.net"); !strings.HasPrefix(l, "https://rdl.example.ts.net/login?code=") {
		t.Fatalf("tunnel link: %s", l)
	}
	if _, err := h.LoginLink("evil.example"); err == nil {
		t.Fatal("link for a host outside web.hosts")
	}
	if strings.Contains(f.logs.String(), link[strings.Index(link, "code=")+5:]) {
		t.Fatal("a login code was logged")
	}
}

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(h, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || parts[1] != "600000" {
		t.Fatalf("hash format: %s", h)
	}
	if Iterations < 600_000 {
		t.Fatal("too few iterations")
	}
	if !VerifyPassword("correct horse battery", h) {
		t.Fatal("right password refused")
	}
	if VerifyPassword("correct horse batterY", h) || VerifyPassword("", h) {
		t.Fatal("wrong password accepted")
	}
	h2, _ := hashWith("correct horse battery", 1000)
	if h2 == h || strings.Split(h2, "$")[2] == parts[2] {
		t.Fatal("salt is not random")
	}
	// Tampered or broken hashes never verify (and never panic). The hash
	// part is changed in its FIRST character: every bit of it counts. (The
	// last base64 character carries unused bits, so changing only the end
	// sometimes decoded to the same hash and made this test flaky.)
	h2parts := strings.Split(h2, "$")
	first := "A"
	if h2parts[3][0] == 'A' {
		first = "B"
	}
	flipped := strings.Join([]string{h2parts[0], h2parts[1], h2parts[2], first + h2parts[3][1:]}, "$")
	for _, bad := range []string{"", "plain", "pbkdf2-sha256$0$AAAA$AAAA", "pbkdf2-sha256$1000$!!$AAAA",
		"md5$1000$" + parts[2] + "$" + parts[3], strings.Replace(h2, "$1000$", "$1001$", 1),
		flipped, h2[:len(h2)-10]} {
		if VerifyPassword("correct horse battery", bad) {
			t.Fatalf("broken hash verified: %q", bad)
		}
	}

	// The store: hash only, 0600, short passwords refused, clear works.
	dir := t.TempDir()
	p := NewPasswords(dir)
	if p.IsSet() || p.Check("anything") {
		t.Fatal("password set before Set")
	}
	if err := p.Set("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if err := p.Set("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, PasswordFile))
	if strings.Contains(string(b), "horse") || !strings.HasPrefix(string(b), "pbkdf2-sha256$600000$") {
		t.Fatalf("file: %s", b)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p.Path); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode().Perm())
		}
	}
	if !p.IsSet() || !p.Check("correct horse battery") || p.Check("wrong") {
		t.Fatal("store check")
	}
	if err := p.Clear(); err != nil || p.IsSet() {
		t.Fatal("clear")
	}
}

func TestRefuseNonLoopbackWithoutPassword(t *testing.T) {
	for _, b := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765", "127.0.0.2:1"} {
		if err := CheckStart(b, false); err != nil {
			t.Errorf("%s refused: %v", b, err)
		}
	}
	for _, b := range []string{"0.0.0.0:8765", "[::]:8765", "100.64.1.2:8765", "192.168.1.5:8765", ":8765"} {
		if err := CheckStart(b, false); err != ErrNeedPassword {
			t.Errorf("%s without a password: %v", b, err)
		}
		if err := CheckStart(b, true); err != nil {
			t.Errorf("%s with a password: %v", b, err)
		}
	}
	if err := CheckStart("nonsense", true); err == nil {
		t.Error("bad bind accepted")
	}
}

func TestHostAllowlist(t *testing.T) {
	f := newFx(t)
	for _, host := range []string{"127.0.0.1:8765", "localhost:8765", "LOCALHOST", "[::1]:8765", "rdl.example.ts.net"} {
		r := req("GET", "/login", "")
		r.Host = host
		if w := f.do(r); w.Code != 200 {
			t.Errorf("Host %s: %d", host, w.Code)
		}
	}
	// DNS rebinding: a foreign name pointing at 127.0.0.1 is refused,
	// on every route, before anything else happens.
	for _, p := range []string{"/", "/login", "/app.js", "/v1/events", "/session"} {
		r := req("GET", p, "")
		r.Host = "evil.example:8765"
		if w := f.do(r); w.Code != http.StatusMisdirectedRequest {
			t.Errorf("evil Host on %s: %d", p, w.Code)
		}
	}
	r := req("GET", "/login", "")
	r.Host = ""
	if w := f.do(r); w.Code != http.StatusMisdirectedRequest {
		t.Errorf("empty Host: %d", w.Code)
	}
	// 0.0.0.0 is a bind address, never a valid Host.
	h := &Handler{Bind: "0.0.0.0:8765"}
	if h.HostAllowed("0.0.0.0:8765") || !h.HostAllowed("127.0.0.1:8765") {
		t.Error("0.0.0.0 handling")
	}
	h = &Handler{Bind: "100.64.1.2:8765"}
	if !h.HostAllowed("100.64.1.2:8765") || h.HostAllowed("100.64.1.3:8765") {
		t.Error("bind host handling")
	}
}

func TestOriginAndCSRF(t *testing.T) {
	f := newFx(t)
	c, csrf := f.login(t)

	if w := f.do(cmdReq(c, csrf)); w.Code != 200 || !strings.Contains(w.Body.String(), "web:owner") {
		t.Fatalf("good request: %d %s", w.Code, w.Body)
	}
	noOrigin := cmdReq(c, csrf)
	noOrigin.Header.Del("Origin")
	foreign := cmdReq(c, csrf)
	foreign.Header.Set("Origin", "https://evil.example")
	otherPort := cmdReq(c, csrf)
	otherPort.Header.Set("Origin", "http://127.0.0.1:3000")
	nullOrigin := cmdReq(c, csrf)
	nullOrigin.Header.Set("Origin", "null")
	for name, r := range map[string]*http.Request{"no Origin": noOrigin, "foreign Origin": foreign, "other port": otherPort,
		"null Origin": nullOrigin, "no CSRF": cmdReq(c, ""), "wrong CSRF": cmdReq(c, strings.Repeat("0", 64))} {
		if w := f.do(r); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// The authenticator itself also wants the token (defence in depth).
	r := req("POST", "/v1/command", "{}")
	r.AddCookie(c)
	if _, ok := (api.SessionAuth{Store: f.h.Sessions, Owner: api.WebOwner}).Authenticate(r); ok {
		t.Error("SessionAuth accepted a POST without CSRF")
	}
	// Login and logout from another site are refused too.
	lr := req("POST", "/login", `{"password":"x"}`)
	lr.Header.Set("Origin", "https://evil.example")
	if w := f.do(lr); w.Code != http.StatusForbidden {
		t.Errorf("foreign login: %d", w.Code)
	}
	lo := req("POST", "/logout", "")
	lo.AddCookie(c)
	if w := f.do(lo); w.Code != http.StatusForbidden {
		t.Errorf("logout without CSRF: %d", w.Code)
	}
	lo.Header.Set(api.HeaderCSRF, csrf)
	if w := f.do(lo); w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("logout: %d %s", w.Code, w.Header())
	}
	if w := f.do(cmdReq(c, csrf)); w.Code != 401 {
		t.Errorf("after logout: %d", w.Code)
	}
}

func TestSessionCookieFlags(t *testing.T) {
	f := newFx(t)
	link, _ := f.h.LoginLink("")
	w := f.do(codeReq(link))
	sc := w.Header().Get("Set-Cookie")
	for _, want := range []string{api.SessionCookie + "=", "HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(sc, want) {
			t.Errorf("cookie %q lacks %s", sc, want)
		}
	}
	if strings.Contains(sc, "Secure") {
		t.Errorf("Secure on plain http: %s", sc)
	}
	val := strings.TrimPrefix(strings.SplitN(sc, ";", 2)[0], api.SessionCookie+"=")
	if len(val) != 64 {
		t.Errorf("session id is not 256 bits of hex: %q", val)
	}
	// HTTPS directly, or a tunnel saying so: Secure.
	link, _ = f.h.LoginLink("")
	r := codeReq(strings.Replace(link, "http://", "https://", 1))
	if w := f.do(r); !strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("TLS: %s", w.Header().Get("Set-Cookie"))
	}
	// (a tunnel needs a password; without one it is refused, see
	// TestTunnelHeaders)
	f.setTestPassword(t, "correct horse battery")
	link, _ = f.h.LoginLink("")
	r = codeReq(link)
	r.Header.Set("X-Forwarded-Proto", "https")
	if w := f.do(r); !strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("X-Forwarded-Proto https: %s", w.Header().Get("Set-Cookie"))
	}
}

func TestSessionExpiry(t *testing.T) {
	f := newFx(t)
	c, csrf := f.login(t)
	// Used every 11 hours: stays alive up to the absolute limit of 7 days.
	for i := 0; i < 15; i++ {
		f.clk.Add(11 * time.Hour)
		if w := f.do(cmdReq(c, csrf)); w.Code != 200 {
			t.Fatalf("active session expired after %d h: %d", (i+1)*11, w.Code)
		}
	}
	f.clk.Add(4 * time.Hour) // 169 h > 7 days
	if w := f.do(cmdReq(c, csrf)); w.Code != 401 {
		t.Fatalf("session older than 7 days still works: %d", w.Code)
	}
	// Idle for more than 12 hours: gone.
	c, csrf = f.login(t)
	f.clk.Add(12*time.Hour + time.Second)
	if w := f.do(cmdReq(c, csrf)); w.Code != 401 {
		t.Fatalf("idle session still works: %d", w.Code)
	}
	g := req("GET", "/", "")
	g.AddCookie(c)
	if w := f.do(g); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("expired session on /: %d", w.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	f := newFx(t)
	f.setTestPassword(t, "correct horse battery")
	try := func(pw, ip string) *httptest.ResponseRecorder {
		r := req("POST", "/login", `{"password":"`+pw+`"}`)
		r.RemoteAddr = ip + ":5000"
		return f.do(r)
	}
	for i := 0; i < 5; i++ {
		if w := try("wrong", "10.0.0.1"); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i+1, w.Code)
		}
	}
	if w := try("wrong", "10.0.0.1"); w.Code != 401 {
		t.Fatalf("6th attempt: %d", w.Code) // counted, starts a 1 s wait
	}
	w := try("correct horse battery", "10.0.0.1")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("not throttled: %d", w.Code)
	}
	// Another address is not affected.
	if w := try("correct horse battery", "10.0.0.2"); w.Code != 200 {
		t.Fatalf("other address: %d", w.Code)
	}
	// Backoff doubles.
	f.clk.Add(1100 * time.Millisecond)
	try("wrong", "10.0.0.1")
	if d := f.h.Limiter.Wait("10.0.0.1"); d < 1500*time.Millisecond || d > 2*time.Second {
		t.Fatalf("second wait %v", d)
	}
	// Bad login links count too.
	f.clk.Add(3 * time.Second)
	r := codeReq("/login?code=nope")
	r.RemoteAddr = "10.0.0.1:1"
	if w := f.do(r); w.Code != 401 {
		t.Fatalf("bad code: %d", w.Code)
	}
	if f.h.Limiter.Wait("10.0.0.1") < 3*time.Second {
		t.Fatal("a bad code did not count as a failure")
	}
	// After the wait, the right password works and clears the record.
	f.clk.Add(10 * time.Second)
	if w := try("correct horse battery", "10.0.0.1"); w.Code != 200 {
		t.Fatalf("after waiting: %d", w.Code)
	}
	if try("wrong", "10.0.0.1"); f.h.Limiter.Wait("10.0.0.1") != 0 {
		t.Fatal("success did not reset the counter")
	}
	// The cap.
	l := &Limiter{Now: f.clk.Now}
	var last time.Duration
	for i := 0; i < 40; i++ {
		last = l.Fail("x")
	}
	if last != 15*time.Minute {
		t.Fatalf("cap %v", last)
	}
	if strings.Contains(f.logs.String(), "horse") {
		t.Fatal("password logged")
	}
}

func TestSecurityHeadersEverywhere(t *testing.T) {
	f := newFx(t)
	c, _ := f.login(t)
	cases := []struct {
		path, host string
		auth       bool
		code       int
		ctype      string
	}{
		{"/", "", true, 200, "text/html"},
		{"/", "", false, 303, ""},
		{"/login", "", false, 200, "text/html"},
		{"/app.js", "", false, 200, "text/javascript"},
		{"/app.css", "", false, 200, "text/css"},
		{"/theme.css", "", false, 200, "text/css"},
		{"/login.js", "", false, 200, "text/javascript"},
		{"/icon.svg", "", false, 200, "image/svg+xml"},
		{"/nope", "", false, 404, ""},
		{"/../webui.go", "", false, 404, ""},
		{"/v1/health", "", false, 401, ""},
		{"/v1/health", "", true, 200, "application/json"},
		{"/login", "evil.example", false, 421, ""},
	}
	for _, tc := range cases {
		r := req("GET", tc.path, "")
		if tc.host != "" {
			r.Host = tc.host
		}
		if tc.auth {
			r.AddCookie(c)
		}
		w := f.do(r)
		if w.Code != tc.code {
			t.Errorf("%s: %d, want %d", tc.path, w.Code, tc.code)
		}
		hd := w.Header()
		csp := hd.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "frame-ancestors 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %s", tc.path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe") || strings.Contains(csp, "http") {
			t.Errorf("%s: CSP allows too much: %s", tc.path, csp)
		}
		if hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Referrer-Policy") != "no-referrer" || hd.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: headers %v", tc.path, hd)
		}
		if tc.ctype != "" && !strings.HasPrefix(hd.Get("Content-Type"), tc.ctype) {
			t.Errorf("%s: Content-Type %q", tc.path, hd.Get("Content-Type"))
		}
	}
	// No inline scripts or styles and nothing from elsewhere in the pages.
	for _, p := range []string{"/index.html", "/login.html"} {
		b := string(f.h.static[p])
		for _, bad := range []string{"<script>", "style=", "<style", "onclick=", "onload=", "http://", "https://", "javascript:"} {
			if strings.Contains(b, bad) && !(bad == "http://" && strings.Contains(b, "http://www.w3.org")) {
				t.Errorf("%s contains %q", p, bad)
			}
		}
	}
}

func TestUnauthenticatedAPI(t *testing.T) {
	f := newFx(t)
	for _, p := range []string{"/v1/command", "/v1/events", "/v1/health", "/session"} {
		method := "GET"
		if p == "/v1/command" {
			method = "POST"
		}
		r := req(method, p, `{"name":"list"}`)
		r.AddCookie(&http.Cookie{Name: api.SessionCookie, Value: strings.Repeat("a", 64)})
		if w := f.do(r); w.Code != 401 {
			t.Errorf("%s with a made-up session: %d", p, w.Code)
		}
	}
	// Even signed in, the browser can't stop the service or mint links.
	c, csrf := f.login(t)
	for _, p := range []string{"/v1/stop", "/v1/web/link"} {
		r := req("POST", p, "{}")
		r.AddCookie(c)
		r.Header.Set(api.HeaderCSRF, csrf)
		if w := f.do(r); w.Code != 404 && w.Code != 405 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// The bearer token of the socket API is not a web credential.
	r := req("GET", "/v1/health", "")
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 64))
	if w := f.do(r); w.Code != 401 {
		t.Errorf("bearer on web: %d", w.Code)
	}
}

func TestSSEWithSession(t *testing.T) {
	f := newFx(t)
	c, _ := f.login(t)
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	get := func(cookie *http.Cookie) (*http.Response, error) {
		r, _ := http.NewRequestWithContext(context.Background(), "GET", srv.URL+"/v1/events", nil)
		r.Host = "127.0.0.1:8765"
		if cookie != nil {
			r.AddCookie(cookie)
		}
		return http.DefaultClient.Do(r)
	}
	if resp, err := get(nil); err != nil || resp.StatusCode != 401 {
		t.Fatalf("no session: %v %v", resp.StatusCode, err)
	}
	resp, err := get(c)
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("with session: %v %v", resp, err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Error("SSE without CSP")
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Scan() // ": rdl events"
	// The web owner sees every job, whoever added it.
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.api.Publish(engine.Event{Type: engine.EvDone, Job: engine.JobView{Job: state.Job{ID: "j1", Owner: "mcp:agent", Name: "a.bin"}}})
		f.api.Publish(engine.Event{Type: engine.EvProgress, Job: engine.JobView{Job: state.Job{ID: "j2", Owner: "cli:me", Name: "b.bin"}}})
	}()
	var got []string
	deadline := time.After(5 * time.Second)
	lines := make(chan string)
	go func() {
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for len(got) < 2 {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("stream ended")
			}
			if strings.HasPrefix(l, "event: ") {
				got = append(got, strings.TrimPrefix(l, "event: "))
			}
		case <-deadline:
			t.Fatalf("events: %v", got)
		}
	}
	if got[0] != "done" || got[1] != "progress" {
		t.Fatalf("events %v", got)
	}
	// Logging out ends access for new streams.
	f.h.Sessions.Delete(c.Value)
	if resp, _ := get(c); resp.StatusCode != 401 {
		t.Fatalf("after logout: %d", resp.StatusCode)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 0))
}

func TestTunnelHeaders(t *testing.T) {
	f := newFx(t)
	tunnel := func(h, v string) *http.Request {
		r := req("GET", "/login", "")
		r.Host = "rdl.example.ts.net"
		r.Header.Set(h, v)
		return r
	}
	headers := map[string]string{"CF-Connecting-IP": "203.0.113.9", "X-Forwarded-For": "203.0.113.9",
		"Tailscale-User-Login": "me@example.com", "Ngrok-Trace-Id": "abc", "Forwarded": "for=203.0.113.9",
		"Tailscale-Funnel-Request": "?1", "X-Forwarded-Proto": "https", "Via": "1.1 proxy"}
	// No password: everything through a tunnel is refused, even a valid
	// login link.
	for h, v := range headers {
		if w := f.do(tunnel(h, v)); w.Code != 403 || !strings.Contains(w.Body.String(), "rdl web password") {
			t.Errorf("%s without a password: %d %s", h, w.Code, w.Body)
		}
	}
	link, _ := f.h.LoginLink("rdl.example.ts.net")
	viaTunnel := func() *http.Request {
		r := codeReq(link)
		r.Header.Set("Origin", "https://rdl.example.ts.net")
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		return r
	}
	if w := f.do(viaTunnel()); w.Code != 403 {
		t.Errorf("login link through a tunnel without a password: %d", w.Code)
	}
	// The same request from this PC (no tunnel header) works.
	if w := f.do(req("GET", "/login", "")); w.Code != 200 {
		t.Errorf("local: %d", w.Code)
	}
	// With a password: the sign-in page, the password and single-use links
	// all work through the tunnel.
	f.setTestPassword(t, "correct horse battery")
	if w := f.do(tunnel("CF-Connecting-IP", "203.0.113.9")); w.Code != 200 {
		t.Errorf("with password: %d", w.Code)
	}
	r := viaTunnel()
	r.Header.Set("X-Forwarded-Proto", "https")
	if w := f.do(r); w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("login link through a tunnel: %d %s", w.Code, w.Header().Get("Set-Cookie"))
	}
	lr := req("POST", "/login", `{"password":"correct horse battery"}`)
	lr.Host = "rdl.example.ts.net"
	lr.Header.Set("Origin", "https://rdl.example.ts.net")
	lr.Header.Set("Tailscale-User-Login", "me@example.com")
	if w := f.do(lr); w.Code != 200 {
		t.Errorf("password through a tunnel: %d %s", w.Code, w.Body)
	}
}

// Parallel wrong guesses must not all slip past the throttle before the
// first failure is counted (review fix).
func TestLoginRateLimitParallel(t *testing.T) {
	f := newFx(t)
	// A slower hash so the guesses really overlap.
	h, err := hashWith("correct horse battery", 50_000)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.pw.Path, []byte(h+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const n = 40
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := req("POST", "/login", `{"password":"wrong guess"}`)
			r.RemoteAddr = "10.0.0.9:5000"
			codes <- f.do(r).Code
		}()
	}
	wg.Wait()
	close(codes)
	checked := 0
	for c := range codes {
		switch c {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	// 5 free failures, the 6th starts the wait; everything else must wait.
	if checked > 6 {
		t.Fatalf("%d of %d parallel guesses were checked; want at most 6", checked, n)
	}
}

// IPv6 clients are counted per /64, so rotating addresses inside one
// network doesn't reset the budget.
func TestLoginRateLimitIPv6Prefix(t *testing.T) {
	f := newFx(t)
	f.setTestPassword(t, "correct horse battery")
	for i := 0; i < 6; i++ {
		r := req("POST", "/login", `{"password":"wrong"}`)
		r.RemoteAddr = fmt.Sprintf("[2001:db8:1:2::%x]:5000", i+1)
		f.do(r)
	}
	r := req("POST", "/login", `{"password":"correct horse battery"}`)
	r.RemoteAddr = "[2001:db8:1:2::ff]:5000"
	if w := f.do(r); w.Code != http.StatusTooManyRequests {
		t.Fatalf("same /64, new address: %d", w.Code)
	}
	r = req("POST", "/login", `{"password":"correct horse battery"}`)
	r.RemoteAddr = "[2001:db8:1:3::1]:5000"
	if w := f.do(r); w.Code != 200 {
		t.Fatalf("other /64: %d", w.Code)
	}
}

// The scripts never turn data into HTML or code (review: XSS guard; the
// e2e test feeds hostile names through the real UI).
func TestNoHTMLSinksInScripts(t *testing.T) {
	sinks := []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "createContextualFragment", "srcdoc"}
	for _, name := range []string{"static/app.js", "static/login.js"} {
		b, err := staticFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sinks {
			if strings.Contains(string(b), s) {
				t.Errorf("%s uses %s", name, s)
			}
		}
	}
}

// TestStylesFollowUIRules: the UI rules (docs/HANDOFF.md, docs/THEMING.md)
// that a later CSS edit could break silently:
//   - all design tokens live in theme.css; app.css uses no raw colours and
//     every var(--x) it uses is defined there;
//   - no gradients, except the stripe pattern on the progress bar (.bar);
//   - every status-pill colour pair exists for light and dark mode;
//   - reduced motion turns animations off.
func TestStylesFollowUIRules(t *testing.T) {
	read := func(name string) string {
		b, err := staticFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	theme, app := read("static/theme.css"), read("static/app.css")
	stripComments := regexp.MustCompile(`(?s)/\*.*?\*/`)
	theme, app = stripComments.ReplaceAllString(theme, ""), stripComments.ReplaceAllString(app, "")

	if strings.Contains(theme, "gradient") {
		t.Error("theme.css uses a gradient")
	}
	// Innermost rules: "selector { declarations }".
	rule := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	rawColour := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgba?|hsla?|hwb|lab|lch|oklch|oklab)\(`)
	for _, m := range rule.FindAllStringSubmatch(app, -1) {
		sel, decl := strings.TrimSpace(m[1]), m[2]
		if strings.HasPrefix(sel, "from") || strings.HasPrefix(sel, "to") || strings.HasSuffix(sel, "%") {
			continue // keyframe steps
		}
		if strings.Contains(decl, "gradient") {
			for _, s := range strings.Split(sel, ",") {
				if !strings.HasPrefix(strings.TrimSpace(s), ".bar") {
					t.Errorf("gradient outside the progress bar: %q", sel)
				}
			}
		}
		if c := rawColour.FindString(decl); c != "" {
			t.Errorf("app.css %q uses a raw colour %q: use a token from theme.css", sel, c)
		}
	}
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(--[a-z0-9-]+)\s*:`).FindAllStringSubmatch(theme, -1) {
		defined[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`var\((--[a-z0-9-]+)`).FindAllStringSubmatch(app, -1) {
		if !defined[m[1]] {
			t.Errorf("app.css uses %s, which theme.css does not define", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(--[a-z0-9-]+)\s*:`).FindAllStringSubmatch(app, -1) {
		t.Errorf("app.css defines token %s: tokens belong in theme.css", m[1])
	}
	dark := theme[strings.Index(theme, "@media (prefers-color-scheme: dark)"):]
	for _, c := range []string{"green", "red", "amber", "grey", "purple", "blue"} {
		for _, part := range []string{"bg", "fg"} {
			tok := "--pill-" + c + "-" + part + ":"
			if strings.Count(theme, tok) < 2 || !strings.Contains(dark, tok) {
				t.Errorf("%s is not set for both light and dark mode", tok)
			}
		}
	}
	for _, tok := range []string{"--accent:", "--danger:", "--on-danger:", "--danger-text:", "--danger-tint-bg:", "--radius:", "--space-4:", "--shadow:", "--dur:", "--ease-out:", "--status-paused:", "--stripe:"} {
		if !strings.Contains(theme, tok) {
			t.Errorf("theme.css lacks %s", tok)
		}
	}
	if !strings.Contains(theme, "@media (prefers-reduced-motion: reduce)") || !strings.Contains(app, "@media (prefers-reduced-motion: reduce)") {
		t.Error("reduced motion is not handled in theme.css and app.css")
	}
}

// TestAccentTextIsReadable: accent-coloured text (Retry, Resume, the active
// nav item, the "Downloading" pill) must stay readable whatever accent the
// system or the user picks, including pure yellow, white and black. The text
// colour is the accent with its OKLCH lightness clamped (a ceiling in light
// mode, a floor in dark mode), so this redoes that clamp for a set of
// accents and checks the WCAG contrast against the tinted background is at
// least 4.5:1 in both modes.
func TestAccentTextIsReadable(t *testing.T) {
	b, err := staticFS.ReadFile("static/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	theme := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(b), "")
	cut := strings.Index(theme, "@media (prefers-color-scheme: dark)")
	light, dark := theme[:cut], theme[cut:]

	// "--name: oklch(from var(--accent) min|max(l, X) c h)": the clamp.
	clamp := func(css, name string) (isMax bool, x float64) {
		t.Helper()
		m := regexp.MustCompile(regexp.QuoteMeta(name) + `:\s*oklch\(from var\(--accent\) (min|max)\(l, ([0-9.]+)\) c h\)`).FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("%s is not an OKLCH lightness clamp of --accent", name)
		}
		fmt.Sscan(m[2], &x)
		return m[1] == "max", x
	}
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	gam := func(v float64) float64 {
		v = math.Max(0, math.Min(1, v))
		if v <= 0.0031308 {
			return 255 * 12.92 * v
		}
		return 255 * (1.055*math.Pow(v, 1/2.4) - 0.055)
	}
	toOklab := func(c [3]float64) (L, a, b float64) {
		r, g, bl := lin(c[0]), lin(c[1]), lin(c[2])
		l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*bl)
		m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*bl)
		s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*bl)
		return 0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
			1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
			0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	}
	fromOklab := func(L, a, b float64) [3]float64 {
		l := math.Pow(L+0.3963377774*a+0.2158037573*b, 3)
		m := math.Pow(L-0.1055613458*a-0.0638541728*b, 3)
		s := math.Pow(L-0.0894841775*a-1.2914855480*b, 3)
		return [3]float64{
			gam(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
			gam(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
			gam(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s),
		}
	}
	// The text colour: the accent with its lightness clamped, chroma and hue kept.
	text := func(acc [3]float64, isMax bool, x float64) [3]float64 {
		L, a, b := toOklab(acc)
		if isMax {
			L = math.Max(L, x)
		} else {
			L = math.Min(L, x)
		}
		return fromOklab(L, a, b)
	}
	mix := func(a [3]float64, p float64, o [3]float64) [3]float64 {
		return [3]float64{a[0]*p + o[0]*(1-p), a[1]*p + o[1]*(1-p), a[2]*p + o[2]*(1-p)}
	}
	lum := func(c [3]float64) float64 {
		return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
	}
	ratio := func(a, b [3]float64) float64 {
		la, lb := lum(a), lum(b)
		if la < lb {
			la, lb = lb, la
		}
		return (la + 0.05) / (lb + 0.05)
	}
	hex := func(s string) [3]float64 {
		var r, g, b int
		fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b)
		return [3]float64{float64(r), float64(g), float64(b)}
	}
	accents := []string{"#2f6fd6", "#8a94a3", "#3d4a5a", "#c9a227", "#5f8fd8", "#e8590c", "#1f9d55", "#7c5cff",
		"#ffff00", "#ffffff", "#000000", "#00ffff", "#ff0000", "#00ff00"}
	for _, mode := range []struct {
		name, css string
		surface   [3]float64
		tint      float64 // the strongest accent tint behind accent text (--pill-blue-bg)
	}{{"light", light, [3]float64{255, 255, 255}, 0.14}, {"dark", dark, [3]float64{0x1a, 0x1d, 0x21}, 0.26}} {
		for _, name := range []string{"--accent-text", "--pill-blue-fg"} {
			isMax, x := clamp(mode.css, name)
			for _, a := range accents {
				acc := hex(a)
				bg := mix(acc, mode.tint, mode.surface)
				if r := ratio(text(acc, isMax, x), bg); r < 4.5 {
					t.Errorf("%s mode, accent %s: %s contrast %.2f, want ≥ 4.5", mode.name, a, name, r)
				}
			}
		}
	}
}
