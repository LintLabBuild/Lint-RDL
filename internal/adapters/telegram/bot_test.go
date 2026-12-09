package telegram

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// clock is real time plus an offset the test can move forward.
type clock struct {
	mu     sync.Mutex
	off    time.Duration
	frozen time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.frozen.IsZero() {
		return c.frozen.Add(c.off)
	}
	return time.Now().Add(c.off)
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.off += d
	c.mu.Unlock()
}

type logBuf struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuf) logf(format string, a ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, a...))
	l.mu.Unlock()
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

type fx struct {
	f     *fakeTG
	bot   *Bot
	disp  *command.Dispatcher
	root  string
	store *Store
	clk   *clock
	logs  *logBuf
	stop  func()
}

const (
	alice = int64(1001) // paired user
	bob   = int64(1002) // paired user
	olga  = int64(1003) // paired owner
	eve   = int64(6666) // not paired
)

func setup(t *testing.T, conf func(*Config)) *fx {
	root, _ := policy.RealPath(t.TempDir())
	j, _ := state.OpenJournal(filepath.Join(t.TempDir(), "jobs"))
	up := &policy.URLPolicy{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
	paths := &policy.PathPolicy{Roots: []string{root}}
	var bot *Bot
	var botMu sync.Mutex
	m, err := engine.New(engine.Options{URLPolicy: up, Paths: paths, Journal: j, Disk: &policy.DiskGuard{}, MaxParallel: 4,
		ChunkSize: 64 << 10, Backoff: []time.Duration{10 * time.Millisecond},
		OnEvent: func(ev engine.Event) {
			botMu.Lock()
			b := bot
			botMu.Unlock()
			if b != nil {
				b.Publish(ev)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	m.Start()
	t.Cleanup(m.Close)
	disp := &command.Dispatcher{M: m, Paths: paths, URLs: up, Limits: command.Limits{CommandsPerMinute: 1000},
		Places: places.Open(filepath.Join(t.TempDir(), places.FileName))}
	x := &fx{f: newFakeTG(t), disp: disp, root: root, store: OpenStore(t.TempDir()), clk: &clock{}, logs: &logBuf{}}
	now := time.Now().UTC()
	x.store.Add(PairedUser{ID: alice, Role: command.RoleUser, Name: "@alice", Paired: now})
	x.store.Add(PairedUser{ID: bob, Role: command.RoleUser, Name: "@bob", Paired: now})
	x.store.Add(PairedUser{ID: olga, Role: command.RoleOwner, Name: "@olga", Paired: now})
	c := Config{
		API:    &API{Base: x.f.URL, Token: testToken, MinGap: -1},
		Runner: disp, Store: x.store,
		PollTimeout: 2 * time.Second, MinEditGap: time.Millisecond, FlushEvery: 20 * time.Millisecond,
		Now: x.clk.Now, Logf: x.logs.logf,
	}
	if conf != nil {
		conf(&c)
	}
	botMu.Lock()
	bot = New(c)
	x.bot = bot
	botMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- bot.Run(ctx) }()
	x.stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("bot did not stop within 5 s")
		}
	}
	t.Cleanup(func() {
		x.stop()
		if strings.Contains(x.logs.String(), testToken) {
			t.Errorf("token in the log:\n%s", x.logs.String())
		}
	})
	return x
}

func isSend(c call) bool { return c.Method == "sendMessage" }
func isEdit(c call) bool { return c.Method == "editMessageText" }

// file serves a small download.
func file(t *testing.T, size int, o testserver.Options) (*testserver.Server, []byte) {
	data := testserver.Content(size, int64(size))
	s := testserver.New(data, o)
	t.Cleanup(s.Close)
	return s, data
}

func TestUnpairedIgnored(t *testing.T) {
	x := setup(t, nil)
	srv, _ := file(t, 1024, testserver.Options{})
	for _, msg := range []string{srv.FileURL(), "/add " + srv.FileURL(), "/list", "/whoami", "hello"} {
		x.f.say(eve, eve, msg)
	}
	// Groups are ignored even for /start.
	x.f.say(eve, -500, "/start")
	x.f.quiet(0, 400*time.Millisecond)
	if len(x.disp.M.List()) != 0 {
		t.Fatal("an unpaired user added a job")
	}
	// /start gets the short pairing hint, nothing else.
	x.f.say(eve, eve, "/start")
	c, _ := x.f.waitFor(0, "pairing hint", isSend)
	if c.chat() != eve || !strings.Contains(c.text(), "rdl pair telegram") {
		t.Fatalf("hint: %+v", c)
	}
	x.f.quiet(1, 200*time.Millisecond)
}

func TestPairing(t *testing.T) {
	x := setup(t, nil)
	code, exp, err := x.bot.NewPairCode(command.RoleUser)
	if err != nil || len(code) != 6 || exp.Sub(x.clk.Now()) > CodeTTL {
		t.Fatalf("code %q %v %v", code, exp, err)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	n := 0
	x.f.say(eve, eve, "/pair "+wrong)
	c, n := x.f.waitFor(n, "wrong-code reply", isSend)
	if !strings.Contains(c.text(), "Wrong or expired") {
		t.Fatal(c.text())
	}
	if _, ok := x.store.Lookup(eve); ok {
		t.Fatal("paired with a wrong code")
	}
	x.f.say(eve, eve, "/pair@rdl_test_bot "+code)
	c, n = x.f.waitFor(n+1, "paired reply", isSend)
	if !strings.Contains(c.text(), "Paired as user") {
		t.Fatal(c.text())
	}
	if u, ok := x.store.Lookup(eve); !ok || u.Role != command.RoleUser || u.Name != "@u6666" {
		t.Fatalf("store: %+v %v", u, ok)
	}
	// Single use: someone else can't reuse it.
	x.f.say(9999, 9999, "/pair "+code)
	c, n = x.f.waitFor(n+1, "reuse reply", isSend)
	if !strings.Contains(c.text(), "Wrong or expired") {
		t.Fatal(c.text())
	}
	// Expiry: a code older than 5 minutes is refused.
	code2, _, _ := x.bot.NewPairCode(command.RoleOwner)
	x.clk.advance(CodeTTL + time.Second)
	x.f.say(9998, 9998, "/pair "+code2)
	c, n = x.f.waitFor(n+1, "expired reply", isSend)
	if !strings.Contains(c.text(), "Wrong or expired") {
		t.Fatal(c.text())
	}
	// Rate limit: after 5 wrong codes even the right one is refused.
	code3, _, _ := x.bot.NewPairCode(command.RoleOwner)
	for i := 0; i < 5; i++ {
		x.f.say(7777, 7777, fmt.Sprintf("/pair %06d", (i+1)*111))
		_, n = x.f.waitFor(n+1, "wrong reply", isSend)
	}
	x.f.say(7777, 7777, "/pair "+code3)
	c, n = x.f.waitFor(n+1, "rate limited reply", isSend)
	if !strings.Contains(c.text(), "Too many") {
		t.Fatal(c.text())
	}
	if _, ok := x.store.Lookup(7777); ok {
		t.Fatal("paired while rate limited")
	}
	// The code still works for someone not limited, as owner.
	x.f.say(7778, 7778, "/pair "+code3)
	c, _ = x.f.waitFor(n+1, "owner paired", isSend)
	if u, ok := x.store.Lookup(7778); !ok || u.Role != command.RoleOwner || !strings.Contains(c.text(), "owner") {
		t.Fatalf("owner pairing: %+v %s", u, c.text())
	}
}

func TestPairCodeLimits(t *testing.T) {
	var c codes
	now := time.Now()
	// Wrong codes from different users in one chat limit the chat.
	code, _, _ := c.newCode(now, command.RoleUser)
	for i := int64(0); i < maxFailsPerWho; i++ {
		if _, err := c.use(now, 100+i, -42, "999999x"); err != errWrongCode {
			t.Fatal(err)
		}
	}
	if _, err := c.use(now, 200, -42, code); err != errTooMany {
		t.Fatalf("chat limit: %v", err)
	}
	// After the window the chat may try again.
	if r, err := c.use(now.Add(failWindow+time.Second), 200, -42, "nope"); err != errWrongCode || r != "" {
		t.Fatalf("after window: %v", err)
	}
	// Many wrong codes from many users cancel every open code.
	var g codes
	code, _, _ = g.newCode(now, command.RoleUser)
	for i := int64(0); i < maxFailsGlobal; i++ {
		g.use(now, 1000+i, 1000+i, "x")
	}
	if _, err := g.use(now, 5, 5, code); err != errWrongCode {
		t.Fatalf("global limit: %v", err)
	}
	if _, _, err := g.newCode(now, command.RoleAgent); err == nil {
		t.Fatal("agent pairing code")
	}
}

// startAdd sends a link as user and returns the probe message (with its
// keyboard).
func (x *fx) startAdd(t *testing.T, user int64, link string) (call, int) {
	t.Helper()
	from := x.f.count()
	x.f.say(user, user, link)
	return x.f.waitFor(from, "probe message with buttons", func(c call) bool {
		return isEdit(c) && c.chat() == user && len(c.buttons()) > 0
	})
}

func buttonWith(t *testing.T, c call, part string) string {
	t.Helper()
	for txt, data := range c.buttons() {
		if strings.Contains(txt, part) {
			if len(data) > 64 {
				t.Fatalf("callback data longer than 64 bytes: %q", data)
			}
			return data
		}
	}
	t.Fatalf("no button %q in %v", part, c.buttons())
	return ""
}

func msgID(c call) int64 { n, _ := c.P["message_id"].(float64); return int64(n) }

func TestAddSaveToAndProgress(t *testing.T) {
	x := setup(t, nil)
	srv, data := file(t, 200<<10, testserver.Options{})
	probe, i := x.startAdd(t, alice, srv.FileURL())
	if !strings.Contains(probe.text(), "file.bin") || !strings.Contains(probe.text(), "resumable") || !strings.Contains(probe.text(), "200") {
		t.Fatalf("probe text: %s", probe.text())
	}
	save := buttonWith(t, probe, "Save to")
	buttonWith(t, probe, "Choose folder")
	buttonWith(t, probe, "Cancel")
	x.f.tap(alice, save, msgID(probe))
	done, _ := x.f.waitFor(i+1, "done edit", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "✅") })
	if msgID(done) != msgID(probe) || !strings.Contains(done.text(), testserver.SHA256(data)[:16]) || !strings.Contains(done.text(), "SHA-256") {
		t.Fatalf("done message: %s", done.text())
	}
	jobs := x.disp.M.List()
	if len(jobs) != 1 || jobs[0].Owner != "telegram:1001" || jobs[0].Via != "telegram" || jobs[0].Dir != x.root || jobs[0].DestReason == "" {
		t.Fatalf("job: %+v", jobs)
	}
	// One message per job: no new sendMessage for the job's progress.
	for _, c := range x.f.snapshot()[i:] {
		if isSend(c) {
			t.Fatalf("a new message instead of an edit: %s", c.text())
		}
	}
	// The button is spent.
	n := x.f.count()
	x.f.tap(alice, save, msgID(probe))
	ack, _ := x.f.waitFor(n, "answer", func(c call) bool { return c.Method == "answerCallbackQuery" })
	if ack.P["text"] != cbExpired {
		t.Fatalf("spent button: %v", ack.P)
	}
	if len(x.disp.M.List()) != 1 {
		t.Fatal("spent button added again")
	}
	// /list and /status show it; others can't see it.
	n = x.f.count()
	x.f.say(alice, alice, "/list")
	c, _ := x.f.waitFor(n, "list", isSend)
	if !strings.Contains(c.text(), jobs[0].ID) {
		t.Fatal(c.text())
	}
	n = x.f.count()
	x.f.say(bob, bob, "/status "+jobs[0].ID)
	c, _ = x.f.waitFor(n, "status by bob", isSend)
	if !strings.Contains(c.text(), "someone else") {
		t.Fatal(c.text())
	}
	n = x.f.count()
	x.f.say(bob, bob, "/cancel "+jobs[0].ID)
	c, _ = x.f.waitFor(n, "cancel by bob", isSend)
	if !strings.Contains(c.text(), "someone else") {
		t.Fatal(c.text())
	}
}

func TestChooseFolderChildrenAndNewFolder(t *testing.T) {
	x := setup(t, nil)
	projects := filepath.Join(x.root, "Projects")
	os.MkdirAll(filepath.Join(projects, "old"), 0o755)
	os.MkdirAll(filepath.Join(projects, "new"), 0o755)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(projects, "old"), past, past)
	if _, err := x.disp.Places.AddParent(projects); err != nil {
		t.Fatal(err)
	}
	srv, _ := file(t, 4096, testserver.Options{})

	probe, i := x.startAdd(t, alice, srv.FileURL())
	x.f.tap(alice, buttonWith(t, probe, "Choose folder"), msgID(probe))
	choose, i := x.f.waitFor(i+1, "choose view", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "Where to?") })
	x.f.tap(alice, buttonWith(t, choose, "Projects ▸"), msgID(probe))
	kids, i := x.f.waitFor(i+1, "children view", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "newest first") })
	// Children newest first: "new" before "old".
	rm := kids.P["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
	first := rm[0].([]any)[0].(map[string]any)["text"].(string)
	second := rm[1].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(first, "new") || !strings.Contains(second, "old") {
		t.Fatalf("order: %q %q", first, second)
	}
	buttonWith(t, kids, "Save here")
	buttonWith(t, kids, "Back")
	x.f.tap(alice, buttonWith(t, kids, "📁 new"), msgID(probe))
	x.f.waitFor(i+1, "done edit", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "✅") })
	jobs := x.disp.M.List()
	if len(jobs) != 1 || jobs[0].Dir != filepath.Join(projects, "new") {
		t.Fatalf("job dir: %+v", jobs)
	}
	// rdl learned the choice: the next suggestion names it.
	sg, _ := x.disp.Suggest(srv.FileURL(), "file.bin", "")
	if len(sg) == 0 || !strings.Contains(sg[0].Label, "last: new") {
		t.Fatalf("not learned: %+v", sg)
	}

	// New folder via a reply.
	probe, i = x.startAdd(t, alice, srv.FileURL()+"?v=2")
	x.f.tap(alice, buttonWith(t, probe, "Choose folder"), msgID(probe))
	choose, i = x.f.waitFor(i+1, "choose view", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "Where to?") })
	x.f.tap(alice, buttonWith(t, choose, "Projects ▸"), msgID(probe))
	kids, i = x.f.waitFor(i+1, "children view", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "newest first") })
	x.f.tap(alice, buttonWith(t, kids, "New folder"), msgID(probe))
	ask, i := x.f.waitFor(i+1, "name question", func(c call) bool { return isSend(c) && strings.Contains(c.text(), "Name of the new folder") })
	if rm, _ := ask.P["reply_markup"].(map[string]any); rm["force_reply"] != true {
		t.Fatalf("force reply: %v", ask.P)
	}
	x.f.say(alice, alice, "Holiday pics")
	x.f.waitFor(i+1, "done edit", func(c call) bool {
		return isEdit(c) && msgID(c) == msgID(probe) && strings.Contains(c.text(), "✅")
	})
	if st, err := os.Stat(filepath.Join(projects, "Holiday pics")); err != nil || !st.IsDir() {
		t.Fatalf("new folder: %v", err)
	}
	found := false
	for _, j := range x.disp.M.List() {
		found = found || j.Dir == filepath.Join(projects, "Holiday pics")
	}
	if !found {
		t.Fatalf("no job in the new folder: %+v", x.disp.M.List())
	}
}

