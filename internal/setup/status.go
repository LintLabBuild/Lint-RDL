package setup

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/netif"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
	"github.com/lintlabbuild/lint-rdl/internal/webui"
)

// Status is the data of "setup status": each feature's state. It never
// holds a secret, only whether one is set. Away from the PC it is
// stripped to yes/no values and counts (no paths, names or addresses).
type Status struct {
	AtPC          bool            `json:"at_pc"`
	RestartNeeded bool            `json:"restart_needed"`
	Web           WebStatus       `json:"web"`
	Telegram      TelegramStatus  `json:"telegram"`
	Torrent       TorrentStatus   `json:"torrent"`
	Network       NetworkStatus   `json:"network"`
	Folders       FolderStatus    `json:"folders"`
	Autostart     AutostartStatus `json:"autostart"`
	Browser       BrowserStatus   `json:"browser"`
	MCP           MCPStatus       `json:"mcp"`
}

// WebStatus: web UI and phone access.
type WebStatus struct {
	Enabled      bool     `json:"enabled"`
	PasswordSet  bool     `json:"password_set"`
	HostsCount   int      `json:"hosts_count"`
	Bind         string   `json:"bind,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	TailscaleCmd string   `json:"tailscale_cmd,omitempty"`
}

// TelegramStatus: the bot.
type TelegramStatus struct {
	Enabled     bool     `json:"enabled"`
	TokenSet    bool     `json:"token_set"`
	Running     bool     `json:"running"`
	PairedCount int      `json:"paired_count"`
	Paired      []Paired `json:"paired,omitempty"`
}

// Paired is one paired Telegram account.
type Paired struct {
	ID     string    `json:"id"`
	Role   string    `json:"role"`
	Name   string    `json:"name,omitempty"`
	Paired time.Time `json:"paired"`
}

// TorrentStatus: the torrent client (never its password).
type TorrentStatus struct {
	Enabled     bool   `json:"enabled"`
	Client      string `json:"client"`
	Name        string `json:"name,omitempty"`
	PasswordSet bool   `json:"password_set"`
	Connected   bool   `json:"connected"`
	Address     string `json:"address,omitempty"`
	User        string `json:"user,omitempty"`
	Error       string `json:"error,omitempty"`
}

// NetworkStatus: faster downloads.
type NetworkStatus struct {
	SegmentsPerFile int       `json:"segments_per_file"`
	Interfaces      string    `json:"interfaces"` // off | auto | list
	Names           []string  `json:"names,omitempty"`
	Adapters        []Adapter `json:"adapters,omitempty"`
}

// Adapter is one network adapter (as `rdl net list` shows it).
type Adapter struct {
	Name     string `json:"name"`
	Addr     string `json:"addr,omitempty"`
	Up       bool   `json:"up"`
	Internet bool   `json:"internet"`
	Tunnel   bool   `json:"tunnel"`
	Metered  bool   `json:"metered"`
	Used     bool   `json:"used"`
}

// FolderStatus: save folders and blocked folders.
type FolderStatus struct {
	RootsCount int      `json:"roots_count"`
	DenyCount  int      `json:"deny_count"`
	Roots      []string `json:"roots,omitempty"`
	Deny       []string `json:"deny,omitempty"`
}

// AutostartStatus: start at login.
type AutostartStatus struct {
	Known     bool   `json:"known"`
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	Command   string `json:"command"`
}

// BrowserStatus: the browser extension's native host registration.
type BrowserStatus struct {
	Known      bool     `json:"known"`
	Registered bool     `json:"registered"`
	Lines      []string `json:"lines,omitempty"`
	Command    string   `json:"command"`
}

// MCPStatus: the MCP config for AI agents.
type MCPStatus struct {
	Snippet   string `json:"snippet,omitempty"`
	ClaudeAdd string `json:"claude_add,omitempty"`
}

func (r *Runner) status(ctx context.Context, _ command.Command) command.Result {
	return r.statusFor(ctx, true)
}

// statusFor builds the status; remote callers get the stripped one.
func (r *Runner) statusFor(ctx context.Context, atPC bool) command.Result {
	cfg, err := r.load()
	if err != nil {
		return fail(err)
	}
	r.mu.Lock()
	tokenChanged := r.tokenChanged
	running := r.Running
	r.mu.Unlock()
	st := Status{AtPC: atPC}
	st.RestartNeeded = tokenChanged || (running != nil && running.Render() != cfg.Render())

	st.Web = WebStatus{Enabled: cfg.Web.Enabled, PasswordSet: webui.NewPasswords(r.ConfigDir).IsSet(), HostsCount: len(cfg.Web.Hosts),
		Bind: cfg.Web.Bind, Hosts: cfg.Web.Hosts, TailscaleCmd: "tailscale serve --bg --https=443 http://" + cfg.Web.Bind}

	_, tokOK, _ := telegram.LoadToken(r.ConfigDir)
	st.Telegram = TelegramStatus{Enabled: cfg.Telegram.Enabled, TokenSet: tokOK}
	if r.Pair != nil {
		st.Telegram.Running = r.Pair() != nil
	}
	if us, err := telegram.OpenStore(r.StateDir).List(); err == nil {
		st.Telegram.PairedCount = len(us)
		for _, u := range us {
			st.Telegram.Paired = append(st.Telegram.Paired, Paired{ID: strconv.FormatInt(u.ID, 10), Role: string(u.Role), Name: u.Name, Paired: u.Paired})
		}
	}

	st.Torrent = TorrentStatus{Enabled: cfg.TorrentEnabled(), Client: cfg.Torrent.Client}
	if st.Torrent.Enabled {
		st.Torrent.Name = torrent.DisplayName(cfg.Torrent.Client)
		st.Torrent.Address, st.Torrent.User = cfg.TorrentURL(), cfg.Torrent.User
		sec, err := torrent.LoadSecret(r.ConfigDir)
		st.Torrent.PasswordSet = err == nil && sec != ""
		c, err := torrent.New(torrent.Config{Kind: cfg.Torrent.Client, URL: cfg.TorrentURL(), User: cfg.Torrent.User, Secret: sec, AllowRemote: cfg.Torrent.AllowRemoteClient})
		if err == nil {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			err = c.Check(cctx)
			cancel()
		}
		st.Torrent.Connected = err == nil
		if err != nil {
			st.Torrent.Error = err.Error()
		}
	}

	st.Network = NetworkStatus{SegmentsPerFile: cfg.SegmentsPerFile, Interfaces: cfg.Interfaces, Names: cfg.InterfaceNames}
	list := r.NetList
	if list == nil {
		list = netif.List
	}
	if all, err := list(); err == nil {
		used := map[string]bool{}
		if cfg.Interfaces != "" && cfg.Interfaces != netif.ModeOff {
			picked, _ := netif.Select(all, cfg.Interfaces, cfg.InterfaceNames, cfg.Metered != "allow")
			for _, it := range picked {
				used[it.Name] = true
			}
		}
		for _, it := range all {
			if it.Loopback {
				continue
			}
			a := Adapter{Name: it.Name, Up: it.Up, Internet: it.DefaultRoute == netif.Yes, Tunnel: it.Tunnel, Metered: it.Metered == netif.Yes, Used: used[it.Name]}
			if ad := it.SourceAddr(); ad.IsValid() {
				a.Addr = ad.String()
			}
			st.Network.Adapters = append(st.Network.Adapters, a)
		}
	}

	st.Folders = FolderStatus{RootsCount: len(cfg.Roots), DenyCount: len(cfg.Deny), Roots: cfg.Roots, Deny: cfg.Deny}

	st.Autostart = AutostartStatus{Command: "rdl serve --install"}
	if r.Autostart != nil {
		st.Autostart.Known = true
		st.Autostart.Supported, st.Autostart.Installed = r.Autostart()
	}
	st.Browser = BrowserStatus{Command: "rdl browser install"}
	if r.Browser != nil {
		st.Browser.Known = true
		st.Browser.Lines = r.Browser()
		for _, l := range st.Browser.Lines {
			if f := strings.Fields(l); len(f) > 1 && f[1] == "installed" {
				st.Browser.Registered = true
			}
		}
	}
	if r.Exe != "" {
		st.MCP.Snippet, st.MCP.ClaudeAdd = MCPConfig(r.Exe)
	}

	if !atPC {
		st = strip(st)
	}
	return command.Result{OK: true, Message: "setup status", Data: st}
}

// strip keeps only yes/no values and counts: no folders, host names,
// addresses, account names or file paths leave the PC.
func strip(st Status) Status {
	st.Web.Bind, st.Web.Hosts, st.Web.TailscaleCmd = "", nil, ""
	st.Telegram.Paired = nil
	st.Torrent.Address, st.Torrent.User, st.Torrent.Error = "", "", ""
	st.Network.Names, st.Network.Adapters = nil, nil
	st.Folders.Roots, st.Folders.Deny = nil, nil
	st.Browser.Lines = nil
	st.MCP = MCPStatus{}
	return st
}
