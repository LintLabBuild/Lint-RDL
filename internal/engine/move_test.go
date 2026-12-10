package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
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

// A failed rename says why: another drive, a vanished file, or other.
func TestMoveErrorMessages(t *testing.T) {
	cross := syscall.EXDEV
	if runtime.GOOS == "windows" {
		cross = errNotSameDevice
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{&os.LinkError{Op: "rename", Old: "a", New: "b", Err: cross}, "another drive"},
		{&os.LinkError{Op: "rename", Old: "a", New: "b", Err: fs.ErrNotExist}, "no longer there"},
		{&os.LinkError{Op: "rename", Old: "a", New: "b", Err: fs.ErrPermission}, "in use"},
	} {
		if got := moveError(c.err); !strings.Contains(got.Error(), c.want) || !errors.Is(got, c.err) {
			t.Errorf("moveError(%v) = %v, want %q", c.err, got, c.want)
		}
	}
}

// Two moves of the same job at once run one after the other: the file
// exists once and the job points at it (on Windows both renames could
// succeed through separate handles and leave the job pointing wrong).
func TestConcurrentMoves(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "f.bin")
	os.WriteFile(src, []byte("data"), 0o644)
	for _, d := range []string{"a", "b"} {
		os.MkdirAll(filepath.Join(e.root, d), 0o755)
	}
	now := time.Now().UTC()
	if err := e.journal.Save(&state.Job{ID: "movejob1", URL: "https://example.com/f.bin", Dir: e.root, Name: "f.bin",
		FinalPath: src, State: state.StateDone, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	m := e.manager(t)
	defer m.Close()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, d := range []string{"a", "b"} {
		wg.Add(1)
		go func(i int, d string) {
			defer wg.Done()
			_, errs[i] = m.Move("movejob1", d, "test")
		}(i, d)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	v, _ := m.Get("movejob1")
	// Moves run one after the other, so both succeed: the second moves
	// the file on from where the first put it.
	if ok != 2 {
		t.Fatalf("moves not serialized: %v", errs)
	}
	if b, err := os.ReadFile(v.FinalPath); err != nil || string(b) != "data" {
		t.Fatalf("job points at %s: %v", v.FinalPath, err)
	}
	n := 0
	for _, d := range []string{"", "a", "b"} {
		ents, _ := os.ReadDir(filepath.Join(e.root, d))
		for _, en := range ents {
			if !en.IsDir() {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d files after concurrent moves, want 1 (no leftover placeholders)", n)
	}
}
