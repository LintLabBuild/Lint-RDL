package command

import (
	"context"
	"testing"
)

type fakeSetup struct{ calls []string }

func (f *fakeSetup) RunSetup(_ context.Context, c Command, _ bool) Result {
	f.calls = append(f.calls, SetupAction(c))
	return Result{OK: true}
}

// Only "status" may run away from the PC. Pinned here on purpose: adding
// an action to SetupRemoteActions must be a visible, reviewed change (the
// table test in internal/setup derives its list from this map, so it
// can't catch that).
func TestSetupRemoteAllowlist(t *testing.T) {
	if len(SetupRemoteActions) != 1 || !SetupRemoteActions["status"] {
		t.Fatalf("SetupRemoteActions = %v, want only status", SetupRemoteActions)
	}
}

// The dispatcher itself refuses at-the-PC actions for remote callers: the
// runner is never called (the runner's own check is a second layer, not
// the only one).
func TestDispatcherSetupGuard(t *testing.T) {
	fs := &fakeSetup{}
	d := &Dispatcher{Setup: fs}
	web := Identity{ID: "web:owner", Via: "web", Role: RoleOwner}
	remote := []struct {
		ctx context.Context
		id  Identity
	}{
		{context.Background(), web},
		{WithAtPC(context.Background(), false), web},
		{WithAtPC(context.Background(), true), Identity{ID: "telegram:1", Via: "telegram", Role: RoleOwner}},
		{WithAtPC(context.Background(), true), Identity{ID: "mcp:x", Via: "mcp", Role: RoleOwner}},
		{WithAtPC(context.Background(), true), Identity{ID: "browser:chrome", Via: "browser", Role: RoleOwner}},
	}
	for _, a := range []string{"web-password", "telegram-token", "segments", "roots-add", "no-such-action"} {
		for _, r := range remote {
			res := d.runSetup(r.ctx, Command{Name: "setup", Args: []string{a}, Identity: r.id})
			if res.OK || res.Message != ErrNotAtPC.Error() {
				t.Errorf("%s by %s: %+v", a, r.id.ID, res)
			}
		}
	}
	if len(fs.calls) != 0 {
		t.Fatalf("runner called for remote callers: %v", fs.calls)
	}
	for _, r := range remote {
		if res := d.runSetup(r.ctx, Command{Name: "setup", Args: []string{"status"}, Identity: r.id}); !res.OK {
			t.Errorf("status by %s refused: %s", r.id.ID, res.Message)
		}
	}
	if res := d.runSetup(WithAtPC(context.Background(), true), Command{Name: "setup", Args: []string{"segments"}, Identity: web}); !res.OK {
		t.Errorf("web at the PC refused: %s", res.Message)
	}
	cli := Identity{ID: "cli:me", Via: "cli", Role: RoleOwner}
	if res := d.runSetup(context.Background(), Command{Name: "setup", Args: []string{"segments"}, Identity: cli}); !res.OK {
		t.Errorf("CLI owner refused: %s", res.Message)
	}
}
