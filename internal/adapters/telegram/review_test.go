package telegram

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// Two quick taps on "Save to" are handled in parallel: only one may add
// the download.
func TestDoubleTapAddsOnce(t *testing.T) {
	x := setup(t, nil)
	srv, _ := file(t, 4096, testserver.Options{})
	probe, i := x.startAdd(t, alice, srv.FileURL())
	save := buttonWith(t, probe, "Save to")
	for k := 0; k < 4; k++ {
		x.f.tap(alice, save, msgID(probe))
	}
	x.f.waitFor(i+1, "done edit", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "✅") })
	time.Sleep(300 * time.Millisecond)
	if n := len(x.disp.M.List()); n != 1 {
		t.Fatalf("%d jobs from one button", n)
	}

	// The claim itself, deterministically: the second take of a save
	// button finds the session ended.
	s := &addSession{user: bob, chat: bob}
	b := x.bot
	id := b.button("save", s, "save", x.root, "").Data
	if a, why := b.takeAction(id, bob); a == nil {
		t.Fatal(why)
	}
	if a, why := b.takeAction(id, bob); a != nil || why != cbExpired {
		t.Fatalf("second take: %v %q", a, why)
	}
	// A new-folder reply after the download was already saved does nothing.
	if b.claim(s) {
		t.Fatal("claimed an ended session")
	}
}

