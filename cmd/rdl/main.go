// Command rdl is a resumable download manager: downloads that survive
// network drops and shutdowns, and never run, open or send out what they
// download.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/nativehost"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

var version = "0.1.0-dev"

const usage = `rdl - resumable download manager

Downloads:
  rdl probe <url>                       report size, resumability, checksum, name (no download)
  rdl get <url>... [flags]              show what it is, then download in this window (resumes if run again)
  rdl add <url> [flags]                 queue a download (run it with "rdl run")
  rdl add-batch <manifest.json>         queue many: [{"url","to","name","sha256"}]
  rdl run [--exit-when-done]            process the queue in this window
  rdl list | status <id> | wait [<id>...] [--timeout 30m]
  rdl pause|resume|cancel|remove|verify <id>
  rdl retry <id> [--resume-mode ratchet|missing-only|restart]
  rdl relink <id> <new-url> [--sha256 h] [--resume-mode m]
                                        continue a job from a new link (expired temporary links)
  rdl cancel <id> --delete-data         torrents: also delete what the client downloaded

Torrents (off by default; handed to your own client, see docs/TORRENTS.md):
  rdl torrent setup | status | disable  connect qBittorrent, Transmission or aria2 on this PC (password hidden)
  rdl get|add|probe <magnet:...|.torrent link|file.torrent>
                                        probe lists a .torrent's files first; the client downloads, checks and seeds

Folders:
  rdl folders | ls [path] | mkdir <name> [--in folder] | disk
  rdl suggest <url> [name]              where rdl would suggest saving this link, and why
  rdl move <id> <folder>                move a finished file (never overwrites); rdl learns from it
  rdl why <id>                          why a download went to its folder
  rdl folders parent [list|add|remove] <folder>
                                        a parent shows as one entry; picking it lists its subfolders

Background service:
  rdl serve                             run downloads in the background (Ctrl+C stops; jobs resume next start)
  rdl serve status | --stop             is it running? / stop it
  rdl serve --install | --uninstall     start it when you log in (systemd user unit / Task Scheduler)
  While it runs, every command above talks to it, and downloads keep going
  after the command (or your agent) exits.

Web UI (served by rdl serve when web.enabled is true):
  rdl web link | open [--host name]     one-time sign-in link (5 min) / open it in your browser
  rdl web password [--clear]            set the password for phones and tunnels (hashed, never in config.yaml)
  rdl web [status]                      is it on, where, is a password set

Telegram bot (runs inside rdl serve; send links from your phone):
  rdl telegram setup | status | disable store the bot token from @BotFather (hidden input) / show / turn off
  rdl pair telegram [--owner]           one-time code (5 min): send /pair <code> to your bot
  rdl pair list                         paired Telegram users
  rdl unpair telegram <id|all>          remove them (works at once)

Browser extension (Chrome, Edge, Brave, Firefox):
  rdl browser install | uninstall | status
                                        register rdl with your browsers (native messaging; no port is opened)
  rdl native-host                       started by the browser, not by you

Power (needs rdl serve; owner only; countdown power.countdown_seconds, default 60 s):
  rdl when-done <sleep|hibernate|shutdown|nothing>
                                        sleep / hibernate / shut down when the queue is done
  rdl power <sleep|hibernate|shutdown> --confirm
                                        do it now, after the countdown
  rdl power status | rdl cancel-power   what is set / stop it (works until the countdown ends)

AI agents:
  rdl mcp                               MCP server over stdio (started by your agent)
  rdl mcp --print-config                config snippet for Claude Code / Claude Desktop

At the PC only (config):
  rdl setup                             first-time setup
  rdl config [show|path|set <key> <value>]
  rdl roots [list|add|remove] <folder>
  rdl deny [list|add|remove] <folder>
  rdl allow-private [list|add|remove] <ip or cidr>
  rdl audit [-n 50]
  rdl whoami | version

Flags for get/add: --to <folder|@favorite>  --name <file>  --sha256 <hash>  --dup copy
                   --all (web folders: every file)  -y (don't ask)  --json
                   --resume-mode auto|ratchet|missing-only|restart (server can't resume)
                   --segments N (1..16 parallel connections; only used when the server allows it)

Networks:
  rdl net list [--json]                 network adapters: address, gateway, default route, metered hint

rdl get shows what a link is (type, size, files inside) and, in a terminal,
asks where to save it: up to 5 suggestions learned from where you saved
similar files, each with its reason (Enter takes the first), plus your save
folders and folders pinned in File Explorer / your file manager.
Git repository links are cloned if Git is installed.
Streaming sites (YouTube, Netflix, Spotify...) and stream playlists are refused.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	// A browser starting rdl from its host manifest passes its own
	// arguments (the extension origin, or Firefox's manifest path and ID).
	if b, ok := nativehost.LaunchedByBrowser(args); ok {
		if err := cmdNativeHost(b, stdout); err != nil {
			fmt.Fprintln(stderr, "rdl native-host:", err)
			return 1
		}
		return 0
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "version", "--version":
		fmt.Fprintln(stdout, "rdl", version)
	case "setup":
		err = cmdSetup(rest, stdout)
	case "config":
		err = cmdConfig(rest, stdout)
	case "roots":
		err = cmdList(rest, stdout, "roots")
	case "deny":
		err = cmdList(rest, stdout, "deny")
	case "allow-private":
		err = cmdList(rest, stdout, "allow-private")
	case "probe":
		err = cmdProbe(rest, stdout)
	case "get":
		err = cmdGet(rest, stdout, stderr)
	case "add":
		err = cmdAdd(rest, stdout)
	case "add-batch":
		err = cmdAddBatch(rest, stdout)
	case "run":
		err = cmdRun(rest, stdout, stderr)
	case "list", "ls-jobs":
		err = cmdJobs(rest, stdout)
	case "folders":
		if len(rest) > 0 && rest[0] == "parent" {
			err = cmdDispatch("parent", rest[1:], stdout)
		} else {
			err = cmdDispatch(cmd, rest, stdout)
		}
	case "status", "pause", "resume", "cancel", "retry", "relink", "verify", "whoami", "ls", "mkdir", "disk", "suggest", "move", "why":
		err = cmdDispatch(cmd, rest, stdout)
	case "remove":
		err = cmdRemove(rest, stdout)
	case "wait":
		err = cmdWait(rest, stdout)
	case "audit":
		err = cmdAudit(rest, stdout)
	case "limit":
		err = cmdLimit(rest, stdout)
	case "mcp":
		err = cmdMCP(rest, stdout, stderr)
	case "serve":
		err = cmdServe(rest, stdout, stderr)
	case "web":
		err = cmdWeb(rest, stdout)
	case "browser":
		err = cmdBrowser(rest, stdout)
	case "native-host":
		b := "chrome"
		if len(rest) > 0 && nativehost.Browsers[rest[0]] {
			b = rest[0]
		}
		err = cmdNativeHost(b, stdout)
	case "torrent":
		err = cmdTorrent(rest, stdout)
	case "telegram":
		err = cmdTelegram(rest, stdout)
	case "net":
		err = cmdNet(rest, stdout)
	case "pair":
		err = cmdPair(rest, stdout)
	case "unpair":
		err = cmdUnpair(rest, stdout)
	case "when-done", "power", "cancel-power":
		err = cmdPower(cmd, rest, stdout)
	case "daemon":
		err = fmt.Errorf("%s arrives in a later phase (see docs/USAGE.md)", cmd)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			if ee.msg != "" {
				fmt.Fprintln(stderr, ee.msg)
			}
			return ee.code
		}
		fmt.Fprintln(stderr, "rdl:", err)
		return 1
	}
	return 0
}

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

// parseInterspersed lets flags appear before or after positional args.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// ---- config commands (PC only) ----

func cmdSetup(args []string, w io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if len(cfg.Roots) == 0 {
		var root string
		if len(args) > 0 {
			root = args[0]
		} else if h, err := os.UserHomeDir(); err == nil {
			root = filepath.Join(h, "Downloads")
		}
		if root != "" {
			abs, _ := filepath.Abs(root)
			if err := os.MkdirAll(abs, 0o755); err != nil {
				return err
			}
			cfg.Roots = []string{abs}
		}
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	defer noteRestart(w)
	fmt.Fprintf(w, "Config:  %s\nState:   %s\nSave folders:\n", cfg.Path(), config.StateDir())
	for _, r := range cfg.Roots {
		fmt.Fprintln(w, "  "+r)
	}
	fmt.Fprintln(w, "\nAdd more with `rdl roots add <folder>`. Try `rdl probe <url>` and `rdl get <url>`.")
	return nil
}

func cmdConfig(args []string, w io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	sub := "show"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "show":
		fmt.Fprint(w, cfg.Render())
	case "path":
		fmt.Fprintln(w, cfg.Path())
	case "set":
		if len(args) != 3 {
			return errors.New("usage: rdl config set <key> <value>")
		}
		key, val := args[1], args[2]
		if strings.HasPrefix(key, "roots") || strings.HasPrefix(key, "allow_private") || strings.HasPrefix(key, "deny") || strings.HasPrefix(key, "domain_allowlist") {
			return errors.New("use `rdl roots|deny|allow-private` for lists, or edit the file")
		}
		src := cfg.Render()
		// Replace "key: ..." or "  sub: ..." for section.key.
		lines := strings.Split(src, "\n")
		found := false
		if i := strings.IndexByte(key, '.'); i > 0 {
			sec, sub := key[:i], key[i+1:]
			in := false
			for n, l := range lines {
				if strings.HasPrefix(l, sec+":") {
					in = true
					continue
				}
				if in && strings.HasPrefix(l, "  "+sub+":") {
					lines[n] = "  " + sub + ": " + val
					found = true
					break
				}
				if in && !strings.HasPrefix(l, "  ") {
					break
				}
			}
		} else {
			for n, l := range lines {
				if strings.HasPrefix(l, key+":") {
					lines[n] = key + ": " + val
					found = true
					break
				}
			}
		}
		if !found {
			return fmt.Errorf("unknown key %q", key)
		}
		ncfg, err := config.Parse(strings.Join(lines, "\n"), cfg.Path())
		if err != nil {
			return err
		}
		if err := ncfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(w, "%s = %s\n", key, val)
		noteRestart(w)
	default:
		return fmt.Errorf("unknown config command %q", sub)
	}
	return nil
}

func cmdList(args []string, w io.Writer, which string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	var list *[]string
	switch which {
	case "roots":
		list = &cfg.Roots
	case "deny":
		list = &cfg.Deny
	case "allow-private":
		list = &cfg.AllowPrivate
	}
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list":
		for _, r := range *list {
			fmt.Fprintln(w, r)
		}
		return nil
	case "add", "remove":
		if len(args) != 2 {
			return fmt.Errorf("usage: rdl %s %s <value>", which, sub)
		}
	default:
		return fmt.Errorf("usage: rdl %s [list|add|remove] <value>", which)
	}
	val := args[1]
	if which != "allow-private" {
		abs, err := filepath.Abs(val)
		if err != nil {
			return err
		}
		val = abs
		if which == "roots" && sub == "add" {
			if st, err := os.Stat(val); err != nil || !st.IsDir() {
				return fmt.Errorf("%s is not an existing folder", val)
			}
			for _, f := range cfg.PathPolicy().Forbidden {
				if policy.IsWithin(f, val) || policy.IsWithin(val, f) {
					return fmt.Errorf("%s overlaps the protected folder %s", val, f)
				}
			}
		}
	} else if sub == "add" {
		p, err := policy.ParseAllowPrivate(val)
		if err != nil {
			return err
		}
		val = p.String()
		if p.Addr().Is4() && p.Bits() == 32 || p.Addr().Is6() && p.Bits() == 128 {
			val = p.Addr().String()
		}
	}
	idx := -1
	for i, r := range *list {
		if strings.EqualFold(r, val) {
			idx = i
		}
	}
	if sub == "add" {
		if idx >= 0 {
			fmt.Fprintln(w, "already listed:", val)
			return nil
		}
		*list = append(*list, val)
	} else {
		if idx < 0 {
			return fmt.Errorf("%s is not listed", val)
		}
		*list = append((*list)[:idx], (*list)[idx+1:]...)
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s: %s\n", which, map[string]string{"add": "added", "remove": "removed"}[sub], val)
	defer noteRestart(w)
	if which == "allow-private" && sub == "add" {
		fmt.Fprintln(w, "Warning: rdl may now download from this private address. Remove it with `rdl allow-private remove`.")
	}
	return nil
}

// ---- downloads ----

func cmdProbe(args []string, w io.Writer) error {
	fs := newFlags("probe")
	asJSON := fs.Bool("json", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: rdl probe <url> [--json]")
	}
	if path, data, ok, err := localTorrent(pos[0]); ok || err != nil {
		if err != nil {
			return err
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		r, err := probeLocalTorrent(cfg, path, data)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(w, r)
		}
		printProbe(w, r, 30)
		return nil
	}
	a, err := openAny(false)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	r, err := a.probe(ctx, pos[0])
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(w, r)
	}
	printProbe(w, r, 30)
	return nil
}

type addFlags struct {
	to, name, sha, dup, rmode, segs *string
	asJSON, all, yes                *bool
}

func newAddFlags(name string) (*flag.FlagSet, addFlags) {
	fs := newFlags(name)
	return fs, addFlags{
		to:     fs.String("to", "", ""),
		name:   fs.String("name", "", ""),
		sha:    fs.String("sha256", "", ""),
		dup:    fs.String("dup", "", ""),
		rmode:  fs.String("resume-mode", "", ""),
		segs:   fs.String("segments", "", ""),
		asJSON: fs.Bool("json", false, ""),
		all:    fs.Bool("all", false, ""),
		yes:    fs.Bool("y", false, ""),
	}
}

func cmdAdd(args []string, w io.Writer) error {
	fs, f := newAddFlags("add")
	pos, err := parseInterspersed(fs, args)
	if err != nil || len(pos) == 0 {
		return errors.New("usage: rdl add <url>... [--to folder] [--name file] [--sha256 hash] [--dup copy]")
	}
	if len(pos) > 1 && *f.name != "" {
		return errors.New("--name works with one URL only")
	}
	a, err := openAny(false)
	if err != nil {
		return err
	}
	defer a.close()
	if len(a.paths.Roots) == 0 {
		return errNoRoots
	}
	ctx, cancel := signalContext()
	defer cancel()
	if *f.all {
		plan, err := planDownloads(ctx, a, pos, true, true, w)
		if err != nil {
			return err
		}
		pos = pos[:0]
		for _, p := range plan {
			pos = append(pos, p.url)
		}
	}
	var jobs []*state.Job
	for _, u := range pos {
		dup := ""
		if *f.dup == "copy" {
			dup = "copy"
		}
		// The command layer learns from an explicit --to.
		flags := map[string]string{"to": *f.to, "name": *f.name, "sha256": *f.sha, "dup": dup, "resume-mode": *f.rmode, "segments": *f.segs}
		if err := torrentFlags(u, flags); err != nil {
			return err
		}
		r := a.dispatch(ctx, "add", []string{u}, flags)
		if err := resultErr(r); err != nil {
			return fmt.Errorf("%s: %w", u, err)
		}
		job, _ := r.Data.(*state.Job)
		if job == nil {
			return fmt.Errorf("%s: %s", u, r.Message)
		}
		jobs = append(jobs, job)
		if !*f.asJSON {
			fmt.Fprintf(w, "queued %s  %s -> %s\n", job.ID, job.Name, job.Dir)
		}
	}
	if *f.asJSON {
		return printJSON(w, jobs)
	}
	if a.remote() {
		fmt.Fprintln(w, "The rdl service downloads it now (`rdl list`, `rdl wait`).")
	} else {
		fmt.Fprintln(w, "Run `rdl run` to start (or it is picked up by a running `rdl run`).")
	}
	return nil
}

// manifestEntry is one line of an add-batch manifest.
type manifestEntry struct {
	URL    string `json:"url"`
	To     string `json:"to"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func cmdAddBatch(args []string, w io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: rdl add-batch <manifest.json>")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var entries []manifestEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("manifest must be a JSON list of {url,to,name,sha256}: %w", err)
	}
	a, err := openAny(false)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	for i, e := range entries {
		size := ""
		if e.Size > 0 {
			size = strconv.FormatInt(e.Size, 10)
		}
		r := a.dispatch(ctx, "add", []string{e.URL}, map[string]string{"to": e.To, "name": e.Name, "sha256": e.SHA256, "size": size})
		job, _ := r.Data.(*state.Job)
		if !r.OK || job == nil {
			fmt.Fprintf(w, "#%d %s: %s\n", i+1, e.URL, r.Message)
			continue
		}
		fmt.Fprintf(w, "queued %s  %s -> %s\n", job.ID, job.Name, job.Dir)
	}
	return nil
}

