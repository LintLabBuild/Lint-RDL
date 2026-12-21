// Package webui serves the browser UI of the background service (task 04)
// and the same API as the local socket, authenticated by web sessions.
//
// Every response carries a strict Content-Security-Policy and the other
// security headers; every request must name an allowed Host (no DNS
// rebinding); every request that changes something must come from our own
// Origin and carry the session's CSRF token. All assets are embedded.
//
// Routes:
//
//	GET  /                 the app (redirects to /login without a session)
//	GET  /login            sign-in page (?code=... from a login link: a "Sign in" button)
//	POST /login            {"code"} or {"password"} -> session cookie
//	POST /logout           ends the session
//	GET  /session          {"csrf","identity","at_pc"} for the app's script
//	/v1/command, /v1/events, /v1/health   the API (internal/api), session auth
//	/app.js, /app.css ...  embedded static files
package webui

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

//go:embed static
var staticFS embed.FS

// CSP allows only our own scripts, styles, images and connections: no
// inline code, no third parties, no framing.
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
	"font-src 'self'; manifest-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// Handler is the web listener's http.Handler.
type Handler struct {
	// Bind is web.bind (host:port); Hosts are web.hosts (tunnel names).
	Bind  string
	Hosts []string
	// API is an api.Server whose Auth is a SessionAuth on Sessions.
	API       http.Handler
	Sessions  *api.Sessions
	Codes     *Codes
	Passwords *Passwords
	Limiter   *Limiter
	// Logf gets one line per login event (never a code or password).
	Logf func(format string, a ...any)

	once   sync.Once
	static map[string][]byte
	// loginMu serializes the throttle check, the verification and the
	// failure count, so parallel guesses can't all pass the check before
	// the first failure is counted.
	loginMu sync.Mutex
}

func (h *Handler) logf(format string, a ...any) {
	if h.Logf != nil {
		h.Logf("%s", state.RedactText(fmt.Sprintf(format, a...)))
	}
}

func (h *Handler) init() {
	h.once.Do(func() {
		h.static = map[string][]byte{}
		sub, _ := fs.Sub(staticFS, "static")
		fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, err := fs.ReadFile(sub, p); err == nil {
					h.static["/"+p] = b
				}
			}
			return nil
		})
		if h.Sessions == nil {
			h.Sessions = &api.Sessions{}
		}
		if h.Codes == nil {
			h.Codes = &Codes{}
		}
		if h.Limiter == nil {
			h.Limiter = &Limiter{}
		}
		if h.Passwords == nil {
			h.Passwords = &Passwords{}
		}
	})
}

// SetSecurityHeaders adds the headers every response carries.
func SetSecurityHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("Content-Security-Policy", CSP)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Cross-Origin-Opener-Policy", "same-origin")
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
}

func hostOnly(hostport string) string {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		h = hostport
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// HostAllowed: the bind host, localhost, 127.0.0.1, ::1 and web.hosts.
// Anything else (e.g. evil.example resolving to 127.0.0.1) is refused.
func (h *Handler) HostAllowed(host string) bool {
	name := hostOnly(host)
	if name == "" {
		return false
	}
	switch name {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if b := hostOnly(h.Bind); b != "" && b == name {
		if ip := net.ParseIP(b); ip == nil || !ip.IsUnspecified() {
			return true
		}
	}
	for _, x := range h.Hosts {
		if strings.EqualFold(x, name) {
			return true
		}
	}
	return false
}

// OriginOK: a state-changing request must name its Origin, and it must be
// this very site (same host and port as the allowed Host).
func OriginOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func deny(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"ok": false, "message": msg})
}

