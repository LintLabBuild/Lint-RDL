// Package telegram is the Telegram bot adapter (spec §9.3): send a link
// from the phone, the PC at home downloads it.
//
// The bot long-polls the Bot API (outbound HTTPS only: no webhook, no open
// port). Only Telegram users paired at the PC with a one-time code may use
// it; each acts as telegram:<user id> with its role through the shared
// command.Dispatcher, so roles, own-jobs, rate limits and the audit log
// apply as for every other interface. Everything shown in Telegram is
// HTML-escaped; inline buttons carry short random ids that are bound to the
// user who got them and expire.
package telegram

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// Defaults.
const (
	DefaultPollTimeout   = 50 * time.Second
	DefaultProgressEvery = 15 * time.Second
	DefaultMinEditGap    = 3 * time.Second
	DefaultActionTTL     = 15 * time.Minute
)

// Config sets up a Bot.
type Config struct {
	API    *API
	Runner command.Runner
	Store  *Store
	Audit  *state.Audit // pairing attempts are logged here (optional)

	AllowGroups    bool
	NotifyOwnerAll bool

	PollTimeout   time.Duration // getUpdates long-poll wait
	ProgressEvery time.Duration // at most one progress edit per message this often
	MinEditGap    time.Duration // state changes: at most one edit per message this often
	ActionTTL     time.Duration // inline buttons expire after this
	FlushEvery    time.Duration // how often queued edits are sent (default 1 s)
	// PowerEditEvery: how often the power countdown message is edited
	// (default 10 s).
	PowerEditEvery time.Duration

	Now  func() time.Time
	Logf func(format string, a ...any)
}

// Bot is the Telegram adapter.
type Bot struct {
	Config

	codes codes

	mu       sync.Mutex
	actions  map[string]*action
	awaiting map[int64]*awaitName
	trackers map[string]*tracker
	recent   map[int64]*window // updates per account (flood limit)

	powerActs map[string]*powerAct
	powerKeys map[int64]string // owner -> tracker key of the countdown message
	powerSeq  int

	// addMu is held while a job is added and its progress message
	// attached, and while flush picks work, so a fast job's first events
	// never produce a second message.
	addMu sync.Mutex
}

// New returns a bot.
func New(c Config) *Bot {
	return &Bot{Config: c, actions: map[string]*action{}, awaiting: map[int64]*awaitName{}, trackers: map[string]*tracker{}, recent: map[int64]*window{},
		powerActs: map[string]*powerAct{}, powerKeys: map[int64]string{}}
}

func (b *Bot) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Bot) logf(format string, a ...any) {
	if b.Logf != nil {
		b.Logf("%s", b.API.redact(fmt.Sprintf(format, a...)))
	}
}

func dur(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// NewPairCode makes a 6-digit pairing code for role (user or owner),
// valid 5 minutes, usable once. The service calls it for
// `rdl pair telegram`.
func (b *Bot) NewPairCode(role command.Role) (string, time.Time, error) {
	return b.codes.newCode(b.now(), role)
}

// Run polls for updates until ctx ends, then waits for running handlers.
func (b *Bot) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(dur(b.FlushEvery, time.Second))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b.flush(ctx)
			}
		}
	}()
	sem := make(chan struct{}, 8)
	var offset int64
	fails := 0
	for ctx.Err() == nil {
		ups, err := b.API.GetUpdates(ctx, offset, dur(b.PollTimeout, DefaultPollTimeout))
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			fails++
			wait := backoff(fails, err)
			b.logf("telegram: %v; trying again in %s", err, wait)
			if b.API.sleep(ctx, wait) != nil {
				break
			}
			continue
		}
		fails = 0
		for _, u := range ups {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return nil
			}
			wg.Add(1)
			go func(u Update) {
				defer wg.Done()
				defer func() { <-sem }()
				b.safeHandle(ctx, u)
			}(u)
		}
	}
	return nil
}