func TestCallbackBinding(t *testing.T) {
	x := setup(t, nil)
	srv, _ := file(t, 4096, testserver.Options{})
	probe, i := x.startAdd(t, alice, srv.FileURL())
	save := buttonWith(t, probe, "Save to")

	answer := func(user int64, data string) string {
		t.Helper()
		n := x.f.count()
		x.f.tap(user, data, msgID(probe))
		c, _ := x.f.waitFor(n, "callback answer", func(c call) bool { return c.Method == "answerCallbackQuery" })
		s, _ := c.P["text"].(string)
		return s
	}
	// Another paired user, an unpaired user, made-up data.
	if a := answer(bob, save); a != cbNotYou {
		t.Fatalf("bob: %q", a)
	}
	if a := answer(eve, save); a != cbNotYou {
		t.Fatalf("eve: %q", a)
	}
	if a := answer(alice, "AAAAAAAAAAAAAAAA"); a != cbExpired {
		t.Fatalf("unknown: %q", a)
	}
	if len(x.disp.M.List()) != 0 {
		t.Fatal("a job was added by someone else's tap")
	}
	// After 15 minutes the button expired.
	x.clk.advance(DefaultActionTTL + time.Second)
	if a := answer(alice, save); a != cbExpired {
		t.Fatalf("expired: %q", a)
	}
	if len(x.disp.M.List()) != 0 {
		t.Fatal("an expired button added a job")
	}
	_ = i
}