// ServeHTTP checks Host, tunnel, Origin and CSRF, then routes.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.init()
	SetSecurityHeaders(w)
	if !h.HostAllowed(r.Host) {
		h.logf("refused Host %q from %s", r.Host, remoteKey(r))
		deny(w, http.StatusMisdirectedRequest, "unknown host name; add it to web.hosts at the PC")
		return
	}
	if ViaTunnel(r) && !h.Passwords.IsSet() {
		deny(w, http.StatusForbidden, "rdl is reached through a tunnel or proxy, but no remote access password is set; run `rdl web password` at the PC")
		return
	}
	if !api.SafeMethod(r.Method) && !OriginOK(r) {
		h.logf("refused %s %s: missing or foreign Origin %q", r.Method, r.URL.Path, r.Header.Get("Origin"))
		deny(w, http.StatusForbidden, "request from another site refused")
		return
	}
	p := r.URL.Path
	switch {
	case p == "/login":
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			h.loginPage(w, r)
		case http.MethodPost:
			h.loginPost(w, r)
		default:
			deny(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case p == "/logout":
		if r.Method != http.MethodPost {
			deny(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		ss, ok := h.Sessions.FromRequest(r)
		if !ok || !api.CheckCSRF(r, ss) {
			deny(w, http.StatusForbidden, "not connected")
			return
		}
		h.Sessions.Delete(ss.ID)
		h.clearCookie(w, r)
		h.logf("web logout from %s", remoteKey(r))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case p == "/session":
		ss, ok := h.Sessions.FromRequest(r)
		if !ok {
			deny(w, http.StatusUnauthorized, "not connected")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf": ss.CSRF, "identity": api.WebOwner.ID,
			"expires": ss.Created.Add(api.SessionAbsolute), "at_pc": ss.Owner})
	case strings.HasPrefix(p, "/v1/"):
		if !api.SafeMethod(r.Method) {
			ss, ok := h.Sessions.FromRequest(r)
			if ok && !api.CheckCSRF(r, ss) {
				deny(w, http.StatusForbidden, "missing or wrong CSRF token; reload the page")
				return
			}
		}
		// The command layer refuses at-the-PC settings unless the session
		// was opened with a link made at the PC (`rdl web open`): a secret
		// only the local user can ask for, not a guess from addresses and
		// headers.
		ss, _ := h.Sessions.FromRequest(r)
		h.API.ServeHTTP(w, r.WithContext(command.WithAtPC(r.Context(), ss.Owner)))
	case p == "/" || p == "/index.html":
		if _, ok := h.Sessions.FromRequest(r); !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h.serveStatic(w, r, "/index.html")
	case p == "/login.html":
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	default:
		h.serveStatic(w, r, p)
	}
}

func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request, p string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		deny(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	b, ok := h.static[p]
	if !ok {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(path.Ext(p))
	switch path.Ext(p) {
	case ".js":
		ct = "text/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		w.Write(b)
	}
}

func (h *Handler) setCookie(w http.ResponseWriter, r *http.Request, ss api.Session) {
	http.SetCookie(w, &http.Cookie{
		Name: api.SessionCookie, Value: ss.ID, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: IsHTTPS(r),
		MaxAge: int(api.SessionAbsolute / time.Second),
	})
}

func (h *Handler) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: api.SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: IsHTTPS(r)})
}

// throttled answers 429 if this address must wait.
func (h *Handler) throttled(w http.ResponseWriter, r *http.Request) bool {
	if d := h.Limiter.Wait(remoteKey(r)); d > 0 {
		secs := int(d.Seconds() + 0.999)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		deny(w, http.StatusTooManyRequests, fmt.Sprintf("too many failed attempts; try again in %d s", secs))
		return true
	}
	return false
}

func (h *Handler) failed(r *http.Request, how string) {
	wait := h.Limiter.Fail(remoteKey(r))
	h.logf("web sign-in failed (%s) from %s; next attempt allowed in %s", how, remoteKey(r), wait)
}

// loginPage serves the sign-in page. A login link (?code=...) only shows
// a "Sign in" button there: the code is used by the POST it sends, so link
// previews (chat apps fetching the URL) can't use it up or get a session.
func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	h.serveStatic(w, r, "/login.html")
}

// loginPost signs in with {"code"} (a login link) or {"password"}.
func (h *Handler) loginPost(w http.ResponseWriter, r *http.Request) {
	if h.throttled(w, r) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		deny(w, http.StatusBadRequest, "bad request")
		return
	}
	// The body is read; from here one attempt at a time, and the throttle
	// is checked again under the lock.
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	if h.throttled(w, r) {
		return
	}
	how := "password"
	owner := false
	switch {
	case req.Code != "":
		how = "login link"
		ok, isOwner := h.Codes.Use(req.Code)
		owner = isOwner
		if !ok {
			h.failed(r, how)
			deny(w, http.StatusUnauthorized, "this one-time link was already used or has expired (links work once, for 5 minutes); run `rdl web link` at the PC for a new one")
			return
		}
	case !h.Passwords.IsSet():
		deny(w, http.StatusUnauthorized, "no remote access password is set; run `rdl web password` (or `rdl web link`) at the PC")
		return
	case !h.Passwords.Check(req.Password):
		h.failed(r, how)
		deny(w, http.StatusUnauthorized, "wrong password")
		return
	}
	ss, err := h.Sessions.NewWith(owner)
	if err != nil {
		deny(w, http.StatusInternalServerError, "could not start a session")
		return
	}
	h.Limiter.Success(remoteKey(r))
	h.setCookie(w, r, ss)
	h.logf("web sign-in with the %s from %s", how, remoteKey(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// LoginLink issues a one-time code and returns the link that uses it.
// host is empty (the bind address, opened at the PC: the session may change
// settings) or one of Hosts (an https tunnel: it may not).
func (h *Handler) LoginLink(host string) (string, error) {
	h.init()
	base := ""
	if host == "" {
		bh, port, err := net.SplitHostPort(h.Bind)
		if err != nil {
			return "", err
		}
		if ip := net.ParseIP(bh); ip != nil && ip.IsUnspecified() {
			bh = "127.0.0.1"
		}
		base = "http://" + net.JoinHostPort(bh, port)
	} else {
		host = strings.ToLower(host)
		found := false
		for _, x := range h.Hosts {
			found = found || x == host
		}
		if !found {
			return "", fmt.Errorf("%s is not in web.hosts (add it with `rdl config set web.hosts \"[%s]\"`)", host, host)
		}
		base = "https://" + host
	}
	code, err := h.Codes.Issue(host == "")
	if err != nil {
		return "", err
	}
	return base + "/login?code=" + code, nil
}