// backoff: 429 waits retry_after; a rejected token waits 5 minutes;
// anything else 1 s, 2 s, 4 s ... up to 1 minute.
func backoff(fails int, err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Code == http.StatusTooManyRequests && ae.RetryAfter > 0:
			return time.Duration(ae.RetryAfter) * time.Second
		case ae.Code == http.StatusUnauthorized || ae.Code == http.StatusNotFound:
			return 5 * time.Minute
		}
	}
	d := time.Second << min(fails-1, 6)
	return min(d, time.Minute)
}

// ---- incoming messages ----

func identityOf(u PairedUser) command.Identity {
	return command.Identity{ID: "telegram:" + strconv.FormatInt(u.ID, 10), Via: "telegram", Role: u.Role}
}

func (b *Bot) dispatch(ctx context.Context, u PairedUser, name string, args []string, flags map[string]string) command.Result {
	return b.Runner.Dispatch(ctx, command.Command{Name: name, Args: args, Flags: flags, Identity: identityOf(u)})
}

func (b *Bot) reply(ctx context.Context, chat int64, html string) {
	if _, err := b.API.Send(ctx, chat, html, nil); err != nil && ctx.Err() == nil {
		b.logf("telegram: send: %v", err)
	}
}

// parse splits "/cmd@bot a b" into ("cmd", [a b]); plain text gives "".
func parse(text string) (string, []string) {
	f := strings.Fields(text)
	if len(f) == 0 || !strings.HasPrefix(f[0], "/") {
		return "", nil
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(f[0], "/"), "@")
	return strings.ToLower(name), f[1:]
}

// links returns the http(s) and magnet links in text (at most 5).
// Magnets are refused by the dispatcher unless torrent.remote is true.
func links(text string) []string {
	var out []string
	for _, f := range strings.Fields(text) {
		l := strings.ToLower(f)
		if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "magnet:?") {
			out = append(out, f)
			if len(out) == 5 {
				break
			}
		}
	}
	return out
}

// safeHandle handles one update; a panic in it is logged and never takes
// the service (and its downloads) down.
func (b *Bot) safeHandle(ctx context.Context, u Update) {
	defer func() {
		if r := recover(); r != nil {
			b.logf("telegram: internal error handling update %d: %v", u.UpdateID, r)
		}
	}()
	b.handle(ctx, u)
}

// updatesPerMinute is how many messages and taps one account (paired or
// not; owners excepted) gets handled per minute. More are ignored
// silently, so nobody can make the bot send without limit (strangers'
// /start hints, a paired user's plain text that never reaches the
// dispatcher's own limit) and use up the bot's sending budget.
const updatesPerMinute = 30

type window struct {
	start time.Time
	n     int
}

// allowUpdate counts one update from account id in a one-minute window.
func (b *Bot) allowUpdate(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if len(b.recent) > 4096 {
		for k, w := range b.recent {
			if now.Sub(w.start) >= time.Minute {
				delete(b.recent, k)
			}
		}
	}
	w := b.recent[id]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &window{start: now}
		b.recent[id] = w
	}
	w.n++
	return w.n <= updatesPerMinute
}

// admit applies the flood limit (owners are not limited).
func (b *Bot) admit(id int64, pu PairedUser, paired bool) bool {
	return (paired && pu.Role == command.RoleOwner) || b.allowUpdate(id)
}

const unpairedText = "This bot downloads to a PC and only answers people paired with it.\nAt the PC run <code>rdl pair telegram</code>, then send me <code>/pair 123456</code> with the code it shows."

