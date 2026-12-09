package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// ErrAnswering means a live service already answers on the socket.
var ErrAnswering = errors.New("another rdl service is answering on the socket")

// Listen opens the API socket in dir (the state folder) and writes a new
// random token next to it. The caller must hold the single-instance lock.
//
// A socket file left by a crashed service is removed, but only if nothing
// answers on it: a live service's socket is never taken over.
func Listen(dir string) (net.Listener, string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	if err := privateDir(dir); err != nil {
		return nil, "", err
	}
	sock := filepath.Join(dir, SocketName)
	if len(sock) > 103 { // sun_path is 104 bytes on macOS, 108 elsewhere
		return nil, "", fmt.Errorf("socket path too long for the OS (%d bytes): %s; use a shorter RDL_STATE_DIR", len(sock), sock)
	}
	if _, err := os.Lstat(sock); err == nil {
		if c, err := net.DialTimeout("unix", sock, time.Second); err == nil {
			c.Close()
			return nil, "", fmt.Errorf("%w (%s)", ErrAnswering, sock)
		}
		if err := os.Remove(sock); err != nil {
			return nil, "", fmt.Errorf("remove stale socket: %w", err)
		}
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		return nil, "", err
	}
	if runtime.GOOS != "windows" {
		// The state folder is user-only (privateDir); this is belt and braces.
		if err := os.Chmod(sock, 0o600); err != nil {
			l.Close()
			return nil, "", err
		}
	}
	tok, err := NewToken()
	if err != nil {
		l.Close()
		return nil, "", err
	}
	if err := state.WriteFileAtomic(filepath.Join(dir, TokenName), []byte(tok+"\n"), 0o600); err != nil {
		l.Close()
		return nil, "", err
	}
	return l, tok, nil
}

// NewToken returns 32 random bytes as hex.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Cleanup removes the token file (the listener removes its socket when
// closed). Call it after the server stopped.
func Cleanup(dir string) {
	os.Remove(filepath.Join(dir, TokenName))
	os.Remove(filepath.Join(dir, SocketName))
}