func TestRolesAndGroups(t *testing.T) {
	x := setup(t, nil)
	ask := func(user, chat int64, text string) string {
		t.Helper()
		n := x.f.count()
		x.f.say(user, chat, text)
		c, _ := x.f.waitFor(n, "reply to "+text, isSend)
		return c.text()
	}
	for _, cmd := range []string{"/parent add " + x.root, "/parent list", "/power shutdown", "/when-done sleep"} {
		if r := ask(alice, alice, cmd); !strings.Contains(r, "not allowed") {
			t.Errorf("user %s: %s", cmd, r)
		}
	}
	if r := ask(olga, olga, "/parent list"); strings.Contains(r, "not allowed") {
		t.Errorf("owner parent list: %s", r)
	}
	if r := ask(alice, alice, "/whoami"); !strings.Contains(r, "telegram:1001") || !strings.Contains(r, "role user") {
		t.Errorf("whoami: %s", r)
	}
	if r := ask(alice, alice, "/folders"); !strings.Contains(r, x.root) {
		t.Errorf("folders: %s", r)
	}
	if r := ask(alice, alice, "/bogus"); !strings.Contains(r, "Unknown command") {
		t.Errorf("bogus: %s", r)
	}
	// A paired user in a group: ignored.
	srv, _ := file(t, 1024, testserver.Options{})
	n := x.f.count()
	x.f.say(alice, -100, srv.FileURL())
	x.f.say(alice, -100, "/list")
	x.f.quiet(n, 400*time.Millisecond)
	if len(x.disp.M.List()) != 0 {
		t.Fatal("group message added a job")
	}
}

