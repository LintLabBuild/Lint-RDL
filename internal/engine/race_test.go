package engine

import (
	"context"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// TestRetryRightAfterFailure: as soon as Wait (or an event) reports a job
// as failed, Retry and Relink must work. Before the fix the job still
// counted as running for a moment, so Retry silently did nothing and
// Relink said "job is running" — a real race seen once in CI.
func TestRetryRightAfterFailure(t *testing.T) {
	content := testserver.Content(64<<10, 7)
	srv := testserver.New(content, testserver.Options{Status: 404})
	defer srv.Close()
	good := testserver.New(content, testserver.Options{})
	defer good.Close()
	// Hold every finishing run for a moment after its final state is set,
	// so the old race (state "failed" but still marked running) would be hit
	// every time instead of rarely.
	testHookRunEnding = func() { time.Sleep(50 * time.Millisecond) }
	defer func() { testHookRunEnding = nil }()
	e := newEnv(t)
	m := e.manager(t)
	defer m.Close()
	m.Start()
	for i := 0; i < 5; i++ {
		job, err := m.Add(AddRequest{URL: srv.FileURL(), AllowDuplicate: true})
		if err != nil {
			t.Fatal(err)
		}
		v := waitDone(t, m, job.ID, 10*time.Second)
		if v.State != state.StateFailed {
			t.Fatalf("expected failed, got %s", v.State)
		}
		// Immediately after seeing "failed": Retry must really run again
		// (one more request reaches the server), not silently do nothing.
		before := srv.Gets()
		if err := m.Retry(job.ID); err != nil {
			t.Fatalf("retry right after failure: %v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for srv.Gets() == before && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if srv.Gets() == before {
			t.Fatal("retry right after failure did nothing")
		}
		if v = waitDone(t, m, job.ID, 10*time.Second); v.State != state.StateFailed {
			t.Fatalf("retried job: %s", v.State)
		}
		if err := m.Relink(job.ID, good.FileURL(), ""); err != nil {
			t.Fatalf("relink right after failure: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		vs, err := m.Wait(ctx, job.ID)
		cancel()
		if err != nil || vs[0].State != state.StateDone {
			t.Fatalf("relinked job: %v %s %q", err, vs[0].State, vs[0].Error)
		}
	}
}