func cmdGet(args []string, w, ew io.Writer) error {
	fs, f := newAddFlags("get")
	pos, err := parseInterspersed(fs, args)
	if err != nil || len(pos) == 0 {
		return errors.New("usage: rdl get <url>... [--to folder] [--name file] [--sha256 hash]")
	}
	if len(pos) > 1 && *f.name != "" {
		return errors.New("--name works with one URL only")
	}
	a, err := openAny(true)
	if err != nil {
		return err
	}
	defer a.close()
	if len(a.paths.Roots) == 0 {
		return errNoRoots
	}
	// Tell the user what each link is before downloading anything.
	interactive := isInteractive() && !*f.yes && !*f.asJSON
	pctx, pcancel := signalContext()
	plan, err := planDownloads(pctx, a, pos, *f.all, *f.asJSON, w)
	pcancel()
	if err != nil {
		return err
	}
	dir := *f.to
	reason := ""
	if interactive {
		if dir == "" {
			if dir, reason, err = pickFolder(a, w, plan); err != nil {
				return err
			}
		}
		what := fmt.Sprintf("%d downloads", len(plan))
		if len(plan) == 1 {
			what = "this"
		}
		target := dir
		if target == "" {
			target = a.paths.DefaultRoot()
		}
		if !confirm(w, fmt.Sprintf("Download %s into %s?", what, target)) {
			return exitError{code: 1, msg: "cancelled"}
		}
	}
	ctx, cancel := signalContext()
	defer cancel()
	var ids []string
	for _, p := range plan {
		u := p.url
		sha := *f.sha
		if sha == "" {
			sha = p.sha
		}
		kind := ""
		if p.probed != nil && p.probed.Type != nil {
			kind = p.probed.Type.Kind
		}
		flags := map[string]string{"name": *f.name, "sha256": sha, "resume-mode": *f.rmode, "reason": reason, "kind": kind, "segments": *f.segs}
		if p.size > 0 {
			flags["size"] = strconv.FormatInt(p.size, 10)
		}
		if *f.dup == "copy" {
			flags["dup"] = "copy"
		}
		if p.tdata != nil {
			flags["torrent-data"] = base64.StdEncoding.EncodeToString(p.tdata)
		} else if p.probed != nil && p.probed.Kind == "torrent" && !torrent.IsMagnet(u) {
			flags["as"] = "torrent"
		}
		if dir != "" {
			// A folder the user named or picked is a choice the command
			// layer learns from.
			flags["to"] = dir
		}
		r := a.dispatch(ctx, "add", []string{u}, flags)
		err := resultErr(r)
		if errors.Is(err, engine.ErrDuplicate) {
			// Same URL already known: resume that job instead.
			if v, ok := a.findByURL(ctx, u); ok {
				switch v.State {
				case state.StateDone:
					fmt.Fprintf(w, "%s already downloaded: %s (use --dup copy for another copy)\n", v.ID, v.FinalPath)
					continue
				case state.StatePaused:
					a.dispatch(ctx, "resume", []string{v.ID}, nil)
				}
				fmt.Fprintf(w, "resuming %s  %s (%s already on disk)\n", v.ID, v.Name, policy.HumanBytes(v.Downloaded))
				ids = append(ids, v.ID)
				continue
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", u, err)
		}
		job, _ := r.Data.(*state.Job)
		if job == nil {
			return fmt.Errorf("%s: %s", u, r.Message)
		}
		ids = append(ids, job.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	if a.remote() {
		return watchRemote(a, ids, *f.asJSON, w)
	}
	if *f.asJSON {
		return runJobsJSON(a, ids, w)
	}
	return runJobs(a, ids, w, ew)
}

// findByURL finds a job with the same (normalized) link.
func (a *app) findByURL(ctx context.Context, u string) (engine.JobView, bool) {
	nu, err := a.urls.CheckRawURL(u)
	if err != nil {
		return engine.JobView{}, false
	}
	if !a.remote() {
		return a.m.FindByURL(nu.String())
	}
	views, _ := a.dispatch(ctx, "list", nil, nil).Data.([]engine.JobView)
	for _, v := range views {
		if v.URL == nu.String() {
			return v, true
		}
	}
	return engine.JobView{}, false
}

// watchRemote shows the progress of jobs that run in the service. Ctrl+C
// stops watching only: the downloads continue in the service.
func watchRemote(a *app, ids []string, asJSON bool, w io.Writer) error {
	ctx, cancel := signalContext()
	defer cancel()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var mu sync.Mutex
	views := map[string]engine.JobView{}
	for _, id := range ids {
		if v, ok := a.dispatch(ctx, "status", []string{id}, nil).Data.(engine.JobView); ok {
			views[id] = v
		}
	}
	p := newProgress(w)
	if !asJSON {
		go a.cl.Events(ctx, func(ev engine.Event) {
			if !want[ev.Job.ID] {
				return
			}
			mu.Lock()
			views[ev.Job.ID] = ev.Job
			mu.Unlock()
			p.event(ev)
		})
	}
	done := make(chan command.Result, 1)
	go func() {
		done <- a.dispatch(ctx, "wait", ids, map[string]string{"timeout": "87600h"})
	}()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			if !asJSON {
				p.finish()
			}
			if ctx.Err() != nil {
				fmt.Fprintln(w, "\nStopped watching. The downloads continue in the rdl service (`rdl list`, `rdl wait`).")
				return exitError{code: 130}
			}
			vs, _ := r.Data.([]engine.JobView)
			if vs == nil {
				return errors.New(r.Message)
			}
			if asJSON {
				printJSON(w, vs)
				for _, v := range vs {
					if v.State != state.StateDone {
						return exitError{code: 1}
					}
				}
				return nil
			}
			return summaryExit(vs, w)
		case <-tick.C:
			if asJSON {
				continue
			}
			mu.Lock()
			var vs []engine.JobView
			for _, id := range ids {
				if v, ok := views[id]; ok {
					vs = append(vs, v)
				}
			}
			mu.Unlock()
			p.draw(vs)
		}
	}
}

func cmdRun(args []string, w, ew io.Writer) error {
	fs := newFlags("run")
	exit := fs.Bool("exit-when-done", false, "")
	if _, err := parseInterspersed(fs, args); err != nil {
		return errors.New("usage: rdl run [--exit-when-done]")
	}
	if cl, err := client.Find(config.StateDir()); err == nil {
		h, _ := cl.Health(context.Background())
		cl.Close()
		fmt.Fprintf(w, "The rdl service is already running (pid %d) and runs the queue.\nUse `rdl list`, `rdl wait` or `rdl get`; stop it with `rdl serve --stop`.\n", h.PID)
		return nil
	}
	a, err := openApp(true)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	p := newProgress(w)
	a.onEvent = p.event
	a.m.Start()
	fmt.Fprintln(w, "rdl is running the queue. Ctrl+C stops; everything resumes next time.")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	rescan := time.NewTicker(3 * time.Second)
	defer rescan.Stop()
	for {
		select {
		case <-ctx.Done():
			p.finish()
			fmt.Fprintln(w, "\nStopped. Partial downloads are kept; run `rdl run` to continue.")
			return nil
		case <-rescan.C:
			a.m.Rescan()
		case <-tick.C:
			views := a.m.List()
			p.draw(views)
			if *exit && allSettled(views) {
				p.finish()
				return summaryExit(views, w)
			}
		}
	}
}

func allSettled(vs []engine.JobView) bool {
	for _, v := range vs {
		if !v.State.Terminal() && v.State != state.StatePaused {
			return false
		}
	}
	return true
}

func runJobs(a *app, ids []string, w, ew io.Writer) error {
	ctx, cancel := signalContext()
	defer cancel()
	p := newProgress(w)
	a.onEvent = p.event
	a.m.Start()
	done := make(chan struct{})
	var views []engine.JobView
	var werr error
	go func() {
		views, werr = a.m.Wait(ctx, ids...)
		close(done)
	}()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			p.finish()
			if werr != nil {
				fmt.Fprintln(w, "\nStopped. Run the same command again to resume.")
				return exitError{code: 130}
			}
			return summaryExit(views, w)
		case <-tick.C:
			var vs []engine.JobView
			for _, id := range ids {
				if v, err := a.m.Get(id); err == nil {
					vs = append(vs, v)
				}
			}
			p.draw(vs)
		}
	}
}

