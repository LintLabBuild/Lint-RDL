package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/power"
)

// DefaultPowerEditEvery: the countdown message is edited this often.
const DefaultPowerEditEvery = 10 * time.Second

// powerAct is a power button: confirm or dismiss a question, or cancel a
// running countdown.
type powerAct struct {
	kind    string // confirm | dismiss | cancel
	cmd     string // when-done | power
	action  power.Action
	user    int64
	chat    int64
	msg     int64
	expires time.Time
}

func (b *Bot) powerButton(text string, pa *powerAct) Button {
	id := "p" + randomID()
	now := b.now()
	for k, a := range b.powerActs {
		if now.After(a.expires) {
			delete(b.powerActs, k)
		}
	}
	b.powerActs[id] = pa
	return Button{Text: text, Data: id}
}

// powerCommand handles /whendone <action>, /power <action>|status and
// /cancelpower. Owners only; the question needs a Confirm tap.
func (b *Bot) powerCommand(ctx context.Context, chat int64, pu PairedUser, name string, args []string) {
	if pu.Role != command.RoleOwner {
		b.reply(ctx, chat, "❌ Power actions: not allowed for your role (owner only).")
		return
	}
	if name == "cancelpower" {
		b.reply(ctx, chat, formatResult(b.dispatch(ctx, pu, "cancel-power", nil, nil)))
		return
	}
	cmd := "when-done"
	if name == "power" {
		cmd = "power"
	}
	if len(args) == 0 || (cmd == "power" && args[0] == "status") {
		b.reply(ctx, chat, formatResult(b.dispatch(ctx, pu, "power", []string{"status"}, nil)))
		return
	}
	a, err := power.ParseAction(args[0])
	if err != nil || (cmd == "power" && a == power.Nothing) {
		b.reply(ctx, chat, "Usage: /whendone sleep|hibernate|shutdown|nothing · /power sleep|hibernate|shutdown|status · /cancelpower")
		return
	}
	if a == power.Nothing {
		b.reply(ctx, chat, formatResult(b.dispatch(ctx, pu, cmd, []string{string(a)}, nil)))
		return
	}
	st := b.dispatch(ctx, pu, "power", []string{"status"}, nil)
	ps, _ := st.Data.(power.Status)
	if !st.OK {
		b.reply(ctx, chat, formatResult(st))
		return
	}
	verb := strings.ToUpper(a.Verb()[:1]) + a.Verb()[1:]
	q := fmt.Sprintf("%s the PC now?", verb)
	if cmd == "when-done" {
		lr := b.dispatch(ctx, pu, "list", nil, nil)
		views, _ := lr.Data.([]engine.JobView)
		n := command.Busy(views)
		q = fmt.Sprintf("%s after %d job(s) finish?", verb, n)
		if n == 0 {
			q = verb + " after the next downloads finish? (nothing is downloading now)"
		}
	}
	q = bold(q) + "\n" + esc(fmt.Sprintf("A %d s countdown with a Cancel button comes first.", ps.Countdown))
	b.mu.Lock()
	pa := &powerAct{kind: "confirm", cmd: cmd, action: a, user: pu.ID, chat: chat, expires: b.now().Add(dur(b.ActionTTL, DefaultActionTTL))}
	kb := Keyboard{{b.powerButton("Confirm", pa), b.powerButton("Cancel", &powerAct{kind: "dismiss", user: pu.ID, chat: chat, expires: pa.expires})}}
	b.mu.Unlock()
	id, err := b.API.Send(ctx, chat, q, kb)
	if err != nil {
		b.logf("telegram: send: %v", err)
		return
	}
	b.mu.Lock()
	for _, x := range b.powerActs {
		if x.user == pu.ID && x.chat == chat && x.msg == 0 && x.kind != "cancel" {
			x.msg = id
		}
	}
	b.mu.Unlock()
}

