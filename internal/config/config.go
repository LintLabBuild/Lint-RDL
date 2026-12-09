// Package config loads and saves rdl's config file. Config can only be
// changed at the PC (CLI or by editing the file), never from chat, the web
// UI or MCP.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/favorites"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// Config mirrors config.yaml. See docs/CONFIG.md.
type Config struct {
	Roots           []string
	Deny            []string
	DefaultRoot     string
	DiskMinFreeGB   float64
	MaxParallelJobs int
	SegmentsPerFile int
	// SegmentHosts overrides segments_per_file per host (and subdomains).
	SegmentHosts map[string]int
	// MaxConnsPerHost caps connections to one host across all jobs.
	MaxConnsPerHost int
	// Interfaces: "off" (the OS routes), "auto" (every up adapter with a
	// default route), or the adapters in InterfaceNames.
	Interfaces      string
	InterfaceNames  []string
	Metered         string // avoid | allow
	MPTCP           bool
	SpeedLimit      string // "off" or e.g. "5MB/s"
	BrowseShowFiles bool
	BlockExtensions string // off | warn | block
	AllowPrivate    []string
	DomainAllowlist []string
	BlockedSites    []string
	FavoriteFolders bool // use folders pinned in Explorer / file manager as save folders
	GitHosts        []string
	GitFullHistory  bool
	ResumeMode      string // auto | ratchet | missing-only | restart
	Proxy           string
	AllowOverwrite  bool // reserved; never used by phase 1

	ChunkMB          int // fsync + journal every N MB
	StallSeconds     int // abort a request after N seconds without bytes
	LowSpeedBytes    int64
	LowSpeedSeconds  int
	MaxMkdirDepth    int
	RetryAfterCapSec int

	Web      WebConfig
	Telegram TelegramConfig
	Power    PowerConfig
	Torrent  TorrentConfig

	path string
}

// WebConfig is the web UI section (phase 2).
type WebConfig struct {
	Enabled bool
	Bind    string
	// Hosts are extra host names the web UI answers to (tunnel names such
	// as rdl.example.ts.net); the bind host, localhost and 127.0.0.1
	// always work.
	Hosts []string
}

// TelegramConfig is the Telegram section (task 06). The bot token lives in
// its own user-only file in the config folder (`rdl telegram setup`),
// never here.
type TelegramConfig struct {
	Enabled bool
	// AllowGroups lets paired users use the bot in group chats (default:
	// group chats are ignored).
	AllowGroups bool
	// NotifyOwnerAll sends paired owners a message when any job finishes
	// or fails, not only jobs they added from Telegram.
	NotifyOwnerAll bool
}

// TorrentConfig is the torrent section (task 08). rdl has no BitTorrent
// engine: it hands magnet links and .torrent files to the client named
// here. The client's password or RPC secret lives in its own user-only
// file in the config folder (`rdl torrent setup`), never here.
type TorrentConfig struct {
	Client string // none | qbittorrent | transmission | aria2
	URL    string // "" = the client's usual local address
	User   string
	// Remote lets Telegram, web, MCP and browser users add torrents
	// (default: only the owner at the PC's command line can).
	Remote bool
	// AllowRemoteClient allows a client address that is not on this PC.
	AllowRemoteClient bool
}

// PowerConfig is the power section (phase 2).
type PowerConfig struct {
	CountdownSeconds int
	AgentCanPower    bool
}