func (b *Bot) handle(ctx context.Context, u Update) {
	if q := u.CallbackQuery; q != nil {
		b.handleCallback(ctx, q)
		return
	}
	m := u.Message
	// Only messages a person sent as themselves: not from bots, not on
	// behalf of a channel or group (sender_chat: anonymous admins,
	// channel posts), so nobody can speak as a paired account.
	if m == nil || m.From == nil || m.From.IsBot || m.SenderChat != nil {
		return
	}
	if m.Chat.Type != "private" && !b.AllowGroups {
		return // group chats are ignored, silently
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return
	}
	name, args := parse(text)
	pu, paired := b.Store.Lookup(m.From.ID)
	if !b.admit(m.From.ID, pu, paired) {
		return
	}
	if m.Chat.Type != "private" && (!paired || name == "pair") {
		// Groups (allow_groups): strangers get nothing there, not even the
		// hint, and pairing happens only in a private chat.
		return
	}
	if name == "pair" {
		b.pair(ctx, m, args, pu, paired)
		return
	}
	if !paired {
		if name == "start" {
			b.reply(ctx, m.Chat.ID, unpairedText)
		}
		return // everyone else unpaired: ignored, silently
	}
	chat := m.Chat.ID
	if name == "" {
		if aw := b.takeAwaiting(m.From.ID); aw != nil && len(links(text)) == 0 {
			b.newFolder(ctx, pu, aw, text)
			return
		}
		ls := links(text)
		if len(ls) == 0 {
			b.reply(ctx, chat, "Send me a link to download it, or /help.")
			return
		}
		for _, l := range ls {
			b.add(ctx, chat, pu, l)
		}
		return
	}
	switch name {
	case "start", "help":
		b.reply(ctx, chat, helpText)
	case "add":
		if len(args) == 0 {
			b.reply(ctx, chat, "Usage: /add &lt;link&gt; (or just send the link)")
			return
		}
		b.add(ctx, chat, pu, args[0])
	case "list":
		r := b.dispatch(ctx, pu, "list", nil, nil)
		views, _ := r.Data.([]engine.JobView)
		if !r.OK {
			b.reply(ctx, chat, formatResult(r))
			return
		}
		b.reply(ctx, chat, formatList(views))
	case "status":
		r := b.dispatch(ctx, pu, "status", args, nil)
		if v, ok := r.Data.(engine.JobView); ok && r.OK {
			b.reply(ctx, chat, formatJob(v))
			return
		}
		b.reply(ctx, chat, formatResult(r))
	case "folders":
		r := b.dispatch(ctx, pu, "folders", nil, nil)
		sf, _ := r.Data.([]policy.SaveFolder)
		if !r.OK || len(sf) == 0 {
			b.reply(ctx, chat, formatResult(r))
			return
		}
		var lines []string
		for _, f := range sf {
			lines = append(lines, bold(f.Label)+" "+code(f.Path))
		}
		b.reply(ctx, chat, joinCapped(lines, maxMessage))
	case "ls":
		r := b.dispatch(ctx, pu, "ls", args, nil)
		ents, _ := r.Data.([]policy.Entry)
		if !r.OK {
			b.reply(ctx, chat, formatResult(r))
			return
		}
		if len(ents) == 0 {
			b.reply(ctx, chat, "(empty)")
			return
		}
		var lines []string
		for i, e := range ents {
			if i == 40 {
				lines = append(lines, esc(fmt.Sprintf("… and %d more", len(ents)-40)))
				break
			}
			if e.IsDir {
				lines = append(lines, "📁 "+esc(e.Name))
			} else {
				lines = append(lines, "📄 "+esc(e.Name)+" "+esc(policy.HumanBytes(e.Size)))
			}
		}
		b.reply(ctx, chat, joinCapped(lines, maxMessage))
	case "wait", "add-batch":
		b.reply(ctx, chat, "Not available in chat. Progress messages update by themselves.")
	case "whendone", "power", "cancelpower", "when-done", "cancel-power":
		// The dispatcher's spellings go through the same Confirm flow.
		b.powerCommand(ctx, chat, pu, strings.ReplaceAll(name, "-", ""), args)
	default:
		if !slices.Contains(command.Names, name) {
			b.reply(ctx, chat, "Unknown command. /help")
			return
		}
		// pause, resume, cancel, retry, why, disk, whoami, and anything
		// else in the shared set: the dispatcher decides (roles apply).
		b.reply(ctx, chat, formatResult(b.dispatch(ctx, pu, name, args, nil)))
	}
}

func displayName(u *User) string {
	if u.Username != "" {
		return "@" + clip(u.Username, 64)
	}
	return clip(u.FirstName, 64)
}

