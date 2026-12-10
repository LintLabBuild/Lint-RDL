// Package api is the local control API of the background service
// (`rdl serve`): HTTP over a Unix domain socket in the state folder.
//
// Every request is authenticated (an Authenticator turns it into a
// command.Identity) and every command goes through the shared
// command.Dispatcher, so roles, job ownership, rate limits and the audit
// log apply exactly as for any other interface. The API itself only adds
// transport: JSON in and out, and a stream of job events.
//
// Routes (all need auth):
//
//	POST /v1/command  {"name","args","flags"} -> command.Result (200 even if !ok)
//	GET  /v1/events   Server-Sent Events: engine events the caller may see
//	GET  /v1/health   {"version","pid","started","jobs"}
//	POST /v1/stop     stop the service (owner only)
//	POST /v1/web/link {"host"} -> {"url"}: one-time web login link (owner only)
//	POST /v1/pair {"via","role"} -> {"code","expires"}: chat pairing code (owner only)
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// File names in the state folder.
const (
	SocketName = "rdl.sock"
	TokenName  = "rdl.token"
)

// MaxBody is the largest request body accepted.
const MaxBody = 1 << 20

// Headers a client uses to act with a lower role than its credential.
const (
	HeaderIdentity = "X-Rdl-Identity"
	HeaderRole     = "X-Rdl-Role"
)

// Authenticator recognises one kind of credential. Task 04 adds others
// (web session, pairing tokens) next to TokenAuth.
type Authenticator interface {
	// Authenticate returns the identity behind the request's credential,
	// or ok=false if this authenticator doesn't accept it.
	Authenticate(r *http.Request) (id command.Identity, ok bool)
}

// TokenAuth accepts "Authorization: Bearer <Token>" and acts as Owner.
type TokenAuth struct {
	Token string
	Owner command.Identity
}

// Authenticate compares the bearer token in constant time.
func (t TokenAuth) Authenticate(r *http.Request) (command.Identity, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if t.Token == "" || len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return command.Identity{}, false
	}
	if subtle.ConstantTimeCompare([]byte(h[len(prefix):]), []byte(t.Token)) != 1 {
		return command.Identity{}, false
	}
	return t.Owner, true
}

// Server is the API handler.
type Server struct {
	D       *command.Dispatcher
	Auth    []Authenticator
	Version string
	Started time.Time
	// Stop is called by POST /v1/stop (owner only).
	Stop func()
	// WebLink makes a one-time web UI login link (POST /v1/web/link,
	// owner only); nil when the web UI is off.
	WebLink func(host string) (string, error)
	// Pair makes a one-time pairing code for a chat adapter (POST
	// /v1/pair, owner only); nil when no chat adapter runs.
	Pair func(via string, role command.Role) (code string, expires time.Time, err error)
	// NoStop hides /v1/stop, /v1/web/link and /v1/pair (the web listener: a browser
	// session can't stop the service or mint login links).
	NoStop bool
	// Logf receives one line per request (already redacted).
	Logf func(format string, a ...any)
	// Heartbeat is the SSE keep-alive interval (default 15 s).
	Heartbeat time.Duration

	mu   sync.Mutex
	subs map[*subscriber]struct{}
	mux  *http.ServeMux
	once sync.Once
}

type subscriber struct {
	id command.Identity
	ch chan engine.Event
	// lost is closed when an event had to be dropped; the stream then ends
	// so the browser reconnects and reloads a fresh snapshot.
	lost     chan struct{}
	lostOnce sync.Once
}

// Publish sends an engine event to every subscriber allowed to see it.
// It never blocks: a subscriber that falls behind loses events.
func (s *Server) Publish(ev engine.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range s.subs {
		if !CanSee(sub.id, ev.Job) {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			sub.lostOnce.Do(func() { close(sub.lost) })
		}
	}
}

// CanSee: the owner sees every job, everyone else only their own.
func CanSee(id command.Identity, j engine.JobView) bool {
	return id.Role == command.RoleOwner || j.Owner == id.ID
}

func (s *Server) logf(format string, a ...any) {
	if s.Logf != nil {
		s.Logf("%s", state.RedactText(fmt.Sprintf(format, a...)))
	}
}

