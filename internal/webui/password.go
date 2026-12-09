package webui

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// PasswordFile is the web password hash file in the config folder (0600).
// It never goes in config.yaml.
const PasswordFile = "web-password"

// Iterations is the PBKDF2-SHA256 work factor for new hashes (OWASP 2023).
const Iterations = 600_000

// MinPasswordLen is the shortest password accepted.
const MinPasswordLen = 10

const hashPrefix = "pbkdf2-sha256"

// HashPassword returns "pbkdf2-sha256$<iter>$<salt>$<hash>" (base64, no
// padding) with a random 16-byte salt.
func HashPassword(pw string) (string, error) { return hashWith(pw, Iterations) }

func hashWith(pw string, iter int) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, pw, salt, iter, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", hashPrefix, iter, enc.EncodeToString(salt), enc.EncodeToString(dk)), nil
}

// VerifyPassword checks pw against a stored hash in constant time.
func VerifyPassword(pw, stored string) bool {
	parts := strings.Split(strings.TrimSpace(stored), "$")
	if len(parts) != 4 || parts[0] != hashPrefix {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Passwords reads and writes the password file. The file is read on every
// check, so `rdl web password` takes effect without a restart.
type Passwords struct {
	Path string
	mu   sync.Mutex // one PBKDF2 at a time: logins can't eat every CPU
}

// NewPasswords returns the store in the config folder.
func NewPasswords(configDir string) *Passwords {
	return &Passwords{Path: filepath.Join(configDir, PasswordFile)}
}

// IsSet reports whether a password hash is stored.
func (p *Passwords) IsSet() bool {
	b, err := os.ReadFile(p.Path)
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), hashPrefix+"$")
}

// Set stores a new password (hashed).
func (p *Passwords) Set(pw string) error {
	if len([]rune(pw)) < MinPasswordLen {
		return fmt.Errorf("the password must have at least %d characters", MinPasswordLen)
	}
	h, err := HashPassword(pw)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.Path), 0o700); err != nil {
		return err
	}
	return state.WriteFileAtomic(p.Path, []byte(h+"\n"), 0o600)
}

// Clear removes the password.
func (p *Passwords) Clear() error {
	err := os.Remove(p.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Check verifies pw against the stored hash (false when none is set).
func (p *Passwords) Check(pw string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, err := os.ReadFile(p.Path)
	if err != nil {
		return false
	}
	return VerifyPassword(pw, string(b))
}