func (b *Bot) pair(ctx context.Context, m *Message, args []string, pu PairedUser, paired bool) {
	chat := m.Chat.ID
	if len(args) != 1 {
		b.reply(ctx, chat, "Send <code>/pair 123456</code> with the code that <code>rdl pair telegram</code> shows at your PC.")
		return
	}
	role, err := b.codes.use(b.now(), m.From.ID, chat, args[0])
	who := "telegram:" + strconv.FormatInt(m.From.ID, 10)
	if err != nil {
		b.audit(who, "pair", "error: "+err.Error())
		if errors.Is(err, errTooMany) {
			b.reply(ctx, chat, "Too many wrong codes. Try again later.")
			return
		}
		b.reply(ctx, chat, "Wrong or expired code. Make a new one at the PC with <code>rdl pair telegram</code>.")
		return
	}
	if paired && pu.Role == command.RoleOwner && role == command.RoleUser {
		role = command.RoleOwner // a user code never demotes an owner
	}
	if err := b.Store.Add(PairedUser{ID: m.From.ID, Role: role, Name: displayName(m.From), Paired: b.now().UTC()}); err != nil {
		b.logf("telegram: saving the paired user: %v", err)
		b.reply(ctx, chat, "Pairing failed at the PC; see the rdl log.")
		return
	}
	b.audit(who, "pair", "ok: role "+string(role))
	b.logf("telegram: paired %s as %s", who, role)
	b.reply(ctx, chat, "✅ Paired as "+esc(string(role))+". Send me a link and your PC downloads it. /help")
}

func (b *Bot) audit(who, cmd, result string) {
	if b.Audit != nil {
		b.Audit.Log(state.AuditEntry{Identity: who, Via: "telegram", Command: cmd, Result: result})
	}
}

// ---- /add and the folder picker ----

// addSession is one link waiting for a folder choice.
type addSession struct {
	user    int64
	chat    int64
	msg     int64
	url     string
	name    string
	kind    string
	probe   string // formatted probe text
	sugg    []places.Suggestion
	expires time.Time
	done    bool
}

// action is what one inline button does. Telegram gives callback data
// 64 bytes, so a button carries only a random id that maps to this.
type action struct {
	sess    *addSession
	kind    string // save | choose | open | new | back | cancel
	path    string
	reason  string
	user    int64
	expires time.Time
}

type awaitName struct {
	sess    *addSession
	parent  string
	expires time.Time
}

func randomID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// button binds a new action to the session's user.
func (b *Bot) button(text string, s *addSession, kind, path, reason string) Button {
	id := randomID()
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for k, a := range b.actions {
		if now.After(a.expires) {
			delete(b.actions, k)
		}
	}
	b.actions[id] = &action{sess: s, kind: kind, path: path, reason: reason, user: s.user, expires: now.Add(dur(b.ActionTTL, DefaultActionTTL))}
	return Button{Text: label(text, 48), Data: id}
}

func (b *Bot) add(ctx context.Context, chat int64, pu PairedUser, rawURL string) {
	msg, err := b.API.Send(ctx, chat, "🔎 Checking the link…", nil)
	if err != nil {
		b.logf("telegram: send: %v", err)
		return
	}
	r := b.dispatch(ctx, pu, "probe", []string{rawURL}, nil)
	p, _ := r.Data.(*engine.ProbeResult)
	if !r.OK || p == nil {
		b.edit(ctx, chat, msg, formatResult(r), nil)
		return
	}
	kind := ""
	if p.Type != nil {
		kind = p.Type.Kind
	}
	s := &addSession{user: pu.ID, chat: chat, msg: msg, url: rawURL, name: p.Filename, kind: kind,
		probe: formatProbe(p), expires: b.now().Add(dur(b.ActionTTL, DefaultActionTTL))}
	args := []string{rawURL}
	if p.Filename != "" {
		args = append(args, p.Filename)
	}
	var flags map[string]string
	if kind != "" {
		flags = map[string]string{"kind": kind}
	}
	if sr := b.dispatch(ctx, pu, "suggest", args, flags); sr.OK {
		s.sugg, _ = sr.Data.([]places.Suggestion)
	}
	b.edit(ctx, chat, msg, s.probe, b.mainKeyboard(s))
}

