package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// Web session cookie and CSRF header (task 04).
const (
	SessionCookie = "rdl_session"
	HeaderCSRF    = "X-Rdl-Csrf"
)

// Session timeouts.
const (
	SessionIdle     = 12 * time.Hour
	SessionAbsolute = 7 * 24 * time.Hour
)

// WebOwner is the identity of the web UI's one account.
var WebOwner = command.Identity{ID: "web:owner", Via: "web", Role: command.RoleOwner}

// Session is one logged-in browser.
type Session struct {
	ID      string
	CSRF    string
	Created time.Time
	Seen    time.Time
	// Owner: the session was opened with a link made at the PC (`rdl web
	// open`), so it may change settings. A password or tunnel link never
	// gives it.
	Owner bool
}

// Sessions keeps web sessions. With Path set they survive a service
// restart (an update, a reboot): the file holds only SHA-256 hashes of the
// session IDs, so reading it does not give a login. Safe for concurrent
// use.
type Sessions struct {
	// Path is the file the sessions are kept in ("" = memory only).
	Path string
	// Now is the clock (tests inject one); nil = time.Now.
	Now func() time.Time
	// Idle and Absolute default to SessionIdle and SessionAbsolute.
	Idle, Absolute time.Duration

	mu sync.Mutex
	m  map[string]*Session // keyed by hashID(session ID)
	// saved is when the file was last written (Get refreshes it rarely).
	saved time.Time
}

// storedSession is one session in the file.
type storedSession struct {
	Hash    string    `json:"hash"`
	CSRF    string    `json:"csrf"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	Owner   bool      `json:"owner,omitempty"`
}

func hashID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

// Load reads the sessions saved by an earlier run, dropping expired ones.
// A missing or unreadable file means no sessions.
func (s *Sessions) Load() {
	if s.Path == "" {
		return
	}
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return
	}
	var list []storedSession
	if json.Unmarshal(b, &list) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = map[string]*Session{}
	for _, e := range list {
		if e.Hash != "" && e.CSRF != "" {
			s.m[e.Hash] = &Session{CSRF: e.CSRF, Created: e.Created, Seen: e.Seen, Owner: e.Owner}
		}
	}
	s.prune(s.now())
}

// saveLocked writes the file (best effort: a failure only means the
// sessions are lost at the next restart).
func (s *Sessions) saveLocked() {
	if s.Path == "" {
		return
	}
	list := make([]storedSession, 0, len(s.m))
	for h, ss := range s.m {
		list = append(list, storedSession{Hash: h, CSRF: ss.CSRF, Created: ss.Created, Seen: ss.Seen, Owner: ss.Owner})
	}
	if b, err := json.Marshal(list); err == nil && state.WriteFileAtomic(s.Path, b, 0o600) == nil {
		s.saved = s.now()
	}
}

// DeleteAll ends every session (e.g. after the web password changed).
func (s *Sessions) DeleteAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = map[string]*Session{}
	s.saveLocked()
}

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sessions) limits() (time.Duration, time.Duration) {
	idle, abs := s.Idle, s.Absolute
	if idle <= 0 {
		idle = SessionIdle
	}
	if abs <= 0 {
		abs = SessionAbsolute
	}
	return idle, abs
}

// New starts a session with a random 256-bit ID and CSRF token.
func (s *Sessions) New() (Session, error) { return s.NewWith(false) }

// NewWith is New with the Owner mark (see Session.Owner).
func (s *Sessions) NewWith(owner bool) (Session, error) {
	id, err := NewToken()
	if err != nil {
		return Session{}, err
	}
	csrf, err := NewToken()
	if err != nil {
		return Session{}, err
	}
	now := s.now()
	ss := &Session{ID: id, CSRF: csrf, Created: now, Seen: now, Owner: owner}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*Session{}
	}
	s.prune(now)
	s.m[hashID(id)] = ss
	s.saveLocked()
	out := *ss
	out.ID = id
	return out, nil
}

func (s *Sessions) prune(now time.Time) {
	idle, abs := s.limits()
	for id, ss := range s.m {
		if now.Sub(ss.Seen) > idle || now.Sub(ss.Created) > abs {
			delete(s.m, id)
		}
	}
}

// Get returns the live session with this ID and marks it as used. An
// expired session is deleted.
func (s *Sessions) Get(id string) (Session, bool) {
	if id == "" {
		return Session{}, false
	}
	now := s.now()
	idle, abs := s.limits()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hashID(id)
	ss, ok := s.m[key]
	if !ok {
		return Session{}, false
	}
	if now.Sub(ss.Seen) > idle || now.Sub(ss.Created) > abs {
		delete(s.m, key)
		s.saveLocked()
		return Session{}, false
	}
	ss.Seen = now
	if s.Path != "" && now.Sub(s.saved) > 5*time.Minute {
		s.saveLocked()
	}
	out := *ss
	out.ID = id
	return out, true
}

// Delete ends a session (logout).
func (s *Sessions) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, hashID(id))
	s.saveLocked()
}

// FromRequest returns the request's live session, if any.
func (s *Sessions) FromRequest(r *http.Request) (Session, bool) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return Session{}, false
	}
	return s.Get(c.Value)
}

// SafeMethod reports methods that change nothing (no CSRF token needed).
func SafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// CheckCSRF compares the request's CSRF header with the session's token
// in constant time.
func CheckCSRF(r *http.Request, ss Session) bool {
	h := r.Header.Get(HeaderCSRF)
	return h != "" && subtle.ConstantTimeCompare([]byte(h), []byte(ss.CSRF)) == 1
}

// SessionAuth accepts a web session cookie and acts as Owner. Requests
// that change something must also carry the session's CSRF token; the web
// handler checks Host and Origin before this runs.
type SessionAuth struct {
	Store *Sessions
	Owner command.Identity
}

// Authenticate checks the cookie (and the CSRF header on POST).
func (a SessionAuth) Authenticate(r *http.Request) (command.Identity, bool) {
	ss, ok := a.Store.FromRequest(r)
	if !ok {
		return command.Identity{}, false
	}
	if !SafeMethod(r.Method) && !CheckCSRF(r, ss) {
		return command.Identity{}, false
	}
	return a.Owner, true
}
