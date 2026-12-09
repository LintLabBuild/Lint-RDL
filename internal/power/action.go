package power

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Action is a power action.
type Action string

// Actions.
const (
	Nothing   Action = "nothing"
	Sleep     Action = "sleep"
	Hibernate Action = "hibernate"
	Shutdown  Action = "shutdown"
)

// ParseAction accepts sleep, hibernate, shutdown (also "shut-down",
// "poweroff") and nothing (also "none", "off").
func ParseAction(s string) (Action, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "sleep", "suspend":
		return Sleep, nil
	case "hibernate":
		return Hibernate, nil
	case "shutdown", "shut-down", "poweroff":
		return Shutdown, nil
	case "nothing", "none", "off":
		return Nothing, nil
	}
	return "", fmt.Errorf("unknown power action %q (sleep, hibernate, shutdown or nothing)", s)
}

// Verb is the action for people: "sleep", "hibernate", "shut down".
func (a Action) Verb() string {
	if a == Shutdown {
		return "shut down"
	}
	return string(a)
}

// Executor runs a power action on this machine. Tests use a fake; the
// real one is System().
type Executor interface {
	// Check reports whether the action can run here (e.g. hibernate is
	// turned off in Windows).
	Check(Action) error
	// Run does it. For sleep it returns after the PC wakes up again.
	Run(Action) error
}

// runArgv runs a fixed command line: absolute path, fixed arguments, no
// shell. It is a variable so tests never run a real power command.
var runArgv = func(argv []string) error {
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return fmt.Errorf("%v: %s", err, s)
		}
		return err
	}
	return nil
}

// DryRun is an executor that only records what it would do. `rdl serve`
// uses it when RDL_POWER_DRYRUN=1 (browser tests, demos).
type DryRun struct {
	Logf func(format string, a ...any)
}

// Check always allows.
func (d DryRun) Check(Action) error { return nil }

// Run logs the action.
func (d DryRun) Run(a Action) error {
	if d.Logf != nil {
		d.Logf("power: dry run: would %s now", a.Verb())
	}
	return nil
}

// States of a Controller.
const (
	StateIdle      = "idle"
	StateArmed     = "armed"     // when-done: waits for the queue
	StateCountdown = "countdown" // the action runs when Remaining reaches 0
	StateRunning   = "running"   // the countdown reached 0; the action is running
	StateFired     = "fired"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

// Status is what every interface shows.
type Status struct {
	State     string `json:"state"`
	Action    Action `json:"action,omitempty"`
	Reason    string `json:"reason,omitempty"` // when-done | now
	By        string `json:"by,omitempty"`
	Remaining int    `json:"remaining,omitempty"` // seconds left in the countdown
	Countdown int    `json:"countdown"`           // countdown length in seconds
	Waiting   int    `json:"waiting"`             // jobs the queue still waits for
	Message   string `json:"message"`
}

// Pending reports whether something is armed or counting down.
func (s Status) Pending() bool { return s.State == StateArmed || s.State == StateCountdown }

// Controller holds the armed action and runs the countdown. It lives in
// memory only: restarting rdl forgets an armed action.
type Controller struct {
	Exec      Executor
	Countdown time.Duration // default 60 s
	// NewTicker makes the 1-second countdown ticker (tests inject one).
	NewTicker func(time.Duration) (<-chan time.Time, func())
	// BeforeRun runs just before the action (release keep-awake).
	BeforeRun func()
	// OnChange receives every change, including each countdown second.
	// It is called with the controller's lock held and must not block or
	// call back into the controller.
	OnChange func(Status)
	// Audit records countdown starts, automatic cancels and the action.
	Audit func(by, what, result string)

	mu   sync.Mutex
	st   Status
	busy bool // the queue had work since the action was armed
	stop chan struct{}
}

// ErrCounting: a countdown is already running.
var ErrCounting = errors.New("a power action is already counting down; cancel it first (cancel-power)")

// ErrRunning: the countdown reached zero and the action is running now.
var ErrRunning = errors.New("a power action is running right now; try again when it has finished")

func (c *Controller) secs() int {
	n := int((c.Countdown + time.Second - 1) / time.Second)
	if n <= 0 {
		n = 60
	}
	return n
}

// Status returns the current state.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusLocked()
}

func (c *Controller) statusLocked() Status {
	st := c.st
	if st.State == "" {
		st.State = StateIdle
		st.Message = "No power action is set."
	}
	st.Countdown = c.secs()
	return st
}

func (c *Controller) emitLocked() {
	if c.OnChange != nil {
		c.OnChange(c.statusLocked())
	}
}

func (c *Controller) audit(by, what, result string) {
	if c.Audit != nil {
		c.Audit(by, what, result)
	}
}