// Default returns the built-in defaults.
func Default() *Config {
	return &Config{
		DiskMinFreeGB:    10,
		MaxParallelJobs:  3,
		SegmentsPerFile:  1,
		MaxConnsPerHost:  4,
		Interfaces:       "off",
		Metered:          "avoid",
		SpeedLimit:       "off",
		BlockExtensions:  "warn",
		FavoriteFolders:  true,
		ResumeMode:       "auto",
		GitHosts:         []string{"github.com", "gitlab.com", "codeberg.org", "bitbucket.org", "git.sr.ht", "gitea.com"},
		ChunkMB:          8,
		StallSeconds:     120,
		LowSpeedBytes:    0,
		LowSpeedSeconds:  60,
		MaxMkdirDepth:    8,
		RetryAfterCapSec: 3600,
		Web:              WebConfig{Enabled: false, Bind: "127.0.0.1:8765"},
		Power:            PowerConfig{CountdownSeconds: 60},
		Torrent:          TorrentConfig{Client: "none"},
	}
}

// Path returns the file this config was loaded from (or will be saved to).
func (c *Config) Path() string { return c.path }

// ConfigDir is %APPDATA%\rdl on Windows, $XDG_CONFIG_HOME/rdl elsewhere.
// RDL_CONFIG_DIR overrides it.
func ConfigDir() string {
	if d := os.Getenv("RDL_CONFIG_DIR"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ".rdl-config"
	}
	return filepath.Join(d, "rdl")
}

// StateDir is %LOCALAPPDATA%\rdl on Windows, $XDG_STATE_HOME/rdl (or
// ~/.local/state/rdl) elsewhere. RDL_STATE_DIR overrides it.
func StateDir() string {
	if d := os.Getenv("RDL_STATE_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "rdl")
		}
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "rdl")
	}
	if h, err := os.UserHomeDir(); err == nil {
		if runtime.GOOS == "darwin" {
			return filepath.Join(h, "Library", "Application Support", "rdl", "state")
		}
		return filepath.Join(h, ".local", "state", "rdl")
	}
	return ".rdl-state"
}

// DefaultPath is ConfigDir()/config.yaml.
func DefaultPath() string { return filepath.Join(ConfigDir(), "config.yaml") }

// Load reads path. A missing file yields defaults (and remembers path).
func Load(path string) (*Config, error) {
	c := Default()
	c.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := c.parse(string(data)); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, c.Validate()
}

// Parse parses YAML text into a config bound to path (used by
// `rdl config set`, which edits the rendered text and re-validates it).
func Parse(src, path string) (*Config, error) {
	c := Default()
	c.path = path
	if err := c.parse(src); err != nil {
		return nil, err
	}
	return c, c.Validate()
}

func (c *Config) parse(src string) error {
	vals, err := parseYAML(src)
	if err != nil {
		return err
	}
	for key, v := range vals {
		if err := c.set(key, v); err != nil {
			return fmt.Errorf("line %d: %s: %w", v.line, key, err)
		}
	}
	return nil
}

func wantScalar(v *yamlValue) (string, error) {
	if v.isList || v.isMap {
		return "", errors.New("expected a single value")
	}
	return v.scalar, nil
}

func wantList(v *yamlValue) ([]string, error) {
	if v.isMap || (!v.isList && v.scalar != "") {
		return nil, errors.New("expected a list")
	}
	return append([]string{}, v.list...), nil
}

func wantMap(v *yamlValue) (map[string]string, error) {
	if v.isList || (!v.isMap && v.scalar != "") {
		return nil, errors.New("expected a section")
	}
	if v.m == nil {
		return map[string]string{}, nil
	}
	return v.m, nil
}

// parseInlineList reads "[a, b]" (a list inside a section).
func parseInlineList(s string, line int) ([]string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil, fmt.Errorf("line %d: expected a list like [a, b]", line)
	}
	return parseFlowList(s, line)
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "yes", "on":
		return true, nil
	case "false", "no", "off", "":
		return false, nil
	}
	return false, fmt.Errorf("expected true or false, got %q", s)
}

