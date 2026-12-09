package command

import (
	"errors"
	"fmt"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/power"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// ErrNoPower: power actions run only in the background service.
var ErrNoPower = errors.New("power actions run in the background service; start it with `rdl serve`")

// Busy counts the jobs a when-done action waits for: queued, running,
// retrying, verifying and the ones paused by rdl itself (disk full,
// folder missing). Jobs paused by a person, failed, done and cancelled
// don't count. A torrent counts until its client reports it done.
func Busy(views []engine.JobView) int {
	n := 0
	for _, v := range views {
		switch v.State {
		case state.StateQueued, state.StateRunning, state.StateRetrying, state.StateVerifying,
			state.StatePausedDisk, state.StatePausedNoDir:
			n++
		}
	}
	return n
}

// QueueChanged tells the power controller whether the queue still has
// work. The service calls it after every job state change.
func (d *Dispatcher) QueueChanged() {
	if d.Power != nil && d.M != nil {
		d.Power.QueueChanged(Busy(d.M.List()) > 0)
	}
}

func (d *Dispatcher) runPower(name string, c Command) Result {
	if d.Power == nil {
		return fail(ErrNoPower)
	}
	busy := Busy(d.M.List())
	ok := func(st power.Status) Result {
		st.Waiting = busy
		return Result{OK: true, Message: st.Message, Data: st}
	}
	bad := func(st power.Status, err error) Result {
		st.Waiting = busy
		return Result{OK: false, Message: err.Error(), Data: st}
	}
	switch name {
	case "cancel-power":
		st, was := d.Power.Cancel(c.Identity.ID)
		if !was && st.State == power.StateRunning {
			return bad(st, fmt.Errorf("too late to cancel: the PC is going to %s right now", st.Action.Verb()))
		}
		if !was {
			return ok(power.Status{State: st.State, Countdown: st.Countdown, Message: "No power action was set."})
		}
		return ok(st)
	case "when-done":
		if err := needArgs(c, 1, "when-done <sleep|hibernate|shutdown|nothing>"); err != nil {
			return fail(err)
		}
		a, err := power.ParseAction(c.Args[0])
		if err != nil {
			return fail(err)
		}
		st, err := d.Power.Arm(a, c.Identity.ID, busy > 0)
		if err != nil {
			return bad(st, err)
		}
		if a != power.Nothing && busy > 0 {
			st.Message = fmt.Sprintf("After %d job(s) finish, the PC will %s (after a %d s countdown you can cancel).", busy, a.Verb(), st.Countdown)
		}
		return ok(st)
	}
	// power <action> --confirm | power status
	usage := "power <sleep|hibernate|shutdown> --confirm | power status"
	if err := needArgs(c, 1, usage); err != nil {
		return fail(err)
	}
	if c.Args[0] == "status" {
		return ok(d.Power.Status())
	}
	a, err := power.ParseAction(c.Args[0])
	if err != nil || a == power.Nothing {
		return fail(fmt.Errorf("usage: %s", usage))
	}
	if c.Flag("confirm") != "yes" {
		return fail(fmt.Errorf("this will %s the PC after a %d s countdown; add --confirm to go ahead", a.Verb(), d.Power.Status().Countdown))
	}
	st, err := d.Power.Now(a, c.Identity.ID)
	if err != nil {
		return bad(st, err)
	}
	return ok(st)
}
