package power

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeExec records actions instead of running them.
type fakeExec struct {
	mu       sync.Mutex
	ran      []Action
	checkErr error
	runErr   error
	order    *[]string
}

func (f *fakeExec) Check(Action) error { return f.checkErr }
func (f *fakeExec) Run(a Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, a)
	if f.order != nil {
		*f.order = append(*f.order, "run "+string(a))
	}
	return f.runErr
}
func (f *fakeExec) actions() []Action {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Action(nil), f.ran...)
}

type rig struct {
	c      *Controller
	ex     *fakeExec
	tick   chan time.Time
	mu     sync.Mutex
	events []Status
	audit  []string
	order  []string
}

func newRig(secs int) *rig {
	r := &rig{tick: make(chan time.Time)}
	r.ex = &fakeExec{order: &r.order}
	r.c = &Controller{
		Exec:      r.ex,
		Countdown: time.Duration(secs) * time.Second,
		NewTicker: func(time.Duration) (<-chan time.Time, func()) { return r.tick, func() {} },
		BeforeRun: func() { r.order = append(r.order, "release keep-awake") },
		OnChange: func(s Status) {
			r.mu.Lock()
			r.events = append(r.events, s)
			r.mu.Unlock()
		},
		Audit: func(by, what, result string) {
			r.mu.Lock()
			r.audit = append(r.audit, by+" "+what+" "+result)
			r.mu.Unlock()
		},
	}
	return r
}

// step sends one countdown tick (blocks until the countdown took it).
func (r *rig) step(t *testing.T) {
	t.Helper()
	select {
	case r.tick <- time.Now():
	case <-time.After(5 * time.Second):
		t.Fatal("countdown not running")
	}
}

func (r *rig) waitState(t *testing.T, want string) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := r.c.Status(); s.State == want {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state %q, want %q", r.c.Status().State, want)
	return Status{}
}