func (b *Bot) mainKeyboard(s *addSession) Keyboard {
	var kb Keyboard
	for _, sg := range s.sugg {
		if !sg.IsParent {
			kb = append(kb, []Button{b.button("💾 Save to "+sg.Label, s, "save", sg.Path, fmt.Sprintf("suggested %q: %s", sg.Label, sg.Reason))})
			break
		}
	}
	kb = append(kb, []Button{b.button("📂 Choose folder…", s, "choose", "", "")}, []Button{b.button("✖ Cancel", s, "cancel", "", "")})
	return kb
}

func (b *Bot) chooseView(s *addSession) (string, Keyboard) {
	var kb Keyboard
	var lines []string
	for i, sg := range s.sugg {
		if i == 5 {
			break
		}
		lines = append(lines, esc(fmt.Sprintf("%d) %s: %s", i+1, sg.Label, sg.Reason)))
		if sg.IsParent {
			kb = append(kb, []Button{b.button(fmt.Sprintf("%d) %s", i+1, sg.Label), s, "open", sg.Path, "")})
		} else {
			kb = append(kb, []Button{b.button(fmt.Sprintf("%d) %s", i+1, sg.Label), s, "save", sg.Path, fmt.Sprintf("suggested %q: %s", sg.Label, sg.Reason))})
		}
	}
	kb = append(kb, []Button{b.button("◀ Back", s, "back", "", ""), b.button("✖ Cancel", s, "cancel", "", "")})
	text := s.probe + "\n\n<b>Where to?</b>"
	if len(lines) > 0 {
		text += "\n" + strings.Join(lines, "\n")
	}
	return text, kb
}

func (b *Bot) childrenView(ctx context.Context, pu PairedUser, s *addSession, parent string) (string, Keyboard) {
	r := b.dispatch(ctx, pu, "children", []string{parent}, nil)
	kids, _ := r.Data.([]string)
	var kb Keyboard
	for i, k := range kids {
		if i == 8 {
			break
		}
		kb = append(kb, []Button{b.button("📁 "+k, s, "save", filepath.Join(parent, k), "chosen in Telegram under "+folderLabel(parent))})
	}
	kb = append(kb,
		[]Button{b.button("✅ Save here ("+folderLabel(parent)+")", s, "save", parent, "chosen in Telegram")},
		[]Button{b.button("➕ New folder", s, "new", parent, ""), b.button("◀ Back", s, "choose", "", "")})
	text := s.probe + "\n\n" + bold(folderLabel(parent)+" ▸") + " newest first"
	if !r.OK {
		text += "\n❌ " + esc(r.Message)
	}
	return text, kb
}

const (
	cbExpired = "This button has expired (buttons last 15 minutes and end when rdl restarts). Send the link again."
	cbNotYou  = "This button isn't for you."
)

// takeAction looks up a button. It must exist, not be expired, and belong
// to the user who tapped it.
func (b *Bot) takeAction(id string, user int64) (*action, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.actions[id]
	if !ok || b.now().After(a.expires) || a.sess.done {
		delete(b.actions, id)
		return nil, cbExpired
	}
	if a.user != user {
		return nil, cbNotYou
	}
	if a.kind == "save" || a.kind == "cancel" {
		// Claimed here, under the lock: two quick taps (handled in
		// parallel) can't add the download twice.
		a.sess.done = true
	}
	return a, ""
}

// claim ends a session that is still open; false if it already ended
// (another tap or reply won).
func (b *Bot) claim(s *addSession) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.done {
		return false
	}
	s.done = true
	return true
}

// finish marks a session done: its buttons stop working.
func (b *Bot) finish(s *addSession) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s.done = true
	for k, a := range b.actions {
		if a.sess == s {
			delete(b.actions, k)
		}
	}
	for k, aw := range b.awaiting {
		if aw.sess == s {
			delete(b.awaiting, k)
		}
	}
}