func TestGroupsAllowed(t *testing.T) {
	x := setup(t, func(c *Config) { c.AllowGroups = true })
	n := x.f.count()
	x.f.say(alice, -100, "/whoami")
	c, _ := x.f.waitFor(n, "group reply", isSend)
	if c.chat() != -100 || !strings.Contains(c.text(), "telegram:1001") {
		t.Fatalf("group: %d %s", c.chat(), c.text())
	}
	// Unpaired people in an allowed group are still ignored.
	n = x.f.count()
	x.f.say(eve, -100, "/whoami")
	x.f.quiet(n, 300*time.Millisecond)
}

// validHTML checks that s uses only rdl's own tags and escaped entities,
// so no user or server text became markup.
func validHTML(t *testing.T, s string) {
	t.Helper()
	tags := []string{"<b>", "</b>", "<code>", "</code>", "<i>", "</i>"}
	ents := []string{"&lt;", "&gt;", "&amp;", "&quot;", "&#34;", "&#39;"}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			ok := false
			for _, tg := range tags {
				ok = ok || strings.HasPrefix(s[i:], tg)
			}
			if !ok {
				t.Fatalf("raw '<' at %d in %q", i, s)
			}
		case '&':
			ok := false
			for _, e := range ents {
				ok = ok || strings.HasPrefix(s[i:], e)
			}
			if !ok {
				t.Fatalf("raw '&' at %d in %q", i, s)
			}
		}
	}
}