// powerCallback handles a power button; false if data isn't one.
func (b *Bot) powerCallback(ctx context.Context, q *CallbackQuery, pu PairedUser, paired bool) bool {
	b.mu.Lock()
	pa, ok := b.powerActs[q.Data]
	if ok && (pa.user != q.From.ID || b.now().After(pa.expires)) {
		b.mu.Unlock()
		if pa.user != q.From.ID {
			b.API.AnswerCallback(ctx, q.ID, cbNotYou)
		} else {
			b.API.AnswerCallback(ctx, q.ID, "This button has expired.")
		}
		return true
	}
	if ok && pa.kind != "cancel" {
		// Confirm and dismiss work once (both buttons of the question).
		for k, x := range b.powerActs {
			if x.msg == pa.msg && x.chat == pa.chat && x.kind != "cancel" {
				delete(b.powerActs, k)
			}
		}
	}
	b.mu.Unlock()
	if !ok {
		return false
	}
	if !paired || pu.Role != command.RoleOwner {
		b.API.AnswerCallback(ctx, q.ID, "Power actions are for the owner only.")
		return true
	}
	switch pa.kind {
	case "cancel":
		r := b.dispatch(ctx, pu, "cancel-power", nil, nil)
		b.API.AnswerCallback(ctx, q.ID, label(r.Message, 180))
	case "dismiss":
		b.API.AnswerCallback(ctx, q.ID, "")
		b.edit(ctx, pa.chat, pa.msg, "✖ Nothing changed.", nil)
	case "confirm":
		b.API.AnswerCallback(ctx, q.ID, "")
		var flags map[string]string
		if pa.cmd == "power" {
			flags = map[string]string{"confirm": "yes"}
		}
		r := b.dispatch(ctx, pu, pa.cmd, []string{string(pa.action)}, flags)
		b.edit(ctx, pa.chat, pa.msg, formatResult(r), nil)
	}
	return true
}

// publishPower shows a power change to every paired owner: one countdown
// message per owner with a Cancel button, edited every ~10 s, and a short
// note when an action is set, cancelled or run.
func (b *Bot) publishPower(st power.Status) {
	us, err := b.Store.List()
	if err != nil {
		return
	}
	by, _ := telegramUser(st.By)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, u := range us {
		if u.Role != command.RoleOwner {
			continue
		}
		key := b.powerKeys[u.ID]
		t := b.trackers[key]
		if t != nil && t.final {
			t, key = nil, ""
		}
		switch st.State {
		case power.StateCountdown:
			text := "⏻ " + bold(fmt.Sprintf("The PC will %s in %d s.", st.Action.Verb(), st.Remaining)) + "\n" + esc("Set by "+st.By+". Tap Cancel to stop it.")
			if t == nil {
				b.powerSeq++
				key = "power@" + strconv.FormatInt(u.ID, 10) + "@" + strconv.Itoa(b.powerSeq)
				b.powerKeys[u.ID] = key
				kb := Keyboard{{b.powerButton("Cancel "+st.Action.Verb(), &powerAct{kind: "cancel", user: u.ID, chat: u.ID, expires: b.now().Add(time.Hour)})}}
				b.trackers[key] = &tracker{chat: u.ID, want: text, kb: kb, urgent: true, every: dur(b.PowerEditEvery, DefaultPowerEditEvery)}
				continue
			}
			t.want = text
		default:
			text := "⏻ " + esc(st.Message)
			if t != nil {
				// The countdown message ends: final text, no button.
				t.want, t.kb, t.final, t.urgent = text, nil, true, true
				delete(b.powerKeys, u.ID)
				continue
			}
			if u.ID == by || st.State == power.StateIdle {
				continue // they already got the answer in their chat
			}
			b.powerSeq++
			b.trackers["power@"+strconv.Itoa(b.powerSeq)] = &tracker{chat: u.ID, want: text, final: true, urgent: true}
		}
	}
}
