package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/power"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// cmdPower runs when-done, power and cancel-power in the background
// service (the countdown and the queue live there).
func cmdPower(name string, args []string, w io.Writer) error {
	fs := newFlags(name)
	confirm := fs.Bool("confirm", false, "")
	asJSON := fs.Bool("json", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a, err := openAny(false)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	flags := map[string]string{}
	if *confirm {
		flags["confirm"] = "yes"
	}
	res := a.dispatch(ctx, name, pos, flags)
	if *asJSON {
		printJSON(w, res)
		return resultErr(res)
	}
	if !res.OK {
		return resultErr(res)
	}
	fmt.Fprintln(w, res.Message)
	if st, ok := res.Data.(power.Status); ok && st.Pending() {
		fmt.Fprintf(w, "Cancel with `rdl cancel-power` (or the Cancel button in the web UI / Telegram).\n")
	}
	return nil
}

// newPowerController sets up power actions for `rdl serve`. Armed actions
// live in memory only: stopping or restarting the service cancels them.
// RDL_POWER_DRYRUN=1 only logs the action (browser tests, demos).
func newPowerController(a *app, publish func(engine.Event), logf func(string, ...any)) *power.Controller {
	var ex power.Executor = power.System()
	if os.Getenv("RDL_POWER_DRYRUN") == "1" {
		ex = power.DryRun{Logf: logf}
		logf("power actions: dry run (RDL_POWER_DRYRUN=1): nothing will really sleep or shut down")
	}
	return &power.Controller{
		Exec:      ex,
		Countdown: time.Duration(a.cfg.Power.CountdownSeconds) * time.Second,
		BeforeRun: a.m.ReleaseAwake,
		OnChange: func(st power.Status) {
			publish(engine.Event{Type: engine.EvPower, Message: st.Message, Power: &st})
		},
		Audit: func(by, what, result string) {
			a.audit.Log(state.AuditEntry{Identity: by, Via: "power", Command: what, Result: result})
			logf("%s: %s (set by %s)", what, result, by)
		},
	}
}
