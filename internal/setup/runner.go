package setup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/netif"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
	"github.com/lintlabbuild/lint-rdl/internal/webui"
)

// Runner runs the "setup" command inside the background service. The
// dispatcher has already checked the role (owner) and that every action
// but "status" comes from the PC; RunSetup checks atPC once more for the
// actions (defence in depth) and strips the status for remote callers.
type Runner struct {
	// Load reads config.yaml (the file, not the copy the service runs with).
	Load      func() (*config.Config, error)
	ConfigDir string
	StateDir  string
	// Running is the config the service started with: a difference to
	// the file means a restart is needed.
	Running *config.Config
	// TelegramMe checks a bot token (nil: not checked).
	TelegramMe func(ctx context.Context, cfg *config.Config, token string) (string, error)
	// Pair makes a Telegram pairing code; nil (or returning nil) while the
	// bot isn't running.
	Pair func() func(role command.Role) (string, time.Time, error)
	// ApplyFolders hands the new save and blocked folders to the running
	// service so they work at once (nil: a restart is needed).
	ApplyFolders func(roots, deny []string)
	// Exe is this rdl's path (MCP snippet).
	Exe string
	// NetList lists the network adapters (default netif.List).
	NetList func() ([]netif.Iface, error)
	// Autostart reports start-at-login (nil: unknown).
	Autostart func() (supported, installed bool)
	// AutostartSet turns start-at-login on or off and says what it did
	// (nil: not available).
	AutostartSet func(on bool) (string, error)
	// BrowserSet registers or removes the browser extension's native
	// host (nil: not available).
	BrowserSet func(on bool) ([]string, error)
	// Browser returns `rdl browser status` lines (nil: unknown).
	Browser func() []string

	mu sync.Mutex
	// tokenChanged: the Telegram token changed since the service started.
	tokenChanged bool
}

type action func(r *Runner, ctx context.Context, c command.Command) command.Result

// actions are every setup action. All but "status" are at the PC only:
// command.SetupRemoteActions lists the exceptions, and the dispatcher
// refuses the rest for remote callers before they get here.
var actions map[string]action

func init() {
	actions = map[string]action{
		"status":             (*Runner).status,
		"web-password":       (*Runner).webPassword,
		"web-password-clear": (*Runner).webPasswordClear,
		"web-hosts":          (*Runner).webHosts,
		"telegram-token":     (*Runner).telegramToken,
		"telegram-disable":   (*Runner).telegramDisable,
		"telegram-pair":      (*Runner).telegramPair,
		"telegram-unpair":    (*Runner).telegramUnpair,
		"torrent-test":       (*Runner).torrentTest,
		"torrent-save":       (*Runner).torrentSave,
		"torrent-disable":    (*Runner).torrentDisable,
		"browse":             func(r *Runner, ctx context.Context, c command.Command) command.Result { return r.browse(ctx, c) },
		"roots-add":          listAction("roots", "add"),
		"roots-remove":       listAction("roots", "remove"),
		"deny-add":           listAction("deny", "add"),
		"deny-remove":        listAction("deny", "remove"),
		"autostart-on":       autostartAct(true),
		"autostart-off":      autostartAct(false),
		"browser-on":         browserAct(true),
		"browser-off":        browserAct(false),
		"segments":           (*Runner).segments,
		"interfaces":         (*Runner).interfaces,
	}
}