// Arm sets the action to run when the queue is done. busy says whether
// the queue has work right now; if it has none, the action waits for the
// next downloads to finish. Nothing disarms.
func (c *Controller) Arm(a Action, by string, busy bool) (Status, error) {
	if a != Nothing {
		if err := c.Exec.Check(a); err != nil {
			return c.Status(), err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.State == StateRunning {
		return c.statusLocked(), ErrRunning
	}
	if c.st.State == StateCountdown && !(a == Nothing && c.st.Reason == "when-done") {
		return c.statusLocked(), ErrCounting
	}
	if a == Nothing {
		c.stopLocked()
		c.st = Status{State: StateIdle, By: by, Message: "When done: nothing."}
		c.emitLocked()
		return c.statusLocked(), nil
	}
	c.busy = busy
	msg := "When the downloads finish, the PC will " + a.Verb() + " (after a " + fmt.Sprint(c.secs()) + " s countdown)."
	if !busy {
		msg = "Nothing is downloading now. When the next downloads finish, the PC will " + a.Verb() + " (after a " + fmt.Sprint(c.secs()) + " s countdown)."
	}
	c.st = Status{State: StateArmed, Action: a, Reason: "when-done", By: by, Message: msg}
	c.emitLocked()
	return c.statusLocked(), nil
}

// Now starts the countdown for a at once.
func (c *Controller) Now(a Action, by string) (Status, error) {
	if a == Nothing {
		return c.Status(), errors.New("power needs sleep, hibernate or shutdown")
	}
	if err := c.Exec.Check(a); err != nil {
		return c.Status(), err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.State == StateRunning {
		return c.statusLocked(), ErrRunning
	}
	if c.st.State == StateCountdown {
		return c.statusLocked(), ErrCounting
	}
	c.startLocked(a, by, "now")
	return c.statusLocked(), nil
}

// Cancel stops an armed action or a countdown. false: nothing was set.
func (c *Controller) Cancel(by string) (Status, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.st.Pending() {
		return c.statusLocked(), false
	}
	a := c.st.Action
	c.stopLocked()
	c.st = Status{State: StateCancelled, Action: a, By: by, Message: "Cancelled: the PC will not " + a.Verb() + "."}
	c.emitLocked()
	return c.statusLocked(), true
}

// QueueChanged tells the controller whether the queue has work. An armed
// action starts its countdown when the queue becomes empty after having
// had work; new work during a when-done countdown stops it and waits
// again.
func (c *Controller) QueueChanged(busy bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.st.State {
	case StateArmed:
		if busy {
			c.busy = true
			return
		}
		if c.busy {
			c.startLocked(c.st.Action, c.st.By, "when-done")
		}
	case StateCountdown:
		if busy && c.st.Reason == "when-done" {
			c.stopLocked()
			c.busy = true
			c.st = Status{State: StateArmed, Action: c.st.Action, Reason: "when-done", By: c.st.By,
				Message: "New downloads started: the countdown stopped. The PC will " + c.st.Action.Verb() + " when they finish."}
			c.audit(c.st.By, "power "+string(c.st.Action), "countdown stopped: new downloads")
			c.emitLocked()
		}
	}
}

func (c *Controller) stopLocked() {
	if c.stop != nil {
		close(c.stop)
		c.stop = nil
	}
}

func (c *Controller) startLocked(a Action, by, reason string) {
	n := c.secs()
	stop := make(chan struct{})
	c.stop = stop
	c.st = Status{State: StateCountdown, Action: a, Reason: reason, By: by, Remaining: n,
		Message: fmt.Sprintf("The PC will %s in %d s. Cancel to stop it.", a.Verb(), n)}
	c.audit(by, "power "+string(a), "countdown "+fmt.Sprint(n)+" s ("+reason+")")
	c.emitLocked()
	tick, done := c.ticker()
	go c.run(stop, tick, done)
}

func (c *Controller) ticker() (<-chan time.Time, func()) {
	if c.NewTicker != nil {
		return c.NewTicker(time.Second)
	}
	t := time.NewTicker(time.Second)
	return t.C, t.Stop
}

func (c *Controller) run(stop chan struct{}, tick <-chan time.Time, done func()) {
	defer done()
	for {
		select {
		case <-stop:
			return
		case <-tick:
		}
		c.mu.Lock()
		if c.stop != stop {
			c.mu.Unlock()
			return
		}
		c.st.Remaining--
		if c.st.Remaining > 0 {
			c.st.Message = fmt.Sprintf("The PC will %s in %d s. Cancel to stop it.", c.st.Action.Verb(), c.st.Remaining)
			c.emitLocked()
			c.mu.Unlock()
			continue
		}
		// Zero: from here on cancel has nothing to stop, and new
		// downloads, arm and power now leave the running action alone
		// (it must never start twice).
		c.stop = nil
		a, by := c.st.Action, c.st.By
		c.st.State = StateRunning
		c.st.Remaining = 0
		c.st.Message = "Running: " + a.Verb() + " now."
		c.emitLocked()
		c.mu.Unlock()

		if c.BeforeRun != nil {
			c.BeforeRun()
		}
		err := c.Exec.Run(a)

		c.mu.Lock()
		if err != nil {
			c.st = Status{State: StateFailed, Action: a, By: by, Message: "Could not " + a.Verb() + ": " + err.Error()}
			c.audit(by, "power "+string(a), "error: "+err.Error())
		} else {
			c.st = Status{State: StateFired, Action: a, By: by, Message: "Ran " + a.Verb() + "."}
			c.audit(by, "power "+string(a), "fired")
		}
		c.emitLocked()
		c.mu.Unlock()
		return
	}
}