func runJobsJSON(a *app, ids []string, w io.Writer) error {
	ctx, cancel := signalContext()
	defer cancel()
	a.m.Start()
	views, err := a.m.Wait(ctx, ids...)
	printJSON(w, views)
	if err != nil {
		return exitError{code: 130}
	}
	for _, v := range views {
		if v.State != state.StateDone {
			return exitError{code: 1}
		}
	}
	return nil
}

func summaryExit(views []engine.JobView, w io.Writer) error {
	failed := 0
	for _, v := range views {
		switch v.State {
		case state.StateDone:
			if v.Kind == "git" {
				fmt.Fprintf(w, "done    %s  %s  Git repository, %d files, commit %.12s\n", v.ID, v.FinalPath, v.FileCount, v.Commit)
				continue
			}
			check := "SHA-256 " + v.SHA256
			if v.Verified {
				check = "SHA-256 OK (matches expected)"
			}
			fmt.Fprintf(w, "done    %s  %s  %s  %s\n", v.ID, v.FinalPath, policy.HumanBytes(v.ExpectedSize), check)
		case state.StateFailed:
			failed++
			fmt.Fprintf(w, "FAILED  %s  %s  %s\n", v.ID, v.Name, v.Error)
		default:
			fmt.Fprintf(w, "%-7s %s  %s\n", v.State, v.ID, v.Name)
		}
	}
	if failed > 0 {
		return exitError{code: 1}
	}
	return nil
}