func (b *Bot) handleCallback(ctx context.Context, q *CallbackQuery) {
	if q.Message != nil && q.Message.Chat.Type != "private" && !b.AllowGroups {
		return
	}
	pu, paired := b.Store.Lookup(q.From.ID)
	if !b.admit(q.From.ID, pu, paired) {
		return
	}
	if b.powerCallback(ctx, q, pu, paired) {
		return
	}
	a, why := b.takeAction(q.Data, q.From.ID)
	if a == nil {
		b.API.AnswerCallback(ctx, q.ID, why)
		return
	}
	if !paired {
		b.API.AnswerCallback(ctx, q.ID, "You are not paired any more.")
		return
	}
	b.API.AnswerCallback(ctx, q.ID, "")
	s := a.sess
	switch a.kind {
	case "save":
		b.save(ctx, pu, s, a.path, a.reason)
	case "choose":
		text, kb := b.chooseView(s)
		b.edit(ctx, s.chat, s.msg, text, kb)
	case "open":
		text, kb := b.childrenView(ctx, pu, s, a.path)
		b.edit(ctx, s.chat, s.msg, text, kb)
	case "new":
		b.mu.Lock()
		b.awaiting[pu.ID] = &awaitName{sess: s, parent: a.path, expires: b.now().Add(dur(b.ActionTTL, DefaultActionTTL))}
		b.mu.Unlock()
		if _, err := b.API.SendForceReply(ctx, s.chat, "Name of the new folder in "+bold(folderLabel(a.path))+"?"); err != nil {
			b.logf("telegram: send: %v", err)
		}
	case "back":
		b.edit(ctx, s.chat, s.msg, s.probe, b.mainKeyboard(s))
	case "cancel":
		b.finish(s)
		b.edit(ctx, s.chat, s.msg, s.probe+"\n\n✖ Cancelled.", nil)
	}
}

func (b *Bot) takeAwaiting(user int64) *awaitName {
	b.mu.Lock()
	defer b.mu.Unlock()
	aw := b.awaiting[user]
	delete(b.awaiting, user)
	if aw == nil || b.now().After(aw.expires) || aw.sess.done {
		return nil
	}
	return aw
}

func (b *Bot) newFolder(ctx context.Context, pu PairedUser, aw *awaitName, name string) {
	r := b.dispatch(ctx, pu, "mkdir", []string{strings.TrimSpace(name)}, map[string]string{"in": aw.parent})
	p, _ := r.Data.(string)
	if !r.OK || p == "" {
		b.reply(ctx, aw.sess.chat, formatResult(r))
		return
	}
	if !b.claim(aw.sess) {
		return
	}
	b.save(ctx, pu, aw.sess, p, "new folder made in Telegram")
}

// save adds the job with an explicit folder (so rdl learns the choice)
// and turns the probe message into the job's progress message.
func (b *Bot) save(ctx context.Context, pu PairedUser, s *addSession, dir, reason string) {
	b.finish(s)
	flags := map[string]string{"to": dir}
	if reason != "" {
		flags["reason"] = reason
	}
	if s.kind != "" {
		flags["kind"] = s.kind
	}
	b.addMu.Lock()
	r := b.dispatch(ctx, pu, "add", []string{s.url}, flags)
	job, _ := r.Data.(*state.Job)
	if !r.OK || job == nil {
		b.addMu.Unlock()
		b.edit(ctx, s.chat, s.msg, s.probe+"\n\n"+formatResult(r), nil)
		return
	}
	text := formatJob(engine.JobView{Job: *job})
	b.mu.Lock()
	t := b.trackers[job.ID]
	if t == nil {
		t = &tracker{lastState: job.State, want: text}
		b.trackers[job.ID] = t
	}
	t.chat, t.msg, t.sent, t.lastEdit = s.chat, s.msg, "", time.Time{}
	if t.want == "" {
		t.want = text
	}
	t.urgent = true
	b.mu.Unlock()
	b.addMu.Unlock()
	b.flush(ctx)
}

func (b *Bot) edit(ctx context.Context, chat, msg int64, html string, kb Keyboard) {
	if err := b.API.Edit(ctx, chat, msg, html, kb); err != nil && ctx.Err() == nil {
		b.logf("telegram: edit: %v", err)
	}
}

// ---- progress messages ----

// tracker is one job's progress message.
type tracker struct {
	chat, msg int64 // msg 0: not sent yet
	want      string
	sent      string
	lastEdit  time.Time
	lastState state.JobState
	urgent    bool // a state change waits to be shown
	final     bool // delete after the next send
	kb        Keyboard
	every     time.Duration // progress edits at most this often (0: ProgressEvery)
}

