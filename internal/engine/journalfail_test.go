package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// breakJournal makes every journal save fail: the journal folder becomes a
// plain file.
func breakJournal(t *testing.T, e *env) {
	t.Helper()
	dir := filepath.Join(e.stateD, "jobs")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func saveJob(t *testing.T, e *env, j *state.Job) {
	t.Helper()
	j.URL = "https://example.com/f.bin"
	j.CreatedAt = time.Now().UTC()
	if err := e.journal.Save(j); err != nil {
		t.Fatal(err)
	}
}

// A resume or retry that cannot be saved reports it and leaves the job as it was.
func TestResumeRetryRollBackWhenSaveFails(t *testing.T) {
	e := newEnv(t)
	saveJob(t, e, &state.Job{ID: "pausedjb", Dir: e.root, Name: "a.bin", State: state.StatePaused})
	saveJob(t, e, &state.Job{ID: "failedjb", Dir: e.root, Name: "b.bin", State: state.StateFailed, Error: "boom", Attempts: 3})
	m := e.manager(t)
	defer m.Close()
	breakJournal(t, e)
	if err := m.Resume("pausedjb"); err == nil {
		t.Fatal("resume reported success although the journal could not be saved")
	}
	if v, _ := m.Get("pausedjb"); v.State != state.StatePaused {
		t.Fatalf("resume left state %s, want paused", v.State)
	}
	if err := m.Retry("failedjb"); err == nil {
		t.Fatal("retry reported success although the journal could not be saved")
	}
	v, _ := m.Get("failedjb")
	if v.State != state.StateFailed || v.Error != "boom" || v.Attempts != 3 {
		t.Fatalf("retry changed the job: %+v", v)
	}
}

// A move whose journal save fails puts the file back.
func TestMoveRollsBackWhenSaveFails(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "f.bin")
	os.WriteFile(src, []byte("data"), 0o644)
	os.MkdirAll(filepath.Join(e.root, "dest"), 0o755)
	saveJob(t, e, &state.Job{ID: "movefail", Dir: e.root, Name: "f.bin", FinalPath: src, State: state.StateDone})
	m := e.manager(t)
	defer m.Close()
	breakJournal(t, e)
	if _, err := m.Move("movefail", "dest", ""); err == nil {
		t.Fatal("move reported success although the journal could not be saved")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("file was not put back: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(e.root, "dest")); len(ents) != 0 {
		t.Fatalf("file left in the destination: %v", ents)
	}
	v, _ := m.Get("movefail")
	if v.FinalPath != src || v.Dir != e.root || v.Name != "f.bin" {
		t.Fatalf("job points at %+v, want the old path", v)
	}
}

// Remove keeps the job listed when its journal entry cannot be deleted, and
// announces a removal when it works.
func TestRemoveNeedsJournalDelete(t *testing.T) {
	e := newEnv(t)
	var removed []string
	e.opts.OnEvent = func(ev Event) {
		if ev.Type == EvRemoved {
			removed = append(removed, ev.Job.ID)
		}
	}
	saveJob(t, e, &state.Job{ID: "stuckjob", Dir: e.root, Name: "a.bin", State: state.StateFailed})
	saveJob(t, e, &state.Job{ID: "freejob1", Dir: e.root, Name: "b.bin", State: state.StateFailed})
	m := e.manager(t)
	defer m.Close()
	// Make the entry undeletable: a non-empty folder where the file was.
	entry := filepath.Join(e.stateD, "jobs", "stuckjob.json")
	os.Remove(entry)
	os.MkdirAll(filepath.Join(entry, "x"), 0o755)
	if err := m.Remove("stuckjob"); err == nil {
		t.Fatal("remove reported success although the journal entry stayed")
	}
	if _, err := m.Get("stuckjob"); err != nil {
		t.Fatalf("job vanished from the list: %v", err)
	}
	if err := m.Remove("freejob1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("freejob1"); err != ErrNotFound {
		t.Fatalf("removed job still listed: %v", err)
	}
	if len(removed) != 1 || removed[0] != "freejob1" {
		t.Fatalf("removed events %v", removed)
	}
}

// The event hook may call back into the manager (the service's hook calls
// List for the power controller). Remove used to emit with its lock held,
// which deadlocked the whole service on the first Clear.
func TestRemoveEventHookMayCallManager(t *testing.T) {
	e := newEnv(t)
	var m *Manager
	e.opts.OnEvent = func(ev Event) {
		if ev.Type == EvRemoved {
			m.List()
		}
	}
	saveJob(t, e, &state.Job{ID: "donejob1", Dir: e.root, Name: "a.bin", State: state.StateFailed})
	m = e.manager(t)
	defer m.Close()
	done := make(chan error, 1)
	go func() { done <- m.Remove("donejob1") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Remove deadlocked: an event hook that calls List never returned")
	}
}