func TestEscaping(t *testing.T) {
	hostile := `<b>x</b><a href="tg://evil">&amp;</a>` + "\u202e" + `gpj.exe` + strings.Repeat("y", 500)
	v := engine.JobView{Job: state.Job{ID: "abc123", Name: hostile, URL: "https://e.com/?q=<i>&x=1", Dir: "/tmp/<code>",
		Error: "server said <html>&nbsp;</html>", SHA256: strings.Repeat("a", 64)}}
	for _, st := range []state.JobState{state.StateQueued, state.StateRunning, state.StateDone, state.StateFailed, state.StatePausedDisk, state.StatePaused, state.StateCancelled} {
		v.State = st
		out := formatJob(v)
		validHTML(t, out)
		if strings.Contains(out, "\u202e") || strings.Contains(out, "tg://evil\"") || len([]rune(out)) > 4096 {
			t.Fatalf("%s: %q", st, out)
		}
	}
	p := &engine.ProbeResult{URL: "https://e.com/<x>", Filename: hostile, Size: 10, Warnings: []string{"<script>", "a&b", "3", "4"},
		Contents: nil}
	validHTML(t, formatProbe(p))
	validHTML(t, formatList([]engine.JobView{v, v}))
	validHTML(t, formatResult(command.Result{Message: "<b>nope</b> & more"}))
	validHTML(t, helpText)
	validHTML(t, unpairedText)
}