// ServeHTTP routes a request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.once.Do(func() {
		s.mux = http.NewServeMux()
		s.mux.HandleFunc("POST /v1/command", s.handleCommand)
		s.mux.HandleFunc("GET /v1/events", s.handleEvents)
		s.mux.HandleFunc("GET /v1/health", s.handleHealth)
		if !s.NoStop {
			s.mux.HandleFunc("POST /v1/stop", s.handleStop)
			s.mux.HandleFunc("POST /v1/web/link", s.handleWebLink)
			s.mux.HandleFunc("POST /v1/pair", s.handlePair)
		}
	})
	id, code, err := s.identify(r)
	if err != nil {
		s.logf("%s %s -> %d (%v)", r.Method, r.URL.Path, code, err)
		if code == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="rdl"`)
		}
		writeJSON(w, code, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
	s.mux.ServeHTTP(w, r)
}

type identityKey struct{}

func identityOf(r *http.Request) command.Identity {
	id, _ := r.Context().Value(identityKey{}).(command.Identity)
	return id
}

var identityRe = regexp.MustCompile(`^([a-z][a-z0-9-]{0,15}):[A-Za-z0-9._@-]{1,64}$`)

func rank(r command.Role) int {
	switch r {
	case command.RoleOwner:
		return 3
	case command.RoleUser:
		return 2
	case command.RoleAgent:
		return 1
	}
	return 0
}

// identify authenticates the request and applies a downgrade, if asked.
func (s *Server) identify(r *http.Request) (command.Identity, int, error) {
	var base command.Identity
	ok := false
	for _, a := range s.Auth {
		if base, ok = a.Authenticate(r); ok {
			break
		}
	}
	if !ok {
		return base, http.StatusUnauthorized, errors.New("missing or wrong token")
	}
	role, ident := r.Header.Get(HeaderRole), r.Header.Get(HeaderIdentity)
	if role == "" && ident == "" {
		return base, 0, nil
	}
	want := command.Role(role)
	if want != command.RoleUser && want != command.RoleAgent {
		return base, http.StatusForbidden, fmt.Errorf("%s must be user or agent", HeaderRole)
	}
	if rank(want) > rank(base.Role) {
		return base, http.StatusForbidden, errors.New("a client can only lower its role, never raise it")
	}
	if base.Role != command.RoleOwner {
		// Only the owner may act under another name (e.g. `rdl mcp` as
		// mcp:<client>). Anyone else keeps their own identity, or a
		// user-role credential could pick another user's name and see or
		// cancel that user's jobs.
		if ident != "" && ident != base.ID {
			return base, http.StatusForbidden, fmt.Errorf("only the owner can choose another %s", HeaderIdentity)
		}
		return command.Identity{ID: base.ID, Via: base.Via, Role: want}, 0, nil
	}
	m := identityRe.FindStringSubmatch(ident)
	if m == nil {
		return base, http.StatusForbidden, fmt.Errorf("%s must look like via:name (e.g. mcp:claude-code)", HeaderIdentity)
	}
	return command.Identity{ID: ident, Via: m[1], Role: want}, 0, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// CommandRequest is the body of POST /v1/command.
type CommandRequest struct {
	Name  string            `json:"name"`
	Args  []string          `json:"args,omitempty"`
	Flags map[string]string `json:"flags,omitempty"`
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	var req CommandRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "message": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "bad request: " + err.Error()})
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "bad request: one JSON object expected"})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "bad request: name is required"})
		return
	}
	res := s.D.Dispatch(r.Context(), command.Command{Name: req.Name, Args: req.Args, Flags: req.Flags, Identity: id})
	s.logf("%s by %s: ok=%v", strings.TrimSpace(req.Name+" "+strings.Join(req.Args, " ")), id.ID, res.OK)
	writeJSON(w, http.StatusOK, res)
}

// Health is the body of GET /v1/health.
type Health struct {
	Version string    `json:"version"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	Jobs    int       `json:"jobs"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	n := 0
	for _, j := range s.D.M.List() {
		if CanSee(identityOf(r), j) {
			n++
		}
	}
	writeJSON(w, http.StatusOK, Health{Version: s.Version, PID: os.Getpid(), Started: s.Started, Jobs: n})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	if id.Role != command.RoleOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "message": "only the owner can stop the service"})
		return
	}
	s.logf("stop requested by %s", id.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "stopping"})
	if s.Stop != nil {
		go s.Stop()
	}
}

// PairRequest is the body of POST /v1/pair.
type PairRequest struct {
	Via  string       `json:"via"`
	Role command.Role `json:"role"`
}

// PairResponse is the answer of POST /v1/pair.
type PairResponse struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	if id.Role != command.RoleOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "message": "only the owner can make pairing codes"})
		return
	}
	var req PairRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "bad request: " + err.Error()})
		return
	}
	if req.Via != "telegram" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "only telegram can be paired"})
		return
	}
	if s.Pair == nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "the Telegram bot is off: run `rdl telegram setup`, `rdl config set telegram.enabled true`, then restart the service"})
		return
	}
	code, exp, err := s.Pair(req.Via, req.Role)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	// The code is a secret: never logged.
	s.logf("%s pairing code (%s) made by %s", req.Via, req.Role, id.ID)
	writeJSON(w, http.StatusOK, PairResponse{Code: code, Expires: exp})
}

func (s *Server) handleWebLink(w http.ResponseWriter, r *http.Request) {
	if identityOf(r).Role != command.RoleOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "message": "only the owner can make web login links"})
		return
	}
	if s.WebLink == nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "the web UI is off: `rdl config set web.enabled true`, then restart the service"})
		return
	}
	var req struct {
		Host string `json:"host"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "bad request: " + err.Error()})
			return
		}
	}
	u, err := s.WebLink(req.Host)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	// The link is a secret: never logged.
	s.logf("web login link made by %s", identityOf(r).ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": u})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "message": "streaming not supported"})
		return
	}
	sub := &subscriber{id: identityOf(r), ch: make(chan engine.Event, 256), lost: make(chan struct{})}
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[*subscriber]struct{}{}
	}
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
	}()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": rdl events\n\n")
	fl.Flush()
	every := s.Heartbeat
	if every <= 0 {
		every = 15 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.lost:
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		case ev := <-sub.ch:
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b); err != nil {
				return
			}
		}
		fl.Flush()
	}
}