func cmdJobs(args []string, w io.Writer) error {
	fs := newFlags("list")
	asJSON := fs.Bool("json", false, "")
	if _, err := parseInterspersed(fs, args); err != nil {
		return err
	}
	a, err := openAny(false)
	if err != nil {
		return err
	}
	defer a.close()
	r := a.dispatch(context.Background(), "list", nil, nil)
	if err := resultErr(r); err != nil {
		return err
	}
	views, _ := r.Data.([]engine.JobView)
	if *asJSON {
		return printJSON(w, views)
	}
	if len(views) == 0 {
		fmt.Fprintln(w, "no jobs")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATE\tPROGRESS\tSIZE\tNAME\tFOLDER")
	for _, v := range views {
		prog := policy.HumanBytes(v.Downloaded)
		if p := v.Progress(); p >= 0 {
			prog = fmt.Sprintf("%.1f%%", p*100)
		}
		if v.State == state.StateDone {
			prog = "100%"
		}
		st := string(v.State)
		if v.Kind == "torrent" && v.State == state.StateRunning && v.TorrentState != "" {
			st += fmt.Sprintf(" (torrent: %s, %d peers)", v.TorrentState, v.Peers)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", v.ID, st, prog, policy.HumanBytes(v.ExpectedSize), v.Name, v.Dir)
	}
	return tw.Flush()
}

func cmdDispatch(name string, args []string, w io.Writer) error {
	fs := newFlags(name)
	asJSON := fs.Bool("json", false, "")
	in := fs.String("in", "", "")
	rmode := fs.String("resume-mode", "", "")
	sha := fs.String("sha256", "", "")
	delData := fs.Bool("delete-data", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if *delData && name != "cancel" {
		return errors.New("--delete-data works with cancel only")
	}
	mutating := name == "pause" || name == "resume" || name == "cancel" || name == "retry" || name == "relink" || name == "move"
	a, err := openAny(mutating)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	flags := map[string]string{}
	if *in != "" {
		flags["in"] = *in
	}
	if *rmode != "" {
		flags["resume-mode"] = *rmode
	}
	if *sha != "" {
		flags["sha256"] = *sha
	}
	if *delData {
		flags["delete-data"] = "yes"
	}
	res := a.dispatch(ctx, name, pos, flags)
	if *asJSON {
		printJSON(w, res)
	} else {
		printResult(w, name, res)
	}
	if !res.OK {
		return exitError{code: 1}
	}
	return nil
}

func printResult(w io.Writer, name string, res command.Result) {
	if !res.OK {
		fmt.Fprintln(w, "error:", res.Message)
		return
	}
	switch d := res.Data.(type) {
	case []policy.Entry:
		for _, e := range d {
			if e.IsDir {
				fmt.Fprintf(w, "[dir]  %s\n", e.Name)
			} else {
				fmt.Fprintf(w, "       %s  (%s)\n", e.Name, policy.HumanBytes(e.Size))
			}
		}
		if len(d) == 0 {
			fmt.Fprintln(w, "(empty)")
		}
	case engine.JobView:
		if name == "status" {
			printJSON(w, d)
		} else {
			fmt.Fprintln(w, res.Message)
		}
	default:
		fmt.Fprintln(w, res.Message)
	}
}

func cmdRemove(args []string, w io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: rdl remove <id>... (forgets finished/failed/cancelled jobs; files stay)")
	}
	a, err := openAny(true)
	if err != nil {
		return err
	}
	defer a.close()
	for _, id := range args {
		if err := resultErr(a.dispatch(context.Background(), "remove", []string{id}, nil)); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		fmt.Fprintln(w, "removed", id)
	}
	return nil
}

func cmdWait(args []string, w io.Writer) error {
	fs := newFlags("wait")
	timeout := fs.Duration("timeout", 30*time.Minute, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	// Waiting needs a runner: the service if it runs, else this process.
	a, err := openAny(true)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, cancel := signalContext()
	defer cancel()
	if a.remote() {
		r := a.dispatch(ctx, "wait", pos, map[string]string{"timeout": timeout.String()})
		views, ok := r.Data.([]engine.JobView)
		if !ok && !r.OK {
			return errors.New(r.Message)
		}
		fmt.Fprintln(w, command.Summarize(views))
		if !r.OK {
			return exitError{code: 1, msg: "timeout"}
		}
		return nil
	}
	a.m.Start()
	ctx, cancel2 := context.WithTimeout(ctx, *timeout)
	defer cancel2()
	views, err := a.m.Wait(ctx, pos...)
	fmt.Fprintln(w, command.Summarize(views))
	if err != nil {
		return exitError{code: 1, msg: "timeout"}
	}
	return nil
}

func cmdAudit(args []string, w io.Writer) error {
	fs := newFlags("audit")
	n := fs.Int("n", 50, "")
	if _, err := parseInterspersed(fs, args); err != nil {
		return err
	}
	a, err := state.OpenAudit(filepath.Join(config.StateDir(), "audit.log"), 0)
	if err != nil {
		return err
	}
	entries, err := a.Tail(*n)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tWHO\tVIA\tCOMMAND\tJOB\tRESULT\tURL / DEST")
	for _, e := range entries {
		target := e.URL
		if e.Dest != "" {
			target += " -> " + e.Dest
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", e.Time.Local().Format("2006-01-02 15:04:05"), e.Identity, e.Via, e.Command, e.JobID, e.Result, target)
	}
	return tw.Flush()
}

func cmdLimit(args []string, w io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: rdl limit <speed|off>   e.g. 5MB/s")
	}
	return cmdConfig([]string{"set", "speed_limit", args[0]}, w)
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// ---- progress display ----

type progress struct {
	mu       sync.Mutex
	w        io.Writer
	notices  []string
	lastLine int
}

func newProgress(w io.Writer) *progress { return &progress{w: w} }

func (p *progress) event(ev engine.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch ev.Type {
	case engine.EvNotice, engine.EvFailed:
		p.notices = append(p.notices, fmt.Sprintf("%s: %s", ev.Job.ID, ev.Message))
	case engine.EvState:
		if ev.Job.State == state.StateRetrying || ev.Job.State == state.StatePausedDisk || ev.Job.State == state.StatePausedNoDir {
			p.notices = append(p.notices, fmt.Sprintf("%s: %s", ev.Job.ID, ev.Message))
		}
	}
}

func (p *progress) draw(views []engine.JobView) {
	p.mu.Lock()
	notices := p.notices
	p.notices = nil
	p.mu.Unlock()
	for _, n := range notices {
		p.clear()
		fmt.Fprintln(p.w, n)
	}
	var parts []string
	sort.SliceStable(views, func(i, j int) bool {
		return views[i].State == state.StateRunning && views[j].State != state.StateRunning
	})
	for _, v := range views {
		if v.State.Terminal() {
			continue
		}
		s := fmt.Sprintf("%s %s", v.ID, truncate(v.Name, 28))
		if pr := v.Progress(); pr >= 0 {
			s += fmt.Sprintf(" %5.1f%%", pr*100)
		} else {
			s += " " + policy.HumanBytes(v.Downloaded)
		}
		switch v.State {
		case state.StateRunning:
			if v.CatchingUp > 0 {
				s += " verifying saved part " + policy.HumanBytes(v.CatchingUp) + "/" + policy.HumanBytes(v.Downloaded)
				break
			}
			s += " " + policy.HumanBytes(int64(v.Speed)) + "/s"
			if v.Kind == "torrent" {
				s += fmt.Sprintf(" %d peers", v.Peers)
				if v.TorrentState != "" && v.TorrentState != "downloading" {
					s += " (" + v.TorrentState + ")"
				}
			}
			if v.ETA > 0 {
				s += " ETA " + (time.Duration(v.ETA) * time.Second).Round(time.Second).String()
			}
		default:
			s += " [" + string(v.State) + "]"
		}
		parts = append(parts, s)
	}
	line := strings.Join(parts, " | ")
	if len(line) > 150 {
		line = line[:150]
	}
	p.clear()
	fmt.Fprint(p.w, line)
	p.lastLine = len(line)
}

func (p *progress) clear() {
	if p.lastLine > 0 {
		fmt.Fprint(p.w, "\r"+strings.Repeat(" ", p.lastLine)+"\r")
		p.lastLine = 0
	}
}

func (p *progress) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	for _, n := range p.notices {
		fmt.Fprintln(p.w, n)
	}
	p.notices = nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