func TestHostileNameEndToEnd(t *testing.T) {
	x := setup(t, nil)
	srv, _ := file(t, 2048, testserver.Options{Disposition: `attachment; filename="<b>evil</b> & 'quotes' \"x\".bin"`})
	probe, i := x.startAdd(t, alice, srv.FileURL()+"?a=<i>&b=&amp;")
	x.f.tap(alice, buttonWith(t, probe, "Save to"), msgID(probe))
	x.f.waitFor(i+1, "done edit", func(c call) bool { return isEdit(c) && strings.Contains(c.text(), "✅") })
	for _, c := range x.f.snapshot() {
		if c.Method == "sendMessage" || c.Method == "editMessageText" {
			validHTML(t, c.text())
			if c.P["parse_mode"] != "HTML" {
				t.Fatalf("parse mode: %v", c.P["parse_mode"])
			}
		}
	}
}

func TestProgressThrottleAndFinal(t *testing.T) {
	f := newFakeTG(t)
	store := OpenStore(t.TempDir())
	store.Add(PairedUser{ID: alice, Role: command.RoleUser, Paired: time.Now()})
	clk := &clock{frozen: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	b := New(Config{API: &API{Base: f.URL, Token: testToken, MinGap: -1}, Store: store, Now: clk.Now})
	ctx := context.Background()
	job := func(st state.JobState, down int64) engine.JobView {
		return engine.JobView{Job: state.Job{ID: "j1", Name: "big.iso", Owner: "telegram:1001", Via: "telegram", Dir: "/dl",
			ExpectedSize: 1000, State: st, SHA256: strings.Repeat("c", 64), Verified: true, Error: "HTTP 404"}, Downloaded: down, Speed: 10}
	}
	edits := func() []call {
		var out []call
		for _, c := range f.snapshot() {
			if isEdit(c) || isSend(c) {
				out = append(out, c)
			}
		}
		return out
	}
	// After a restart there's no message yet: the first event sends one.
	b.Publish(engine.Event{Type: engine.EvState, Job: job(state.StateRunning, 0)})
	b.flush(ctx)
	if e := edits(); len(e) != 1 || !isSend(e[0]) || e[0].chat() != alice {
		t.Fatalf("first: %v", f.dump())
	}
	// Progress every second for 14 s: no edit; at 15 s: one edit.
	for s := 1; s <= 14; s++ {
		clk.advance(time.Second)
		b.Publish(engine.Event{Type: engine.EvProgress, Job: job(state.StateRunning, int64(s*10))})
		b.flush(ctx)
	}
	if e := edits(); len(e) != 1 {
		t.Fatalf("edits within 15 s: %d\n%s", len(e), f.dump())
	}
	clk.advance(time.Second)
	b.Publish(engine.Event{Type: engine.EvProgress, Job: job(state.StateRunning, 150)})
	b.flush(ctx)
	if e := edits(); len(e) != 2 || !isEdit(e[1]) || !strings.Contains(e[1].text(), "15%") {
		t.Fatalf("edit at 15 s: %s", f.dump())
	}
	// A state change 1 s later waits for the 3 s gap, then is sent.
	clk.advance(time.Second)
	b.Publish(engine.Event{Type: engine.EvState, Job: job(state.StatePausedDisk, 150)})
	b.flush(ctx)
	if len(edits()) != 2 {
		t.Fatal("state change edited within 3 s")
	}
	clk.advance(2 * time.Second)
	b.flush(ctx)
	if e := edits(); len(e) != 3 || !strings.Contains(e[2].text(), "⏸") || !strings.Contains(e[2].text(), "disk space") {
		t.Fatalf("paused edit: %s", f.dump())
	}
	// Done: ✅ with SHA-256 OK, then the tracker is gone.
	clk.advance(3 * time.Second)
	b.Publish(engine.Event{Type: engine.EvDone, Job: job(state.StateDone, 1000)})
	b.flush(ctx)
	e := edits()
	if len(e) != 4 || !strings.Contains(e[3].text(), "✅") || !strings.Contains(e[3].text(), "SHA-256 OK") || msgID(e[3]) != msgID(e[2]) {
		t.Fatalf("done edit: %s", f.dump())
	}
	clk.advance(time.Minute)
	b.flush(ctx)
	if len(edits()) != 4 || len(b.trackers) != 0 {
		t.Fatal("more edits after done")
	}
	// Failed: ❌ with the reason.
	fj := job(state.StateFailed, 10)
	fj.ID = "j2"
	b.Publish(engine.Event{Type: engine.EvFailed, Job: fj})
	b.flush(ctx)
	if e := edits(); len(e) != 5 || !strings.Contains(e[4].text(), "❌") || !strings.Contains(e[4].text(), "HTTP 404") {
		t.Fatalf("failed: %s", f.dump())
	}
	// Jobs from elsewhere: nothing, unless notify_owner_all (owners only).
	store.Add(PairedUser{ID: olga, Role: command.RoleOwner, Paired: time.Now()})
	other := job(state.StateDone, 1000)
	other.ID, other.Owner, other.Via = "j3", "cli:me", "cli"
	b.Publish(engine.Event{Type: engine.EvDone, Job: other})
	b.flush(ctx)
	if len(edits()) != 5 {
		t.Fatal("notified about a CLI job")
	}
	b.NotifyOwnerAll = true
	b.Publish(engine.Event{Type: engine.EvDone, Job: other})
	b.Publish(engine.Event{Type: engine.EvProgress, Job: other})
	b.flush(ctx)
	if e := edits(); len(e) != 6 || e[5].chat() != olga || !strings.Contains(e[5].text(), "✅") {
		t.Fatalf("owner notice: %s", f.dump())
	}
}

func TestRateLimit429(t *testing.T) {
	f := newFakeTG(t)
	f.fail["sendMessage"] = []string{`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`}
	var waits []time.Duration
	var mu sync.Mutex
	a := &API{Base: f.URL, Token: testToken, MinGap: -1, Sleep: func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		return nil
	}}
	id, err := a.Send(context.Background(), alice, "hi", nil)
	if err != nil || id == 0 {
		t.Fatal(err)
	}
	cs := f.snapshot()
	if len(cs) != 2 || cs[0].Method != "sendMessage:failed" || cs[1].Method != "sendMessage" || len(waits) != 1 || waits[0] != 7*time.Second {
		t.Fatalf("calls %v waits %v", cs, waits)
	}
	// getUpdates errors: retry_after, a rejected token, network errors.
	if d := backoff(1, &APIError{Code: 429, RetryAfter: 9}); d != 9*time.Second {
		t.Fatal(d)
	}
	if d := backoff(1, &APIError{Code: 401}); d != 5*time.Minute {
		t.Fatal(d)
	}
	if d1, d3, d20 := backoff(1, context.DeadlineExceeded), backoff(3, context.DeadlineExceeded), backoff(20, context.DeadlineExceeded); d1 != time.Second || d3 != 4*time.Second || d20 != time.Minute {
		t.Fatal(d1, d3, d20)
	}
	// Overall pace: sends are spaced MinGap apart.
	waits = nil
	p := &API{Base: f.URL, Token: testToken, MinGap: time.Second, Sleep: a.Sleep}
	for i := 0; i < 3; i++ {
		p.Send(context.Background(), alice, "x", nil)
	}
	if len(waits) != 2 || waits[1] < 1500*time.Millisecond {
		t.Fatalf("pacing waits: %v", waits)
	}
}

