package command

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/power"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

type fakePower struct {
	mu  sync.Mutex
	ran []power.Action
}

func (f *fakePower) Check(power.Action) error { return nil }
func (f *fakePower) Run(a power.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, a)
	return nil
}
func (f *fakePower) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ran)
}

type powerRig struct {
	d      *Dispatcher
	ex     *fakePower
	tick   chan time.Time
	mu     sync.Mutex
	events []power.Status
	audit  string
}

// newPowerRig: a dispatcher whose engine reports every state change to
// QueueChanged (as `rdl serve` wires it), a fake executor and a manual
// countdown clock.
func newPowerRig(t *testing.T) (*powerRig, *testserver.Server) {
	root, _ := policy.RealPath(t.TempDir())
	j, _ := state.OpenJournal(filepath.Join(t.TempDir(), "jobs"))
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	au, _ := state.OpenAudit(auditPath, 0)
	up := &policy.URLPolicy{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	paths := &policy.PathPolicy{Roots: []string{root}}
	r := &powerRig{ex: &fakePower{}, tick: make(chan time.Time), audit: auditPath}
	var d *Dispatcher
	m, err := engine.New(engine.Options{URLPolicy: up, Paths: paths, Journal: j, Disk: &policy.DiskGuard{}, MaxParallel: 1,
		OnEvent: func(ev engine.Event) {
			if ev.Type != engine.EvProgress && d != nil {
				d.QueueChanged()
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	d = &Dispatcher{M: m, Paths: paths, URLs: up, Audit: au}
	r.d = d
	d.Power = &power.Controller{Exec: r.ex, Countdown: 3 * time.Second,
		NewTicker: func(time.Duration) (<-chan time.Time, func()) { return r.tick, func() {} },
		BeforeRun: m.ReleaseAwake,
		OnChange: func(s power.Status) {
			r.mu.Lock()
			r.events = append(r.events, s)
			r.mu.Unlock()
		},
		Audit: func(by, what, result string) {
			au.Log(state.AuditEntry{Identity: by, Via: "power", Command: what, Result: result})
		},
	}
	srv := testserver.New(testserver.Content(4096, 1), testserver.Options{})
	t.Cleanup(srv.Close)
	return r, srv
}

func (r *powerRig) waitState(t *testing.T, want string) power.Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s := r.d.Power.Status(); s.State == want {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("power state %q, want %q", r.d.Power.Status().State, want)
	return power.Status{}
}

var pOwner = Identity{ID: "cli:me", Via: "cli", Role: RoleOwner}

func TestWhenDoneWithRealQueue(t *testing.T) {
	r, srv := newPowerRig(t)
	ctx := context.Background()
	var ids []string
	for i := 0; i < 3; i++ {
		res := r.d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL() + "?n=" + string(rune('a'+i))}, Identity: pOwner})
		if !res.OK {
			t.Fatal(res.Message)
		}
		ids = append(ids, res.Data.(*state.Job).ID)
	}
	// One job paused by a person: it must not keep the PC up forever.
	if res := r.d.Dispatch(ctx, Command{Name: "pause", Args: []string{ids[2]}, Identity: pOwner}); !res.OK {
		t.Fatal(res.Message)
	}
	res := r.d.Dispatch(ctx, Command{Name: "when-done", Args: []string{"shutdown"}, Identity: pOwner})
	if !res.OK || !strings.Contains(res.Message, "After 2 job(s) finish") {
		t.Fatalf("arm: %+v", res)
	}
	if st := res.Data.(power.Status); st.State != power.StateArmed || st.Waiting != 2 {
		t.Fatalf("status %+v", st)
	}
	r.d.M.Start()
	// Both jobs finish one after the other (MaxParallel 1); only then the
	// countdown starts.
	r.waitState(t, power.StateCountdown)
	for _, id := range ids[:2] {
		if j, _ := r.d.M.Get(id); j.State != state.StateDone {
			t.Fatalf("countdown started while %s is %s", id, j.State)
		}
	}
	for i := 0; i < 3; i++ {
		r.tick <- time.Now()
	}
	r.waitState(t, power.StateFired)
	if r.ex.count() != 1 || r.ex.ran[0] != power.Shutdown {
		t.Fatalf("ran %v", r.ex.ran)
	}
	r.mu.Lock()
	n := len(r.events)
	r.mu.Unlock()
	if n < 5 { // armed, countdown x3, running, fired
		t.Fatalf("events: %d", n)
	}
	b, _ := os.ReadFile(r.audit)
	for _, want := range []string{`"command":"when-done"`, `"countdown 3 s (when-done)"`, `"result":"fired"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("audit has no %s:\n%s", want, b)
		}
	}
}

func TestBusyStates(t *testing.T) {
	v := func(s state.JobState) engine.JobView { return engine.JobView{Job: state.Job{State: s}} }
	if n := Busy([]engine.JobView{v(state.StatePaused), v(state.StateFailed), v(state.StateDone), v(state.StateCancelled)}); n != 0 {
		t.Fatalf("paused/failed/done block: %d", n)
	}
	for _, s := range []state.JobState{state.StateQueued, state.StateRunning, state.StateRetrying, state.StateVerifying, state.StatePausedDisk, state.StatePausedNoDir} {
		if Busy([]engine.JobView{v(s), v(state.StatePaused)}) != 1 {
			t.Fatalf("%s does not block", s)
		}
	}
}

func TestPowerNowConfirmCancelAndRoles(t *testing.T) {
	r, _ := newPowerRig(t)
	ctx := context.Background()
	if res := r.d.Dispatch(ctx, Command{Name: "power", Args: []string{"sleep"}, Identity: pOwner}); res.OK || !strings.Contains(res.Message, "--confirm") {
		t.Fatalf("without --confirm: %+v", res)
	}
	user := Identity{ID: "telegram:1", Via: "telegram", Role: RoleUser}
	agent := Identity{ID: "mcp:a", Via: "mcp", Role: RoleAgent}
	for _, id := range []Identity{user, agent} {
		for _, name := range []string{"power", "when-done", "cancel-power"} {
			if res := r.d.Dispatch(ctx, Command{Name: name, Args: []string{"sleep"}, Flags: map[string]string{"confirm": "yes"}, Identity: id}); res.OK {
				t.Fatalf("%s ran %s", id.Role, name)
			}
		}
	}
	res := r.d.Dispatch(ctx, Command{Name: "power", Args: []string{"sleep"}, Flags: map[string]string{"confirm": "yes"}, Identity: pOwner})
	if !res.OK || res.Data.(power.Status).State != power.StateCountdown {
		t.Fatalf("power now: %+v", res)
	}
	r.tick <- time.Now()
	if res := r.d.Dispatch(ctx, Command{Name: "power", Args: []string{"status"}, Identity: pOwner}); res.Data.(power.Status).State != power.StateCountdown {
		t.Fatalf("status: %+v", res)
	}
	if res := r.d.Dispatch(ctx, Command{Name: "cancel-power", Identity: pOwner}); !res.OK || res.Data.(power.Status).State != power.StateCancelled {
		t.Fatalf("cancel: %+v", res)
	}
	if r.ex.count() != 0 {
		t.Fatal("action ran after cancel")
	}
	// The agent may when power.agent_can_power is on.
	r.d.Limits.AgentCanPower = true
	if res := r.d.Dispatch(ctx, Command{Name: "when-done", Args: []string{"sleep"}, Identity: agent}); !res.OK {
		t.Fatalf("agent with agent_can_power: %+v", res)
	}
	if res := r.d.Dispatch(ctx, Command{Name: "cancel-power", Identity: agent}); !res.OK {
		t.Fatal(res.Message)
	}
	b, _ := os.ReadFile(r.audit)
	if !strings.Contains(string(b), `"command":"cancel-power"`) || !strings.Contains(string(b), `"result":"denied"`) {
		t.Fatalf("audit:\n%s", b)
	}
	// Without a controller (no service): a clear error.
	r.d.Power = nil
	if res := r.d.Dispatch(ctx, Command{Name: "power", Args: []string{"status"}, Identity: pOwner}); res.OK || !strings.Contains(res.Message, "rdl serve") {
		t.Fatal(res.Message)
	}
}

type slowPower struct {
	started, release chan struct{}
}

func (s slowPower) Check(power.Action) error { return nil }
func (s slowPower) Run(power.Action) error {
	close(s.started)
	<-s.release
	return nil
}

// Once the countdown reached zero, cancel-power says it is too late
// instead of "nothing was set".
func TestCancelPowerTooLate(t *testing.T) {
	r, _ := newPowerRig(t)
	sp := slowPower{started: make(chan struct{}), release: make(chan struct{})}
	r.d.Power.Exec = sp
	r.d.Power.Countdown = time.Second
	ctx := context.Background()
	if res := r.d.Dispatch(ctx, Command{Name: "power", Args: []string{"sleep"}, Flags: map[string]string{"confirm": "yes"}, Identity: pOwner}); !res.OK {
		t.Fatal(res.Message)
	}
	r.tick <- time.Now()
	<-sp.started
	res := r.d.Dispatch(ctx, Command{Name: "cancel-power", Identity: pOwner})
	if res.OK || !strings.Contains(res.Message, "too late") {
		t.Fatalf("cancel while running: %+v", res)
	}
	close(sp.release)
	r.waitState(t, power.StateFired)
}
