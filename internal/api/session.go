package api

import (
	"crypto/subtle"
	"net/http"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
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

// Sessions keeps web sessions in memory: a service restart logs everyone
// out. Safe for concurrent use.
type Sessions struct {
	// Now is the clock (tests inject one); nil = time.Now.
	Now func() time.Time
	// Idle and Absolute default to SessionIdle and SessionAbsolute.
	Idle, Absolute time.Duration

	mu sync.Mutex
	m  map[string]*Session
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
	s.m[id] = ss
	return *ss, nil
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
	ss, ok := s.m[id]
	if !ok {
		return Session{}, false
	}
	if now.Sub(ss.Seen) > idle || now.Sub(ss.Created) > abs {
		delete(s.m, id)
		return Session{}, false
	}
	ss.Seen = now
	return *ss, true
}

// Delete ends a session (logout).
func (s *Sessions) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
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