func TestPollLoopBacksOffAndHidesToken(t *testing.T) {
	// A server that answers 429 to getUpdates: the loop waits retry_after.
	f := newFakeTG(t)
	for i := 0; i < 3; i++ {
		f.fail["getUpdates"] = append(f.fail["getUpdates"], `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`)
	}
	var mu sync.Mutex
	var waits []time.Duration
	logs := &logBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	a := &API{Base: f.URL, Token: testToken, MinGap: -1, Sleep: func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return ctx.Err()
	}}
	b := New(Config{API: a, Store: OpenStore(t.TempDir()), PollTimeout: time.Second, Logf: logs.logf})
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.pollsSoFar() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Stops cleanly in the middle of a long poll.
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("stopping took too long")
	}
	mu.Lock()
	if len(waits) != 3 || waits[0] != 3*time.Second {
		t.Fatalf("waits: %v", waits)
	}
	mu.Unlock()

	// A host that doesn't answer: errors quote the URL, the log must not
	// show the token. And the loop backs off instead of spinning.
	f.Close()
	logs2 := &logBuf{}
	var n int
	a2 := &API{Base: f.URL, Token: testToken, MinGap: -1, Sleep: func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		n++
		waits = append(waits, d)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		return ctx.Err()
	}}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	New(Config{API: a2, Store: OpenStore(t.TempDir()), PollTimeout: time.Second, Logf: logs2.logf}).Run(ctx2)
	out := logs2.String()
	if out == "" || strings.Contains(out, testToken) || strings.Contains(out, "AAHdqTcv") || !strings.Contains(out, "REDACTED") {
		t.Fatalf("log:\n%s", out)
	}
	mu.Lock()
	if n == 0 || waits[len(waits)-1] < 2*time.Second && n > 3 {
		t.Fatalf("no growing back-off: %v", waits)
	}
	mu.Unlock()
}

