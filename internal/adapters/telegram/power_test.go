package telegram

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/power"
)

type recPower struct {
	mu  sync.Mutex
	ran []power.Action
}

func (r *recPower) Check(power.Action) error { return nil }
func (r *recPower) Run(a power.Action) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, a)
	return nil
}

// The /whendone and /power flows against the fake Bot API: a question
// with Confirm / Cancel, then a countdown message for every owner with a
// Cancel button, edited as it counts, and cancel works.
func TestPowerFlow(t *testing.T) {
	tick := make(chan time.Time)
	ex := &recPower{}
	var botMu sync.Mutex
	var bot *Bot
	x := setup(t, func(c *Config) {
		c.PowerEditEvery = 30 * time.Millisecond
		c.Runner.(*command.Dispatcher).Power = &power.Controller{Exec: ex, Countdown: 5 * time.Second,
			NewTicker: func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} },
			OnChange: func(st power.Status) {
				botMu.Lock()
				b := bot
				botMu.Unlock()
				if b != nil {
					b.Publish(engine.Event{Type: engine.EvPower, Power: &st})
				}
			}}
	})
	botMu.Lock()
	bot = x.bot
	botMu.Unlock()

	// A user may not.
	x.f.say(alice, alice, "/whendone shutdown")
	x.f.waitFor(0, "refusal", func(c call) bool { return c.chat() == alice && strings.Contains(c.text(), "not allowed") })

	// The owner: question first, nothing armed yet.
	from := x.f.count()
	x.f.say(olga, olga, "/whendone shutdown")
	q, i := x.f.waitFor(from, "question", func(c call) bool {
		return c.chat() == olga && strings.Contains(c.text(), "Shut down after the next downloads finish?")
	})
	if st := x.disp.Power.Status(); st.State != power.StateIdle {
		t.Fatalf("armed before Confirm: %+v", st)
	}
	bt := q.buttons()
	if bt["Confirm"] == "" || bt["Cancel"] == "" {
		t.Fatalf("buttons: %v", bt)
	}
	x.f.tap(alice, bt["Confirm"], 1000) // someone else's button: refused
	x.f.tap(olga, bt["Confirm"], 1000)
	x.f.waitFor(i, "armed", func(c call) bool {
		return c.Method == "editMessageText" && strings.Contains(c.text(), "next downloads finish")
	})
	if st := x.disp.Power.Status(); st.State != power.StateArmed || st.Action != power.Shutdown {
		t.Fatalf("not armed: %+v", st)
	}
	x.f.say(olga, olga, "/cancelpower")
	x.f.waitFor(i, "cancel reply", func(c call) bool { return c.chat() == olga && strings.Contains(c.text(), "Cancelled") })

	// Power now: confirm, then the countdown message with a Cancel button.
	from = x.f.count()
	x.f.say(olga, olga, "/power sleep")
	q, i = x.f.waitFor(from, "question", func(c call) bool { return strings.Contains(c.text(), "Sleep the PC now?") })
	x.f.tap(olga, q.buttons()["Confirm"], 1000)
	cd, i := x.f.waitFor(i, "countdown", func(c call) bool {
		return c.Method == "sendMessage" && c.chat() == olga && strings.Contains(c.text(), "will sleep in 5 s")
	})
	cancel := cd.buttons()["Cancel sleep"]
	if cancel == "" {
		t.Fatalf("no cancel button: %v", cd.buttons())
	}
	tick <- time.Now()
	tick <- time.Now()
	_, i = x.f.waitFor(i, "countdown edit", func(c call) bool {
		return c.Method == "editMessageText" && strings.Contains(c.text(), "in 3 s") && c.buttons()["Cancel sleep"] != ""
	})
	x.f.tap(olga, cancel, 1001)
	x.f.waitFor(i, "cancelled", func(c call) bool {
		return c.Method == "editMessageText" && strings.Contains(c.text(), "Cancelled") && len(c.buttons()) == 0
	})
	// The dispatcher's spelling (/when-done) asks Confirm too; it never
	// arms directly.
	from = x.f.count()
	x.f.say(olga, olga, "/when-done sleep")
	x.f.waitFor(from, "question for /when-done", func(c call) bool {
		return c.chat() == olga && strings.Contains(c.text(), "Sleep after the next downloads finish?") && c.buttons()["Confirm"] != ""
	})
	if st := x.disp.Power.Status(); st.Pending() {
		t.Fatalf("/when-done armed without Confirm: %+v", st)
	}
	ex.mu.Lock()
	defer ex.mu.Unlock()
	if len(ex.ran) != 0 {
		t.Fatalf("ran %v", ex.ran)
	}
}