// Multi-line answers (/disk, /why, /parent list) keep their lines, and no
// message is longer than Telegram's 4096 characters.
func TestLongAndMultiLineAnswers(t *testing.T) {
	r := formatResult(command.Result{OK: true, Message: "/a: 1 GB free\n/b: <2> GB & more"})
	if r != "/a: 1 GB free\n/b: &lt;2&gt; GB &amp; more" {
		t.Fatalf("lines: %q", r)
	}
	long := formatResult(command.Result{Message: strings.Repeat("x\n", 6000) + "\u202e"})
	validHTML(t, long)
	if n := len([]rune(long)); n > 4096 || strings.Contains(long, "\u202e") || !strings.HasPrefix(long, "❌ x\nx") {
		t.Fatalf("long answer: %d runes", n)
	}
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, "📁 "+esc(strings.Repeat("&", 300)))
	}
	j := joinCapped(lines, maxMessage)
	validHTML(t, j)
	if n := len([]rune(j)); n > 4096 || !strings.Contains(j, "more") {
		t.Fatalf("joined: %d runes", n)
	}
	if joinCapped([]string{"a", "b"}, maxMessage) != "a\nb" {
		t.Fatal("short list changed")
	}

	// End to end: /ls of a folder with 40 long names.
	x := setup(t, nil)
	for i := 0; i < 40; i++ {
		if err := os.Mkdir(filepath.Join(x.root, strings.Repeat(string(rune('a'+i%26)), 150)+strings.Repeat("&", 40)+string(rune('A'+i))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	n := x.f.count()
	x.f.say(alice, alice, "/ls")
	c, _ := x.f.waitFor(n, "ls reply", isSend)
	validHTML(t, c.text())
	if len([]rune(c.text())) > 4096 || !strings.Contains(c.text(), "more") {
		t.Fatalf("ls: %d runes", len([]rune(c.text())))
	}
}

type panicky struct{ command.Runner }

func (p panicky) Dispatch(ctx context.Context, c command.Command) command.Result {
	if c.Name == "whoami" {
		panic("boom")
	}
	return p.Runner.Dispatch(ctx, c)
}

// A bug while handling one message must not take rdl serve down.
func TestPanicInHandlerRecovered(t *testing.T) {
	x := setup(t, func(c *Config) { c.Runner = panicky{c.Runner} })
	x.f.say(alice, alice, "/whoami")
	n := x.f.count()
	x.f.say(alice, alice, "/help")
	c, _ := x.f.waitFor(n, "help after a panic", isSend)
	if !strings.Contains(c.text(), "/list") || !strings.Contains(x.logs.String(), "internal error") {
		t.Fatalf("%q\n%s", c.text(), x.logs.String())
	}
}

// One account can't make the bot send without limit: strangers' /start
// hints and a paired user's chatter are capped per minute; owners aren't.
func TestFloodLimit(t *testing.T) {
	x := setup(t, nil)
	for i := 0; i < updatesPerMinute+10; i++ {
		x.f.say(eve, eve, "/start")
	}
	x.f.waitFor(0, "hints", func(call) bool { return x.f.count() >= updatesPerMinute })
	time.Sleep(400 * time.Millisecond)
	if n := x.f.count(); n != updatesPerMinute {
		t.Fatalf("%d hints to a stranger", n)
	}
	// Taps count too.
	for i := 0; i < 5; i++ {
		x.f.tap(eve, "AAAAAAAAAAAAAAAA", 1)
	}
	x.f.quiet(updatesPerMinute, 300*time.Millisecond)
	// The next minute: answered again.
	x.clk.advance(time.Minute)
	n := x.f.count()
	x.f.say(eve, eve, "/start")
	x.f.waitFor(n, "hint after a minute", isSend)
	// Owners are not limited.
	n = x.f.count()
	for i := 0; i < updatesPerMinute+5; i++ {
		x.f.say(olga, olga, "/help")
	}
	x.f.waitFor(n, "owner replies", func(call) bool { return x.f.count()-n >= updatesPerMinute+5 })
}

// Messages sent on behalf of a chat (anonymous admins, channel posts)
// never act as the paired account in "from".
func TestSenderChatIgnored(t *testing.T) {
	x := setup(t, func(c *Config) { c.AllowGroups = true })
	for _, chat := range []Chat{{ID: -100, Type: "supergroup"}, {ID: alice, Type: "private"}} {
		x.f.push(Update{Message: &Message{MessageID: 1, From: &User{ID: alice, FirstName: "A"},
			SenderChat: &Chat{ID: -100, Type: "supergroup"}, Chat: chat, Text: "/whoami"}})
	}
	x.f.quiet(0, 400*time.Millisecond)
}

// notify_owner_all: owners also hear about other Telegram users' jobs, and
// an owner's own Telegram job gives one message, not two.
func TestNotifyOwnerAllTelegramJobs(t *testing.T) {
	f := newFakeTG(t)
	store := OpenStore(t.TempDir())
	store.Add(PairedUser{ID: alice, Role: command.RoleUser, Paired: time.Now()})
	store.Add(PairedUser{ID: olga, Role: command.RoleOwner, Paired: time.Now()})
	b := New(Config{API: &API{Base: f.URL, Token: testToken, MinGap: -1}, Store: store, NotifyOwnerAll: true})
	ctx := context.Background()
	v := engine.JobView{Job: state.Job{ID: "j1", Name: "a.iso", Owner: "telegram:1001", Via: "telegram", Dir: "/dl", State: state.StateDone}}
	b.Publish(engine.Event{Type: engine.EvDone, Job: v})
	b.flush(ctx)
	got := map[int64]int{}
	for _, c := range f.snapshot() {
		got[c.chat()]++
	}
	if got[alice] != 1 || got[olga] != 1 {
		t.Fatalf("user job: %s", f.dump())
	}
	v.ID, v.Owner = "j2", "telegram:1003"
	b.Publish(engine.Event{Type: engine.EvDone, Job: v})
	b.flush(ctx)
	if cs := f.snapshot(); len(cs) != 3 || cs[2].chat() != olga {
		t.Fatalf("owner's own job: %s", f.dump())
	}
}

// With allow_groups, strangers in the group get nothing (not even the
// pairing hint) and /pair works only in a private chat.
func TestGroupStrangersSilent(t *testing.T) {
	x := setup(t, func(c *Config) { c.AllowGroups = true })
	code, _, _ := x.bot.NewPairCode(command.RoleUser)
	x.f.say(eve, -100, "/start")
	x.f.say(eve, -100, "/pair "+code)
	x.f.say(alice, -100, "/pair "+code)
	x.f.quiet(0, 400*time.Millisecond)
	if _, ok := x.store.Lookup(eve); ok {
		t.Fatal("paired in a group")
	}
	// The code was not spent: it still works in private.
	x.f.say(eve, eve, "/pair "+code)
	if c, _ := x.f.waitFor(0, "paired", isSend); !strings.Contains(c.text(), "Paired") {
		t.Fatal(c.text())
	}
}
