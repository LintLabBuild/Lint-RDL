package engine

import (
	"os"
	"path/filepath"
	"testing"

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