func (c *Config) set(key string, v *yamlValue) error {
	var err error
	scalarInt := func(dst *int) error {
		s, err := wantScalar(v)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		*dst = n
		return nil
	}
	switch key {
	case "roots":
		c.Roots, err = wantList(v)
	case "deny":
		c.Deny, err = wantList(v)
	case "allow_private":
		c.AllowPrivate, err = wantList(v)
	case "domain_allowlist":
		c.DomainAllowlist, err = wantList(v)
	case "blocked_sites":
		c.BlockedSites, err = wantList(v)
	case "git_hosts":
		c.GitHosts, err = wantList(v)
	case "favorite_folders":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.FavoriteFolders, err = parseBool(s)
		}
	case "git_full_history":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.GitFullHistory, err = parseBool(s)
		}
	case "default_root":
		c.DefaultRoot, err = wantScalar(v)
	case "speed_limit":
		c.SpeedLimit, err = wantScalar(v)
	case "resume_mode":
		c.ResumeMode, err = wantScalar(v)
	case "block_extensions":
		c.BlockExtensions, err = wantScalar(v)
	case "proxy":
		c.Proxy, err = wantScalar(v)
	case "disk_min_free_gb":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.DiskMinFreeGB, err = strconv.ParseFloat(s, 64)
		}
	case "max_parallel_jobs":
		err = scalarInt(&c.MaxParallelJobs)
	case "segments_per_file":
		err = scalarInt(&c.SegmentsPerFile)
	case "max_connections_per_host":
		err = scalarInt(&c.MaxConnsPerHost)
	case "segment_hosts":
		var m map[string]string
		if m, err = wantMap(v); err == nil {
			c.SegmentHosts = map[string]int{}
			for h, s := range m {
				n, e := strconv.Atoi(s)
				if e != nil {
					return fmt.Errorf("segment_hosts.%s: %v", h, e)
				}
				c.SegmentHosts[strings.ToLower(h)] = n
			}
		}
	case "interfaces":
		if v.isList {
			c.Interfaces, c.InterfaceNames = "list", append([]string{}, v.list...)
		} else {
			c.Interfaces, err = wantScalar(v)
			c.InterfaceNames = nil
		}
	case "metered":
		c.Metered, err = wantScalar(v)
	case "mptcp":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.MPTCP, err = parseBool(s)
		}
	case "chunk_mb":
		err = scalarInt(&c.ChunkMB)
	case "stall_seconds":
		err = scalarInt(&c.StallSeconds)
	case "low_speed_seconds":
		err = scalarInt(&c.LowSpeedSeconds)
	case "max_mkdir_depth":
		err = scalarInt(&c.MaxMkdirDepth)
	case "retry_after_cap_seconds":
		err = scalarInt(&c.RetryAfterCapSec)
	case "low_speed_bytes":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.LowSpeedBytes, err = ParseSize(s)
		}
	case "browse_show_files":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.BrowseShowFiles, err = parseBool(s)
		}
	case "allow_overwrite":
		var s string
		if s, err = wantScalar(v); err == nil {
			c.AllowOverwrite, err = parseBool(s)
		}
	case "web":
		var m map[string]string
		if m, err = wantMap(v); err == nil {
			for k, s := range m {
				switch k {
				case "enabled":
					c.Web.Enabled, err = parseBool(s)
				case "bind":
					c.Web.Bind = s
				case "hosts":
					c.Web.Hosts, err = parseInlineList(s, v.line)
					for i, h := range c.Web.Hosts {
						c.Web.Hosts[i] = strings.ToLower(h)
					}
				default:
					err = fmt.Errorf("unknown key web.%s", k)
				}
				if err != nil {
					return err
				}
			}
		}
	case "telegram":
		var m map[string]string
		if m, err = wantMap(v); err == nil {
			for k, s := range m {
				switch k {
				case "enabled":
					c.Telegram.Enabled, err = parseBool(s)
				case "allow_groups":
					c.Telegram.AllowGroups, err = parseBool(s)
				case "notify_owner_all":
					c.Telegram.NotifyOwnerAll, err = parseBool(s)
				default:
					err = fmt.Errorf("unknown key telegram.%s", k)
				}
				if err != nil {
					return err
				}
			}
		}
	case "torrent":
		var m map[string]string
		if m, err = wantMap(v); err == nil {
			for k, s := range m {
				switch k {
				case "client":
					c.Torrent.Client = strings.ToLower(s)
				case "url":
					c.Torrent.URL = s
				case "user":
					c.Torrent.User = s
				case "remote":
					c.Torrent.Remote, err = parseBool(s)
				case "allow_remote_client":
					c.Torrent.AllowRemoteClient, err = parseBool(s)
				default:
					err = fmt.Errorf("unknown key torrent.%s", k)
				}
				if err != nil {
					return err
				}
			}
		}
	case "power":
		var m map[string]string
		if m, err = wantMap(v); err == nil {
			for k, s := range m {
				switch k {
				case "countdown_seconds":
					c.Power.CountdownSeconds, err = strconv.Atoi(s)
				case "agent_can_power":
					c.Power.AgentCanPower, err = parseBool(s)
				default:
					err = fmt.Errorf("unknown key power.%s", k)
				}
				if err != nil {
					return err
				}
			}
		}
	default:
		return fmt.Errorf("unknown key")
	}
	return err
}

