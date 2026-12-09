package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// Git repositories and files that left the save folders are not moved.
func TestMoveRefusals(t *testing.T) {
	e := newEnv(t)
	repo := filepath.Join(e.root, "repo")
	os.MkdirAll(filepath.Join(repo, "src"), 0o755)
	os.MkdirAll(filepath.Join(e.root, "dest"), 0o755)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "f.bin"), []byte("x"), 0o644)
	now := time.Now().UTC()
	for _, j := range []*state.Job{
		{ID: "gitjob1", Kind: "git", URL: "https://github.com/a/b", Dir: e.root, Name: "repo", FinalPath: repo, State: state.StateDone, CreatedAt: now},
		{ID: "outside1", URL: "https://example.com/f.bin", Dir: outside, Name: "f.bin", FinalPath: filepath.Join(outside, "f.bin"), State: state.StateDone, CreatedAt: now},
	} {
		if err := e.journal.Save(j); err != nil {
			t.Fatal(err)
		}
	}
	m := e.manager(t)
	defer m.Close()
	if _, err := m.Move("gitjob1", "dest", ""); err == nil || !strings.Contains(err.Error(), "Git") {
		t.Fatalf("git repo moved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "src")); err != nil {
		t.Fatal("repo touched")
	}
	if _, err := m.Move("outside1", "dest", ""); err == nil {
		t.Fatal("moved a file from outside the save folders")
	}
	if _, err := os.Stat(filepath.Join(outside, "f.bin")); err != nil {
		t.Fatal("outside file touched")
	}
	if _, err := m.Move("nosuchjob", "dest", ""); err != ErrNotFound {
		t.Fatalf("unknown job: %v", err)
	}
}
