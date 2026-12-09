package client

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lintlabbuild/lint-rdl/internal/api"
)

func TestFindNotRunning(t *testing.T) {
	dir := t.TempDir()
	if _, err := Find(dir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("empty folder: %v", err)
	}
	// A token left by a crashed service, without anyone on the socket.
	os.WriteFile(filepath.Join(dir, api.TokenName), []byte("abc\n"), 0o600)
	if _, err := Find(dir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stale token: %v", err)
	}
	os.WriteFile(filepath.Join(dir, api.SocketName), nil, 0o600)
	if _, err := Find(dir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stale socket file: %v", err)
	}
}