// Validate checks values and reports the first problem.
func (c *Config) Validate() error {
	switch c.BlockExtensions {
	case "off", "warn", "block":
	default:
		return fmt.Errorf("block_extensions must be off, warn or block")
	}
	switch c.ResumeMode {
	case "auto", "ratchet", "missing-only", "restart":
	default:
		return fmt.Errorf("resume_mode must be auto, ratchet, missing-only or restart")
	}
	if c.MaxParallelJobs < 1 || c.MaxParallelJobs > 32 {
		return fmt.Errorf("max_parallel_jobs must be 1..32")
	}
	if c.SegmentsPerFile < 1 || c.SegmentsPerFile > 16 {
		return fmt.Errorf("segments_per_file must be 1..16")
	}
	if c.MaxConnsPerHost < 1 || c.MaxConnsPerHost > 32 {
		return fmt.Errorf("max_connections_per_host must be 1..32")
	}
	for h, n := range c.SegmentHosts {
		if !validHostName(h) {
			return fmt.Errorf("segment_hosts: %q must be a plain host name like huggingface.co", h)
		}
		if n < 1 || n > 16 {
			return fmt.Errorf("segment_hosts.%s must be 1..16", h)
		}
	}
	switch c.Interfaces {
	case "off", "auto":
	case "list":
		if len(c.InterfaceNames) == 0 {
			return fmt.Errorf("interfaces: give adapter names (see `rdl net list`), auto, or off")
		}
		for _, n := range c.InterfaceNames {
			if strings.TrimSpace(n) == "" || len(n) > 128 || strings.ContainsAny(n, "\x00\r\n") {
				return fmt.Errorf("interfaces: %q is not an adapter name", n)
			}
		}
	default:
		return fmt.Errorf("interfaces must be off, auto or a list of adapter names")
	}
	switch c.Metered {
	case "avoid", "allow":
	default:
		return fmt.Errorf("metered must be avoid or allow")
	}
	if c.ChunkMB < 1 || c.ChunkMB > 1024 {
		return fmt.Errorf("chunk_mb must be 1..1024")
	}
	if c.DiskMinFreeGB < 0 {
		return fmt.Errorf("disk_min_free_gb must be >= 0")
	}
	if _, err := c.SpeedLimitBytes(); err != nil {
		return err
	}
	for _, a := range c.AllowPrivate {
		if _, err := policy.ParseAllowPrivate(a); err != nil {
			return fmt.Errorf("allow_private %q: %v", a, err)
		}
	}
	if c.Proxy != "" {
		u, err := url.Parse(c.Proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("proxy must be an http(s) URL")
		}
	}
	for _, r := range c.Roots {
		if !filepath.IsAbs(r) {
			return fmt.Errorf("root %q must be an absolute path", r)
		}
	}
	if _, _, err := net.SplitHostPort(c.Web.Bind); err != nil {
		return fmt.Errorf("web.bind must be host:port, e.g. 127.0.0.1:8765")
	}
	for _, h := range c.Web.Hosts {
		if !validHostName(h) {
			return fmt.Errorf("web.hosts: %q must be a plain host name like rdl.example.ts.net (no scheme, port or path)", h)
		}
	}
	switch c.Torrent.Client {
	case "", torrent.KindNone:
	case torrent.KindQBittorrent, torrent.KindTransmission, torrent.KindAria2:
		if _, err := torrent.CheckEndpoint(c.TorrentURL(), c.Torrent.AllowRemoteClient); err != nil {
			return fmt.Errorf("torrent.url: %v", err)
		}
	default:
		return fmt.Errorf("torrent.client must be none, qbittorrent, transmission or aria2")
	}
	if strings.ContainsAny(c.Torrent.User, "\r\n\x00") {
		return fmt.Errorf("torrent.user: invalid characters")
	}
	return nil
}

