package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

func TestMarkMissing(t *testing.T) {
	dir := t.TempDir()
	there := filepath.Join(dir, "there.bin")
	if err := os.WriteFile(there, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	mk := func(st state.JobState, final string) JobView {
		return JobView{Job: state.Job{State: st, Dir: dir, Name: "gone.bin", FinalPath: final}}
	}
	views := []JobView{
		mk(state.StateDone, there),                           // exists
		mk(state.StateDone, filepath.Join(dir, "no.bin")),    // deleted
		mk(state.StateDone, ""),                              // falls back to Dir/Name: deleted
		mk(state.StateRunning, filepath.Join(dir, "no.bin")), // not finished: never flagged
	}
	markMissing(views)
	want := []bool{false, true, true, false}
	for i, v := range views {
		if v.FileMissing != want[i] {
			t.Errorf("view %d: FileMissing=%v, want %v", i, v.FileMissing, want[i])
		}
	}
}

// Get (what `status` returns) flags a deleted file too, not just List.
func TestGetMarksMissing(t *testing.T) {
	e := newEnv(t)
	f := filepath.Join(e.root, "f.bin")
	os.WriteFile(f, []byte("x"), 0o644)
	if err := e.journal.Save(&state.Job{ID: "gone0001", URL: "https://example.com/f.bin", Dir: e.root, Name: "f.bin", FinalPath: f, State: state.StateDone, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	m := e.manager(t)
	defer m.Close()
	if v, _ := m.Get("gone0001"); v.FileMissing {
		t.Fatal("present file flagged missing")
	}
	os.Remove(f)
	if v, _ := m.Get("gone0001"); !v.FileMissing {
		t.Fatal("deleted file not flagged")
	}
}