func TestWhenDoneFiresOnlyWhenQueueEmpties(t *testing.T) {
	r := newRig(3)
	if _, err := r.c.Arm(Shutdown, "cli:me", true); err != nil {
		t.Fatal(err)
	}
	r.c.QueueChanged(true) // one job finished, others still running
	if s := r.c.Status(); s.State != StateArmed {
		t.Fatalf("fired while busy: %+v", s)
	}
	r.c.QueueChanged(false) // last job finished
	s := r.c.Status()
	if s.State != StateCountdown || s.Remaining != 3 || s.Reason != "when-done" {
		t.Fatalf("no countdown: %+v", s)
	}
	r.step(t)
	r.step(t)
	deadline := time.Now().Add(5 * time.Second)
	for r.c.Status().Remaining != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s := r.c.Status(); s.Remaining != 1 {
		t.Fatalf("remaining %d", s.Remaining)
	}
	r.step(t)
	r.waitState(t, StateFired)
	if a := r.ex.actions(); len(a) != 1 || a[0] != Shutdown {
		t.Fatalf("ran %v", a)
	}
	if strings.Join(r.order, ",") != "release keep-awake,run shutdown" {
		t.Fatalf("keep-awake not released first: %v", r.order)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var countdowns int
	for _, e := range r.events {
		if e.State == StateCountdown {
			countdowns++
		}
	}
	if countdowns < 3 {
		t.Fatalf("countdown events: %d", countdowns)
	}
	if len(r.audit) != 2 || !strings.Contains(r.audit[0], "countdown 3 s") || !strings.HasSuffix(r.audit[1], "fired") {
		t.Fatalf("audit: %q", r.audit)
	}
}

func TestWhenDoneArmedOnEmptyQueueWaitsForWork(t *testing.T) {
	r := newRig(2)
	st, _ := r.c.Arm(Sleep, "cli:me", false)
	if !strings.Contains(st.Message, "Nothing is downloading") {
		t.Fatal(st.Message)
	}
	r.c.QueueChanged(false) // still nothing: no countdown
	if r.c.Status().State != StateArmed {
		t.Fatal("fired with an empty queue that never had work")
	}
	r.c.QueueChanged(true)
	r.c.QueueChanged(false)
	if r.c.Status().State != StateCountdown {
		t.Fatal("no countdown after the work finished")
	}
}

func TestNewWorkStopsWhenDoneCountdown(t *testing.T) {
	r := newRig(5)
	r.c.Arm(Sleep, "cli:me", true)
	r.c.QueueChanged(false)
	r.step(t)
	r.c.QueueChanged(true) // a new download was added
	if s := r.c.Status(); s.State != StateArmed {
		t.Fatalf("countdown kept going: %+v", s)
	}
	r.c.QueueChanged(false)
	if s := r.c.Status(); s.State != StateCountdown || s.Remaining != 5 {
		t.Fatalf("not restarted: %+v", s)
	}
	if len(r.ex.actions()) != 0 {
		t.Fatal("ran")
	}
}

func TestCancelDuringCountdown(t *testing.T) {
	r := newRig(3)
	if _, err := r.c.Now(Hibernate, "web:owner"); err != nil {
		t.Fatal(err)
	}
	r.step(t)
	st, ok := r.c.Cancel("telegram:1")
	if !ok || st.State != StateCancelled || st.By != "telegram:1" {
		t.Fatalf("cancel: %+v %v", st, ok)
	}
	// The ticker is no longer read: nothing runs.
	select {
	case r.tick <- time.Now():
		t.Fatal("countdown still running after cancel")
	case <-time.After(50 * time.Millisecond):
	}
	if len(r.ex.actions()) != 0 {
		t.Fatal("action ran after cancel")
	}
	if _, ok := r.c.Cancel("x"); ok {
		t.Fatal("second cancel reported success")
	}
	// Arm, then disarm with Nothing.
	r.c.Arm(Shutdown, "cli:me", true)
	if st, _ := r.c.Arm(Nothing, "cli:me", true); st.State != StateIdle {
		t.Fatalf("disarm: %+v", st)
	}
}

func TestNowRefusedWhileCounting(t *testing.T) {
	r := newRig(3)
	r.c.Now(Sleep, "a")
	if _, err := r.c.Now(Shutdown, "b"); !errors.Is(err, ErrCounting) {
		t.Fatal(err)
	}
	if _, err := r.c.Arm(Shutdown, "b", true); !errors.Is(err, ErrCounting) {
		t.Fatal(err)
	}
	if _, err := r.c.Now(Nothing, "b"); err == nil {
		t.Fatal("power nothing accepted")
	}
	r.c.Cancel("a")
}

func TestExecutorErrorsReported(t *testing.T) {
	r := newRig(1)
	r.ex.checkErr = errors.New("hibernate is turned off on this PC")
	if _, err := r.c.Now(Hibernate, "a"); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("check error not reported: %v", err)
	}
	if _, err := r.c.Arm(Hibernate, "a", true); err == nil {
		t.Fatal("armed despite check error")
	}
	r.ex.checkErr = nil
	r.ex.runErr = errors.New("interactive authentication required")
	r.c.Now(Sleep, "a")
	r.step(t)
	s := r.waitState(t, StateFailed)
	if !strings.Contains(s.Message, "interactive authentication required") {
		t.Fatal(s.Message)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if last := r.audit[len(r.audit)-1]; !strings.Contains(last, "error: interactive") {
		t.Fatal(last)
	}
}

func TestParseAction(t *testing.T) {
	for in, want := range map[string]Action{"sleep": Sleep, "Hibernate": Hibernate, "shutdown": Shutdown, "shut-down": Shutdown, "nothing": Nothing} {
		if a, err := ParseAction(in); err != nil || a != want {
			t.Fatalf("%s: %v %v", in, a, err)
		}
	}
	if _, err := ParseAction("reboot"); err == nil {
		t.Fatal("reboot accepted")
	}
}

func TestReleaseAll(t *testing.T) {
	var a Awake
	released := 0
	a.count, a.rel = 2, func() { released++ }
	a.ReleaseAll()
	if a.count != 0 || a.rel != nil || released != 1 {
		t.Fatal("not released")
	}
	a.Release() // a job ending later is harmless
	if a.count != 0 {
		t.Fatal("count went negative")
	}
}

// blockExec blocks in Run until released (like SetSuspendState, which
// returns only after the PC wakes up).
type blockExec struct {
	mu      sync.Mutex
	runs    int
	started chan struct{}
	release chan struct{}
}

func (b *blockExec) Check(Action) error { return nil }
func (b *blockExec) Run(Action) error {
	b.mu.Lock()
	b.runs++
	b.mu.Unlock()
	b.started <- struct{}{}
	<-b.release
	return nil
}

// While the action runs (the PC sleeps; on wake the queue resumes),
// new work, Cancel, Arm and Now must not re-arm or start a second
// countdown: the action never fires twice.
func TestActionRunsOnlyOnce(t *testing.T) {
	r := newRig(1)
	bx := &blockExec{started: make(chan struct{}, 4), release: make(chan struct{})}
	r.c.Exec = bx
	r.c.Arm(Sleep, "cli:me", true)
	r.c.QueueChanged(false)
	r.step(t)
	<-bx.started
	if s := r.c.Status(); s.State != StateRunning || s.Pending() {
		t.Fatalf("while running: %+v", s)
	}
	r.c.QueueChanged(true) // jobs resume after waking up
	r.c.QueueChanged(false)
	if s := r.c.Status(); s.State != StateRunning {
		t.Fatalf("re-armed while running: %+v", s)
	}
	if _, ok := r.c.Cancel("x"); ok {
		t.Fatal("cancel reported success while running")
	}
	if _, err := r.c.Now(Shutdown, "x"); !errors.Is(err, ErrRunning) {
		t.Fatalf("now while running: %v", err)
	}
	if _, err := r.c.Arm(Shutdown, "x", true); !errors.Is(err, ErrRunning) {
		t.Fatalf("arm while running: %v", err)
	}
	close(bx.release)
	r.waitState(t, StateFired)
	select {
	case r.tick <- time.Now():
		t.Fatal("a second countdown is running")
	case <-time.After(50 * time.Millisecond):
	}
	bx.mu.Lock()
	defer bx.mu.Unlock()
	if bx.runs != 1 {
		t.Fatalf("ran %d times", bx.runs)
	}
}