// Actions lists every setup action name (sorted).
func Actions() []string {
	var out []string
	for k := range actions {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// secretFlags are flags that carry secrets: never echoed back.
var secretFlags = []string{"password", "token"}

func fail(err error) command.Result { return command.Result{OK: false, Message: err.Error()} }

func ok(msg string) command.Result { return command.Result{OK: true, Message: msg} }

const restartNote = " Restart rdl to apply it (`rdl serve --stop`, then `rdl serve`, or `systemctl --user restart rdl`)."

// RunSetup implements command.SetupRunner.
func (r *Runner) RunSetup(ctx context.Context, c command.Command, atPC bool) command.Result {
	name := command.SetupAction(c)
	act, found := actions[name]
	if !found {
		return fail(fmt.Errorf("unknown setup action %q (one of: %s)", name, strings.Join(Actions(), ", ")))
	}
	if !atPC && !command.SetupRemoteActions[name] {
		return fail(command.ErrNotAtPC)
	}
	if name == "status" {
		return r.statusFor(ctx, atPC)
	}
	r.mu.Lock()
	res := act(r, ctx, c)
	r.mu.Unlock()
	// Whatever went wrong, a secret typed in never comes back.
	for _, k := range secretFlags {
		if v := c.Flags[k]; len(v) >= 4 {
			res.Message = strings.ReplaceAll(res.Message, v, "[hidden]")
		}
	}
	return res
}

func (r *Runner) load() (*config.Config, error) {
	if r.Load == nil {
		return nil, errors.New("no config")
	}
	return r.Load()
}

func arg(c command.Command, i int) string {
	if len(c.Args) > i {
		return strings.TrimSpace(c.Args[i])
	}
	return ""
}

// ---- web ----

func (r *Runner) webPassword(_ context.Context, c command.Command) command.Result {
	if err := webui.NewPasswords(r.ConfigDir).Set(c.Flags["password"]); err != nil {
		return fail(err)
	}
	return ok("Remote access password saved (salted PBKDF2 hash). It works at once; open connections stay.")
}

func (r *Runner) webPasswordClear(context.Context, command.Command) command.Result {
	if err := webui.NewPasswords(r.ConfigDir).Clear(); err != nil {
		return fail(err)
	}
	return ok("Remote access password removed. Only this PC can connect now; tunnels are refused.")
}

func (r *Runner) webHosts(_ context.Context, c command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	var hosts []string
	for _, a := range c.Args[1:] {
		for _, h := range strings.FieldsFunc(a, func(r rune) bool { return r == ',' || r == ' ' }) {
			hosts = append(hosts, strings.ToLower(strings.TrimSuffix(h, ".")))
		}
	}
	cfg.Web.Hosts = hosts
	if err := cfg.Save(); err != nil {
		return fail(err)
	}
	if len(hosts) == 0 {
		return ok("web.hosts cleared." + restartNote)
	}
	return ok("web.hosts = " + strings.Join(hosts, ", ") + "." + restartNote)
}

// ---- Telegram ----

func (r *Runner) telegramToken(ctx context.Context, c command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	var me TelegramMe
	if r.TelegramMe != nil {
		me = func(ctx context.Context, tok string) (string, error) { return r.TelegramMe(ctx, cfg, tok) }
	}
	res, err := SetTelegramToken(ctx, cfg, r.ConfigDir, c.Flags["token"], me)
	if err != nil {
		return fail(err)
	}
	r.tokenChanged = true
	msg := "Token saved."
	if res.Bot != "" {
		msg = "Token OK: this is @" + res.Bot + ". Saved."
	} else if res.CheckErr != nil {
		msg = "Could not reach Telegram to check the token; saved anyway."
	}
	return ok(msg + restartNote + " Then make a pairing code here.")
}

func (r *Runner) telegramDisable(context.Context, command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	if err := DisableTelegram(cfg, r.ConfigDir); err != nil {
		return fail(err)
	}
	r.tokenChanged = true
	return ok("Telegram bot turned off and its token deleted. Paired accounts are kept." + restartNote)
}

// PairCode is the data of "setup telegram-pair".
type PairCode struct {
	Code    string    `json:"code"`
	Command string    `json:"command"`
	Expires time.Time `json:"expires"`
	Role    string    `json:"role"`
}

func (r *Runner) telegramPair(_ context.Context, c command.Command) command.Result {
	var pair func(command.Role) (string, time.Time, error)
	if r.Pair != nil {
		pair = r.Pair()
	}
	if pair == nil {
		return fail(errors.New("the Telegram bot isn't running: save a bot token, then restart rdl"))
	}
	role := command.RoleUser
	switch c.Flags["role"] {
	case "", "user":
	case "owner":
		role = command.RoleOwner
	default:
		return fail(errors.New("role must be user or owner"))
	}
	code, exp, err := pair(role)
	if err != nil {
		return fail(err)
	}
	// The code is a secret: it is in Data, never in Message (which is logged).
	return command.Result{OK: true, Message: "Pairing code made.",
		Data: PairCode{Code: code, Command: "/pair " + code, Expires: exp, Role: string(role)}}
}

func (r *Runner) telegramUnpair(_ context.Context, c command.Command) command.Result {
	who := arg(c, 1)
	st := telegram.OpenStore(r.StateDir)
	var n int
	var err error
	if who == "all" {
		n, err = st.Remove(0, true)
	} else {
		id, perr := strconv.ParseInt(who, 10, 64)
		if perr != nil {
			return fail(errors.New("usage: setup telegram-unpair <user id|all>"))
		}
		n, err = st.Remove(id, false)
	}
	if err != nil {
		return fail(err)
	}
	if n == 0 {
		return fail(errors.New("no such paired account"))
	}
	return ok(fmt.Sprintf("Removed %d Telegram account(s). It works at once.", n))
}

// ---- torrents ----

func torrentFrom(c command.Command) *Torrent {
	return &Torrent{Client: c.Flags["client"], URL: c.Flags["url"], User: c.Flags["user"], Secret: c.Flags["password"]}
}

func (r *Runner) torrentTest(ctx context.Context, c command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	t := torrentFrom(c)
	if t.Secret == "" && c.Flags["keep-password"] == "yes" {
		t.Secret, _ = torrent.LoadSecret(r.ConfigDir)
	}
	name, err := t.Connect(ctx, cfg)
	if err != nil {
		return fail(errors.New(strings.Replace(err.Error(), "; nothing saved", "", 1)))
	}
	return ok("Connected to " + name + ".")
}

func (r *Runner) torrentSave(ctx context.Context, c command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	t := torrentFrom(c)
	if t.Secret == "" && c.Flags["keep-password"] == "yes" {
		if t.Secret, err = torrent.LoadSecret(r.ConfigDir); err != nil {
			return fail(err)
		}
	}
	name, err := t.Connect(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	if _, err := t.Save(cfg, r.ConfigDir); err != nil {
		return fail(err)
	}
	return ok("Connected to " + name + " and saved. Magnet links and .torrent files now go there." + restartNote)
}

func (r *Runner) torrentDisable(context.Context, command.Command) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	if err := DisableTorrent(cfg, r.ConfigDir); err != nil {
		return fail(err)
	}
	return ok("Torrents are off and the stored password is deleted." + restartNote)
}

// ---- folders ----

func listAction(which, op string) action {
	return func(r *Runner, _ context.Context, c command.Command) command.Result {
		p := arg(c, 1)
		if p == "" || !filepath.IsAbs(p) {
			return fail(errors.New("give the folder's full path (e.g. D:\\Downloads or /home/me/Downloads)"))
		}
		cfg, err := r.load()
		if err != nil {
			return fail(err)
		}
		val, changed, err := EditList(cfg, which, op, p)
		if err != nil {
			return fail(err)
		}
		if !changed {
			return ok("Already listed: " + val)
		}
		what := map[string]string{"roots": "Save folder", "deny": "Blocked folder"}[which]
		verb := map[string]string{"add": "added", "remove": "removed"}[op]
		if r.applyFolders(cfg) {
			return ok(what + " " + verb + ": " + val + ". It works now, no restart needed.")
		}
		return ok(what + " " + verb + ": " + val + "." + restartNote)
	}
}

// applyFolders puts the saved folder lists into the running service and
// into Running, so the page does not ask for a restart. It reports false
// when the service can't take them live.
func (r *Runner) applyFolders(cfg *config.Config) bool {
	if r.ApplyFolders == nil {
		return false
	}
	pp := cfg.PathPolicy()
	r.ApplyFolders(pp.Roots, pp.Deny)
	if r.Running != nil { // r.mu is held: RunSetup runs every action under it
		cp := *r.Running
		cp.Roots, cp.Deny, cp.DefaultRoot = cfg.Roots, cfg.Deny, cfg.DefaultRoot
		r.Running = &cp
	}
	return true
}

// ---- network ----

func (r *Runner) segments(_ context.Context, c command.Command) command.Result {
	n, err := strconv.Atoi(arg(c, 1))
	if err != nil || n < 1 || n > 16 {
		return fail(errors.New("segments per file must be 1..16"))
	}
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	cfg.SegmentsPerFile = n
	if err := cfg.Save(); err != nil {
		return fail(err)
	}
	return ok(fmt.Sprintf("segments_per_file = %d.%s", n, restartNote))
}

func (r *Runner) interfaces(_ context.Context, c command.Command) command.Result {
	var names []string
	for _, a := range c.Args[1:] {
		if a = strings.TrimSpace(a); a != "" {
			names = append(names, a)
		}
	}
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	switch {
	case len(names) == 0:
		return fail(errors.New("usage: setup interfaces off | auto | <adapter> [<adapter>...]"))
	case len(names) == 1 && (names[0] == "off" || names[0] == "auto"):
		cfg.Interfaces, cfg.InterfaceNames = names[0], nil
	default:
		cfg.Interfaces, cfg.InterfaceNames = "list", names
	}
	if err := cfg.Save(); err != nil {
		return fail(err)
	}
	v := cfg.Interfaces
	if v == "list" {
		v = strings.Join(names, ", ")
	}
	return ok("interfaces = " + v + "." + restartNote)
}

// ---- start at login, browser extension ----

func autostartAct(on bool) action {
	return func(r *Runner, _ context.Context, _ command.Command) command.Result {
		if r.AutostartSet == nil {
			return fail(errors.New("start at login can't be changed here"))
		}
		msg, err := r.AutostartSet(on)
		if err != nil {
			return fail(err)
		}
		return ok(msg)
	}
}

func browserAct(on bool) action {
	return func(r *Runner, _ context.Context, _ command.Command) command.Result {
		if r.BrowserSet == nil {
			return fail(errors.New("the browser extension can't be set up here"))
		}
		lines, err := r.BrowserSet(on)
		if err != nil {
			return fail(err)
		}
		head := "Browser extension removed."
		if on {
			head = "rdl is registered with your browsers. Restart the browser if it was open, then load the extension."
		}
		return ok(strings.TrimSpace(head + "\n" + strings.Join(lines, "\n")))
	}
}