// TorrentEnabled reports whether a torrent client is configured.
func (c *Config) TorrentEnabled() bool {
	return c.Torrent.Client != "" && c.Torrent.Client != torrent.KindNone
}

// TorrentURL is the client address (the client's usual local address if
// torrent.url is empty).
func (c *Config) TorrentURL() string {
	if c.Torrent.URL != "" {
		return c.Torrent.URL
	}
	return torrent.DefaultURL(c.Torrent.Client)
}

func validHostName(h string) bool {
	if h == "" || len(h) > 253 || h != strings.ToLower(h) {
		return false
	}
	for _, r := range h {
		if !(r == '.' || r == '-' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return !strings.HasPrefix(h, ".") && !strings.HasPrefix(h, "-")
}

// SpeedLimitBytes returns the global speed cap in bytes/s (0 = off).
func (c *Config) SpeedLimitBytes() (int64, error) {
	s := strings.TrimSpace(strings.ToLower(c.SpeedLimit))
	if s == "" || s == "off" || s == "0" {
		return 0, nil
	}
	s = strings.TrimSuffix(s, "/s")
	n, err := ParseSize(s)
	if err != nil {
		return 0, fmt.Errorf("speed_limit: %w", err)
	}
	return n, nil
}

// ParseSize parses "5MB", "512k", "1.5GB", "1000" into bytes (binary units).
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	s = strings.TrimSuffix(s, "IB")
	s = strings.TrimSuffix(s, "B")
	mult := float64(1)
	if s != "" {
		switch s[len(s)-1] {
		case 'K':
			mult = 1 << 10
		case 'M':
			mult = 1 << 20
		case 'G':
			mult = 1 << 30
		case 'T':
			mult = 1 << 40
		}
		if mult != 1 {
			s = s[:len(s)-1]
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return int64(f * mult), nil
}

// PathPolicy builds the path policy from this config.
func (c *Config) PathPolicy() *policy.PathPolicy {
	roots := append([]string{}, c.Roots...)
	if c.DefaultRoot != "" {
		// Put the default root first.
		out := []string{c.DefaultRoot}
		for _, r := range roots {
			if !strings.EqualFold(filepath.Clean(r), filepath.Clean(c.DefaultRoot)) {
				out = append(out, r)
			}
		}
		roots = out
	}
	p := &policy.PathPolicy{
		Roots:     roots,
		Deny:      c.Deny,
		Forbidden: policy.DefaultForbidden(ConfigDir(), StateDir(), filepath.Dir(c.path)),
		MaxDepth:  c.MaxMkdirDepth,
	}
	if c.FavoriteFolders {
		p.Favorites = favorites.List
	}
	return p
}

// URLPolicy builds the URL policy from this config.
func (c *Config) URLPolicy() (*policy.URLPolicy, error) {
	p := &policy.URLPolicy{DomainAllowlist: c.DomainAllowlist, BlockedSites: c.BlockedSites}
	for _, a := range c.AllowPrivate {
		pr, err := policy.ParseAllowPrivate(a)
		if err != nil {
			return nil, err
		}
		p.AllowPrivate = append(p.AllowPrivate, pr)
	}
	if c.Proxy != "" {
		u, err := url.Parse(c.Proxy)
		if err != nil {
			return nil, err
		}
		p.Proxy = u
	}
	return p, nil
}

// AllowPrivatePrefixes parses AllowPrivate.
func (c *Config) AllowPrivatePrefixes() []netip.Prefix {
	var out []netip.Prefix
	for _, a := range c.AllowPrivate {
		if p, err := policy.ParseAllowPrivate(a); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// StallTimeout returns the stall timeout.
func (c *Config) StallTimeout() time.Duration { return time.Duration(c.StallSeconds) * time.Second }

// Save writes the config atomically to its path.
func (c *Config) Save() error {
	if c.path == "" {
		c.path = DefaultPath()
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	return state.WriteFileAtomic(c.path, []byte(c.Render()), 0o600)
}

// Render returns the config as YAML text.
func (c *Config) Render() string {
	var b strings.Builder
	list := func(key string, items []string, comment string) {
		if comment != "" {
			b.WriteString("# " + comment + "\n")
		}
		if len(items) == 0 {
			b.WriteString(key + ": []\n")
			return
		}
		b.WriteString(key + ":\n")
		for _, it := range items {
			b.WriteString("  - " + quoteYAML(it) + "\n")
		}
	}
	kv := func(key, val string) { b.WriteString(key + ": " + val + "\n") }
	b.WriteString("# rdl config. Edit at the PC only; remote interfaces can't change it.\n")
	list("roots", c.Roots, "Folders downloads may be saved in. The first (or default_root) is the default.")
	list("deny", c.Deny, "Folders that are forbidden even inside a root.")
	kv("default_root", quoteYAML(c.DefaultRoot))
	kv("disk_min_free_gb", strconv.FormatFloat(c.DiskMinFreeGB, 'f', -1, 64))
	kv("max_parallel_jobs", strconv.Itoa(c.MaxParallelJobs))
	kv("segments_per_file", strconv.Itoa(c.SegmentsPerFile))
	kv("max_connections_per_host", strconv.Itoa(c.MaxConnsPerHost))
	b.WriteString("# Connections per download for these hosts (and their subdomains), e.g. huggingface.co: 4\n")
	b.WriteString("segment_hosts:\n")
	segHosts := make([]string, 0, len(c.SegmentHosts))
	for h := range c.SegmentHosts {
		segHosts = append(segHosts, h)
	}
	sort.Strings(segHosts)
	for _, h := range segHosts {
		b.WriteString("  " + h + ": " + strconv.Itoa(c.SegmentHosts[h]) + "\n")
	}
	b.WriteString("# Network adapters for segmented downloads: off (as the OS routes) | auto | [Wi-Fi, Ethernet] (see `rdl net list`)\n")
	if c.Interfaces == "list" {
		names := make([]string, len(c.InterfaceNames))
		for i, n := range c.InterfaceNames {
			names[i] = quoteYAML(n)
		}
		kv("interfaces", "["+strings.Join(names, ", ")+"]")
	} else {
		kv("interfaces", quoteYAML(c.Interfaces))
	}
	kv("metered", quoteYAML(c.Metered)+"  # avoid = auto skips likely metered adapters (phone tethering, mobile broadband)")
	kv("mptcp", strconv.FormatBool(c.MPTCP)+"  # Linux Multipath TCP; only helps if the server supports it")
	kv("speed_limit", quoteYAML(c.SpeedLimit))
	kv("browse_show_files", strconv.FormatBool(c.BrowseShowFiles))
	kv("block_extensions", quoteYAML(c.BlockExtensions))
	b.WriteString("# When a server can't resume: auto | ratchet (keep + verify the saved part) | missing-only (never re-download; stop) | restart (all or nothing)\n")
	kv("resume_mode", quoteYAML(c.ResumeMode))
	list("allow_private", c.AllowPrivate, "Private addresses allowed as download sources. Only editable at the PC.")
	list("domain_allowlist", c.DomainAllowlist, "Empty = any public domain.")
	list("blocked_sites", c.BlockedSites, "Extra sites to refuse. Streaming sites (YouTube, Netflix, Spotify...) are always refused.")
	kv("favorite_folders", strconv.FormatBool(c.FavoriteFolders)+"  # offer folders pinned in Explorer Quick access / file manager bookmarks")
	list("git_hosts", c.GitHosts, "Hosts whose repository links are cloned with Git (if Git is installed).")
	kv("git_full_history", strconv.FormatBool(c.GitFullHistory)+"  # false = shallow clone (latest commit only)")
	kv("proxy", quoteYAML(c.Proxy))
	kv("chunk_mb", strconv.Itoa(c.ChunkMB))
	kv("stall_seconds", strconv.Itoa(c.StallSeconds))
	kv("low_speed_bytes", strconv.FormatInt(c.LowSpeedBytes, 10))
	kv("low_speed_seconds", strconv.Itoa(c.LowSpeedSeconds))
	kv("max_mkdir_depth", strconv.Itoa(c.MaxMkdirDepth))
	kv("retry_after_cap_seconds", strconv.Itoa(c.RetryAfterCapSec))
	b.WriteString("web:\n")
	b.WriteString("  enabled: " + strconv.FormatBool(c.Web.Enabled) + "\n")
	b.WriteString("  bind: " + quoteYAML(c.Web.Bind) + "\n")
	hosts := make([]string, len(c.Web.Hosts))
	for i, h := range c.Web.Hosts {
		hosts[i] = quoteYAML(h)
	}
	b.WriteString("  hosts: [" + strings.Join(hosts, ", ") + "]  # tunnel host names, e.g. [rdl.example.ts.net]\n")
	b.WriteString("telegram:\n")
	b.WriteString("  enabled: " + strconv.FormatBool(c.Telegram.Enabled) + "  # bot token: `rdl telegram setup` (kept in its own file, never here)\n")
	b.WriteString("  allow_groups: " + strconv.FormatBool(c.Telegram.AllowGroups) + "  # false = group chats are ignored\n")
	b.WriteString("  notify_owner_all: " + strconv.FormatBool(c.Telegram.NotifyOwnerAll) + "  # true = owners hear about every finished job\n")
	b.WriteString("# Torrents go to your own client (see docs/TORRENTS.md); off by default. Password: `rdl torrent setup` (own file, never here)\n")
	b.WriteString("torrent:\n")
	tc := c.Torrent.Client
	if tc == "" {
		tc = "none"
	}
	b.WriteString("  client: " + quoteYAML(tc) + "  # none | qbittorrent | transmission | aria2\n")
	b.WriteString("  url: " + quoteYAML(c.Torrent.URL) + "  # empty = the client's usual address on 127.0.0.1\n")
	b.WriteString("  user: " + quoteYAML(c.Torrent.User) + "\n")
	b.WriteString("  remote: " + strconv.FormatBool(c.Torrent.Remote) + "  # true = Telegram, web, MCP and browser users may add torrents too\n")
	b.WriteString("  allow_remote_client: " + strconv.FormatBool(c.Torrent.AllowRemoteClient) + "  # true = the client may be on another computer\n")
	b.WriteString("power:\n")
	b.WriteString("  countdown_seconds: " + strconv.Itoa(c.Power.CountdownSeconds) + "\n")
	b.WriteString("  agent_can_power: " + strconv.FormatBool(c.Power.AgentCanPower) + "\n")
	return b.String()
}