func TestTokenStorage(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := LoadToken(dir); ok || err != nil {
		t.Fatal("token without setup")
	}
	if err := SaveToken(dir, "not a token"); err == nil {
		t.Fatal("bad token accepted")
	}
	if err := SaveToken(dir, " "+testToken+"\n"); err != nil {
		t.Fatal(err)
	}
	tok, ok, err := LoadToken(dir)
	if err != nil || !ok || tok != testToken {
		t.Fatalf("load: %q %v %v", tok, ok, err)
	}
	st, _ := os.Stat(TokenPath(dir))
	raw, _ := os.ReadFile(TokenPath(dir))
	if runtimeWindows {
		// DPAPI: the file doesn't hold the token in clear.
		if strings.Contains(string(raw), testToken) || !strings.HasPrefix(string(raw), dpapiPrefix) {
			t.Fatalf("token file on Windows: %q", raw)
		}
	} else if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	os.WriteFile(TokenPath(dir), []byte("dpapi:!!!"), 0o600)
	if _, _, err := LoadToken(dir); err == nil {
		t.Fatal("damaged file accepted")
	}
	if err := DeleteToken(dir); err != nil {
		t.Fatal(err)
	}
	if err := DeleteToken(dir); err != nil {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	s := OpenStore(t.TempDir())
	s.Add(PairedUser{ID: 1, Role: command.RoleUser, Paired: time.Unix(1, 0)})
	s.Add(PairedUser{ID: 2, Role: command.RoleOwner, Paired: time.Unix(2, 0)})
	s.Add(PairedUser{ID: 1, Role: command.RoleOwner, Paired: time.Unix(3, 0)})
	us, _ := s.List()
	if len(us) != 2 || us[0].ID != 2 || us[1].Role != command.RoleOwner {
		t.Fatalf("%+v", us)
	}
	if n, _ := s.Remove(2, false); n != 1 {
		t.Fatal(n)
	}
	if n, _ := s.Remove(99, false); n != 0 {
		t.Fatal(n)
	}
	if n, _ := s.Remove(0, true); n != 1 {
		t.Fatal(n)
	}
	// Damaged or hostile file: nobody is paired; odd roles are dropped.
	os.WriteFile(s.Path, []byte("{"), 0o600)
	if _, ok := s.Lookup(1); ok {
		t.Fatal("damaged file paired someone")
	}
	os.WriteFile(s.Path, []byte(`{"users":[{"id":5,"role":"agent"},{"id":6,"role":"root"},{"id":7,"role":"user"}]}`), 0o600)
	if _, ok := s.Lookup(5); ok {
		t.Fatal("agent role accepted")
	}
	if u, ok := s.Lookup(7); !ok || u.Role != command.RoleUser {
		t.Fatal("user dropped")
	}
	if !runtimeWindows {
		s.Add(PairedUser{ID: 8, Role: command.RoleUser})
		st, _ := os.Stat(s.Path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	}
}

// A magnet link from Telegram is refused while torrent.remote is false
// (and torrents are off), with the reason.
func TestMagnetRefusedFromTelegram(t *testing.T) {
	x := setup(t, nil)
	from := x.f.count()
	x.f.say(olga, olga, "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=x")
	x.f.waitFor(from, "refusal", func(c call) bool {
		return c.chat() == olga && strings.Contains(c.text(), "owner at the PC")
	})
	if len(x.disp.M.List()) != 0 {
		t.Fatal("a job was added")
	}
}
