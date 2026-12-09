package telegram

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// PairedFile is the list of paired Telegram users in the state folder.
const PairedFile = "telegram-paired.json"

// PairedUser is one Telegram account allowed to use the bot.
type PairedUser struct {
	ID     int64        `json:"id"`
	Role   command.Role `json:"role"`
	Name   string       `json:"name,omitempty"` // @username or first name, for `rdl pair list`
	Paired time.Time    `json:"paired"`
}

// Store keeps the paired users in a 0600 JSON file. Every lookup reads
// the file, so `rdl unpair` at the PC works at once, even while the
// service runs.
type Store struct {
	Path string
	mu   sync.Mutex
}

// OpenStore returns the store in the state folder dir.
func OpenStore(dir string) *Store { return &Store{Path: filepath.Join(dir, PairedFile)} }

func (s *Store) read() ([]PairedUser, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Users []PairedUser `json:"users"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s is damaged: %v", s.Path, err)
	}
	var out []PairedUser
	for _, u := range f.Users {
		if u.ID != 0 && (u.Role == command.RoleOwner || u.Role == command.RoleUser) {
			out = append(out, u)
		}
	}
	return out, nil
}

func (s *Store) write(us []PairedUser) error {
	sort.Slice(us, func(i, j int) bool { return us[i].Paired.Before(us[j].Paired) })
	b, err := json.MarshalIndent(map[string]any{"users": us}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	return state.WriteFileAtomic(s.Path, append(b, '\n'), 0o600)
}

// List returns the paired users (oldest first).
func (s *Store) List() ([]PairedUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Lookup returns the paired user with this Telegram id. A damaged file
// pairs nobody.
func (s *Store) Lookup(id int64) (PairedUser, bool) {
	us, err := s.List()
	if err != nil {
		return PairedUser{}, false
	}
	for _, u := range us {
		if u.ID == id {
			return u, true
		}
	}
	return PairedUser{}, false
}

// Add pairs (or re-pairs with a new role) a user.
func (s *Store) Add(u PairedUser) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	us, err := s.read()
	if err != nil {
		return err
	}
	out := us[:0]
	for _, x := range us {
		if x.ID != u.ID {
			out = append(out, x)
		}
	}
	return s.write(append(out, u))
}

// Remove unpairs one user (id) or everyone (all); it returns how many
// were removed.
func (s *Store) Remove(id int64, all bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	us, err := s.read()
	if err != nil && !all {
		return 0, err
	}
	var keep []PairedUser
	for _, x := range us {
		if !all && x.ID != id {
			keep = append(keep, x)
		}
	}
	n := len(us) - len(keep)
	if n == 0 && err == nil {
		return 0, nil
	}
	if keep == nil {
		keep = []PairedUser{}
	}
	return n, s.write(keep)
}

// Pairing codes.
const (
	CodeTTL = 5 * time.Minute
	// maxFailsPerWho is how many wrong codes one Telegram user (or chat)
	// may send per failWindow before /pair is ignored for them.
	maxFailsPerWho = 5
	failWindow     = 15 * time.Minute
	// maxFailsGlobal wrong codes from anyone within CodeTTL cancel every
	// open code: the owner makes a new one at the PC.
	maxFailsGlobal = 20
	maxOpenCodes   = 5
)

type pairCode struct {
	code    string
	role    command.Role
	expires time.Time
}

// codes holds the open pairing codes and failed attempts (in memory: a
// service restart cancels open codes).
type codes struct {
	mu     sync.Mutex
	open   []pairCode
	fails  map[string][]time.Time // "u:<id>" / "c:<id>" -> times
	global []time.Time
}

// newCode makes a 6-digit code for role, valid CodeTTL.
func (c *codes) newCode(now time.Time, role command.Role) (string, time.Time, error) {
	if role != command.RoleOwner && role != command.RoleUser {
		return "", time.Time{}, errors.New("role must be user or owner")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", time.Time{}, err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if len(c.open) >= maxOpenCodes {
		c.open = c.open[1:]
	}
	exp := now.Add(CodeTTL)
	c.open = append(c.open, pairCode{code: code, role: role, expires: exp})
	return code, exp, nil
}

func (c *codes) pruneLocked(now time.Time) {
	keep := c.open[:0]
	for _, p := range c.open {
		if now.Before(p.expires) {
			keep = append(keep, p)
		}
	}
	c.open = keep
	g := c.global[:0]
	for _, t := range c.global {
		if now.Sub(t) < CodeTTL {
			g = append(g, t)
		}
	}
	c.global = g
	for k, ts := range c.fails {
		var keep []time.Time
		for _, t := range ts {
			if now.Sub(t) < failWindow {
				keep = append(keep, t)
			}
		}
		if keep == nil {
			delete(c.fails, k)
		} else {
			c.fails[k] = keep
		}
	}
}

var (
	errTooMany   = errors.New("too many wrong codes")
	errWrongCode = errors.New("wrong or expired code")
)

// use spends a code sent by user in chat. A wrong code counts against the
// user, the chat and everyone; while a user or chat is over the limit
// even the right code is refused (so guessing can't continue).
func (c *codes) use(now time.Time, user, chat int64, code string) (command.Role, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if c.fails == nil {
		c.fails = map[string][]time.Time{}
	}
	ku, kc := fmt.Sprintf("u:%d", user), fmt.Sprintf("c:%d", chat)
	if len(c.fails[ku]) >= maxFailsPerWho || len(c.fails[kc]) >= maxFailsPerWho {
		return "", errTooMany
	}
	code = strings.TrimSpace(code)
	for i, p := range c.open {
		if len(code) == len(p.code) && subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) == 1 {
			c.open = append(c.open[:i], c.open[i+1:]...) // single use
			return p.role, nil
		}
	}
	c.fails[ku] = append(c.fails[ku], now)
	c.fails[kc] = append(c.fails[kc], now)
	c.global = append(c.global, now)
	if len(c.global) >= maxFailsGlobal {
		c.open = nil
	}
	return "", errWrongCode
}