func isFinal(s state.JobState) bool {
	return s == state.StateDone || s == state.StateFailed || s == state.StateCancelled
}

// telegramUser returns the Telegram user id of a job owner
// ("telegram:<id>").
func telegramUser(owner string) (int64, bool) {
	rest, ok := strings.CutPrefix(owner, "telegram:")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil
}

// Publish takes an engine event. It only updates memory; flush sends.
// It never blocks on the network, so it is safe to call from the engine.
func (b *Bot) Publish(ev engine.Event) {
	if ev.Type == engine.EvPower && ev.Power != nil {
		b.publishPower(*ev.Power)
		return
	}
	if ev.Type == engine.EvNotice {
		return
	}
	v := ev.Job
	uid, fromTelegram := telegramUser(v.Owner)
	if b.NotifyOwnerAll && (isFinal(v.State) || v.State == state.StatePausedDisk) && ev.Type != engine.EvProgress {
		// Every other job: CLI, web, agents and other Telegram users
		// (the one who added it already has its progress message).
		b.notifyOwners(v, uid)
	}
	if !fromTelegram {
		return
	}
	text := formatJob(v)
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.trackers[v.ID]
	if t == nil {
		// A job from Telegram without a message yet (e.g. after a
		// restart): a new message to the user's private chat, if the
		// user is still paired.
		if _, ok := b.Store.Lookup(uid); !ok {
			return
		}
		t = &tracker{chat: uid}
		b.trackers[v.ID] = t
	}
	t.want = text
	if v.State != t.lastState {
		t.urgent = true
		t.lastState = v.State
	}
	if isFinal(v.State) {
		t.final, t.urgent = true, true
	}
}

func (b *Bot) notifyOwners(v engine.JobView, except int64) {
	us, err := b.Store.List()
	if err != nil {
		return
	}
	text := formatJob(v)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, u := range us {
		if u.Role != command.RoleOwner || u.ID == except {
			continue
		}
		key := v.ID + "@" + strconv.FormatInt(u.ID, 10) + "@" + string(v.State)
		if _, ok := b.trackers[key]; !ok {
			b.trackers[key] = &tracker{chat: u.ID, want: text, final: true, urgent: true}
		}
	}
}

type sendWork struct {
	key   string
	t     tracker
	isNew bool
}

// flush sends what is due: new messages at once, state changes when the
// message was last edited at least MinEditGap ago, progress at most every
// ProgressEvery.
func (b *Bot) flush(ctx context.Context) {
	b.addMu.Lock()
	b.mu.Lock()
	now := b.now()
	var work []sendWork
	for k, t := range b.trackers {
		if t.want == t.sent {
			if t.final {
				delete(b.trackers, k)
			}
			continue
		}
		gap := now.Sub(t.lastEdit)
		switch {
		case t.msg < 0: // its first message is being sent
			continue
		case t.msg == 0:
		case t.urgent && gap >= dur(b.MinEditGap, DefaultMinEditGap):
		case !t.urgent && gap >= dur(t.every, dur(b.ProgressEvery, DefaultProgressEvery)):
		default:
			continue
		}
		work = append(work, sendWork{key: k, t: *t, isNew: t.msg == 0})
		if t.msg == 0 {
			t.msg = -1
		}
		t.sent, t.lastEdit, t.urgent = t.want, now, false
		if t.final {
			delete(b.trackers, k)
		}
	}
	b.mu.Unlock()
	b.addMu.Unlock()
	for _, w := range work {
		if w.isNew {
			id, err := b.API.Send(ctx, w.t.chat, w.t.want, w.t.kb)
			if err != nil && ctx.Err() == nil {
				b.logf("telegram: send: %v", err)
			}
			b.mu.Lock()
			if t := b.trackers[w.key]; t != nil && t.msg < 0 {
				t.msg = id // 0 after an error: tried again on the next flush
				if err != nil {
					t.sent = ""
				}
			}
			b.mu.Unlock()
			continue
		}
		b.edit(ctx, w.t.chat, w.t.msg, w.t.want, w.t.kb)
	}
}
