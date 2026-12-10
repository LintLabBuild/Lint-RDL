package torrent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/winsec"
)

// Client kinds (config torrent.client).
const (
	KindNone         = "none"
	KindQBittorrent  = "qbittorrent"
	KindTransmission = "transmission"
	KindAria2        = "aria2"
)

// Kinds lists the supported clients.
var Kinds = []string{KindQBittorrent, KindTransmission, KindAria2}

// DefaultURL is each client's usual local address.
func DefaultURL(kind string) string {
	switch kind {
	case KindQBittorrent:
		return "http://127.0.0.1:8080"
	case KindTransmission:
		return "http://127.0.0.1:9091/transmission/rpc"
	case KindAria2:
		return "http://127.0.0.1:6800/jsonrpc"
	}
	return ""
}

// DisplayName is the client's name for messages.
func DisplayName(kind string) string {
	switch kind {
	case KindQBittorrent:
		return "qBittorrent"
	case KindTransmission:
		return "Transmission"
	case KindAria2:
		return "aria2"
	}
	return kind
}

// Torrent states reported by every adapter.
const (
	StateMetadata    = "metadata"    // magnet: waiting for the file list from peers
	StateChecking    = "checking"    // the client checks data on disk
	StateQueued      = "queued"      // in the client's queue
	StateDownloading = "downloading" // receiving data
	StateStalled     = "stalled"     // downloading, but no peer sends data
	StatePaused      = "paused"      // stopped in the client
	StateSeeding     = "seeding"     // complete and uploading (the client's business)
	StateComplete    = "complete"    // complete, not uploading
	StateError       = "error"       // the client reports an error
)

// Progress is what the client reports about one torrent.
type Progress struct {
	Name     string  `json:"name"`
	Done     int64   `json:"done"`  // bytes the client has (of the selected files)
	Total    int64   `json:"total"` // bytes wanted; 0 while the metadata is missing
	State    string  `json:"state"`
	Complete bool    `json:"complete"`
	Peers    int     `json:"peers"`
	Ratio    float64 `json:"ratio"`
	Speed    int64   `json:"speed"` // download bytes/s
	Files    int     `json:"files"`
	Error    string  `json:"error,omitempty"`
}

// Source is what to add: a magnet link or the bytes of a .torrent file.
type Source struct {
	Magnet  string
	Torrent []byte
}

// Hash returns the source's v1 info-hash.
func (s Source) Hash() (string, error) {
	if s.Magnet != "" {
		m, err := ParseMagnet(s.Magnet)
		if err != nil {
			return "", err
		}
		return m.InfoHash, nil
	}
	m, err := ParseTorrent(s.Torrent)
	if err != nil {
		return "", err
	}
	return m.InfoHash, nil
}

// Client is the user's own torrent client, reached through its official
// Web/RPC API. Torrents are named by their v1 info-hash (lower-case hex).
type Client interface {
	// Name is the client's display name.
	Name() string
	// Check signs in and makes one harmless call (used by `rdl torrent setup`).
	Check(ctx context.Context) error
	// Add hands the torrent to the client, saving into saveDir, and
	// returns its info-hash.
	Add(ctx context.Context, src Source, saveDir string) (string, error)
	// Status reports progress; ErrNotFound if the client doesn't have it.
	Status(ctx context.Context, hash string) (*Progress, error)
	// Files lists the torrent's files (empty while the metadata is missing).
	Files(ctx context.Context, hash string) ([]File, error)
	Pause(ctx context.Context, hash string) error
	Resume(ctx context.Context, hash string) error
	// Remove takes the torrent out of the client. Downloaded data is kept
	// unless deleteData is true.
	Remove(ctx context.Context, hash string, deleteData bool) error
}

// Errors from adapters.
var (
	// ErrAuth: the client refused the user name, password or secret.
	ErrAuth = errors.New("the torrent client refused the user name or password (run `rdl torrent setup` again)")
	// ErrNotFound: the client doesn't have this torrent (removed there?).
	ErrNotFound = errors.New("the torrent client doesn't have this torrent (removed there?)")
	// ErrEndpoint: the configured client address is not allowed.
	ErrEndpoint = errors.New("torrent client address not allowed")
)

// Config says which client to use and how to reach it.
type Config struct {
	Kind string
	URL  string // "" = DefaultURL(Kind)
	User string
	// Secret is the password (qBittorrent, Transmission) or RPC secret
	// (aria2). It is never logged.
	Secret string
	// AllowRemote allows a client that is not on this PC (loopback).
	AllowRemote bool
	// Timeout per request (default 20 s).
	Timeout time.Duration
}

// CheckEndpoint checks a client address: http or https, no user info,
// and (unless allowRemote) a loopback host: 127.0.0.0/8, ::1 or localhost.
func CheckEndpoint(raw string, allowRemote bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEndpoint, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: must start with http:// or https://", ErrEndpoint)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: no user name or password in the address (rdl torrent setup asks for them)", ErrEndpoint)
	}
	if u.Host == "" || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: must be like http://127.0.0.1:8080", ErrEndpoint)
	}
	if !allowRemote && !loopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("%w: %s is not on this PC; rdl only talks to a client on 127.0.0.1 unless torrent.allow_remote_client is true", ErrEndpoint, u.Hostname())
	}
	return u, nil
}

func loopbackHost(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}

// New builds the adapter for c.Kind.
func New(c Config) (Client, error) {
	if c.URL == "" {
		c.URL = DefaultURL(c.Kind)
	}
	base, err := CheckEndpoint(c.URL, c.AllowRemote)
	if err != nil {
		return nil, err
	}
	hc := newHTTPClient(c)
	var cl Client
	switch c.Kind {
	case KindQBittorrent:
		cl = newQBittorrent(base, c, hc)
	case KindTransmission:
		cl = &transmission{base: base, cfg: c, hc: hc}
	case KindAria2:
		cl = &aria2{base: base, cfg: c, hc: hc}
	default:
		return nil, fmt.Errorf("unknown torrent client %q (use %s)", c.Kind, strings.Join(Kinds, ", "))
	}
	return &redacting{c: cl, secret: c.Secret}, nil
}

// newHTTPClient talks only to the configured endpoint: no proxy, no
// redirects followed, and (unless remote clients are allowed) every
// connection must really go to a loopback address, whatever a name
// resolves to.
func newHTTPClient(c Config) *http.Client {
	to := c.Timeout
	if to <= 0 {
		to = 20 * time.Second
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !c.AllowRemote {
		d.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !ip.Unmap().IsLoopback() {
				return fmt.Errorf("%w: %s is not a loopback address", ErrEndpoint, host)
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: to,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         d.DialContext,
			MaxIdleConns:        4,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// readBody reads at most n bytes of a response.
func readBody(r io.Reader, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, n+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > n {
		return nil, fmt.Errorf("answer from the torrent client is larger than %d MB", n>>20)
	}
	return b, nil
}

const maxAnswer = 16 << 20

// redacting removes the secret from every error text, in case a client
// or a library echoes it back.
type redacting struct {
	c      Client
	secret string
}

func (r *redacting) clean(err error) error {
	if err == nil || r.secret == "" || !strings.Contains(err.Error(), r.secret) {
		return err
	}
	return redactedErr{msg: strings.ReplaceAll(err.Error(), r.secret, "***"), base: err}
}

type redactedErr struct {
	msg  string
	base error
}

func (e redactedErr) Error() string { return e.msg }
func (e redactedErr) Is(target error) bool {
	return errors.Is(e.base, target)
}

func (r *redacting) Name() string { return r.c.Name() }
func (r *redacting) Check(ctx context.Context) error {
	return r.clean(r.c.Check(ctx))
}
func (r *redacting) Add(ctx context.Context, src Source, dir string) (string, error) {
	h, err := r.c.Add(ctx, src, dir)
	return h, r.clean(err)
}
func (r *redacting) Status(ctx context.Context, h string) (*Progress, error) {
	p, err := r.c.Status(ctx, h)
	return p, r.clean(err)
}
func (r *redacting) Files(ctx context.Context, h string) ([]File, error) {
	f, err := r.c.Files(ctx, h)
	return f, r.clean(err)
}
func (r *redacting) Pause(ctx context.Context, h string) error {
	return r.clean(r.c.Pause(ctx, h))
}
func (r *redacting) Resume(ctx context.Context, h string) error {
	return r.clean(r.c.Resume(ctx, h))
}
func (r *redacting) Remove(ctx context.Context, h string, del bool) error {
	return r.clean(r.c.Remove(ctx, h, del))
}

// SecretFile is the password/secret file's name in the config folder.
const SecretFile = "torrent-secret"

// SecretPath is the secret file in dir (the config folder).
func SecretPath(dir string) string { return filepath.Join(dir, SecretFile) }

// SaveSecret stores the client's password or RPC secret in a user-only
// (0600) file in dir, never in config.yaml. On Windows it is also
// encrypted for the current user with DPAPI. (Linux/macOS: the 0600 file
// in the config folder; no Secret Service or Keychain yet, see
// docs/TORRENTS.md.)
func SaveSecret(dir, secret string) error {
	if strings.ContainsAny(secret, "\r\n\x00") {
		return errors.New("the password can't contain line breaks")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sealed, err := winsec.Seal(secret)
	if err != nil {
		return err
	}
	return state.WriteFileAtomic(SecretPath(dir), []byte(sealed+"\n"), 0o600)
}

// LoadSecret reads the stored secret ("" if none).
func LoadSecret(dir string) (string, error) {
	b, err := os.ReadFile(SecretPath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	secret, err := winsec.Open(strings.TrimRight(string(b), "\r\n"))
	if err != nil {
		return "", fmt.Errorf("%v; run `rdl torrent setup` again", err)
	}
	return secret, nil
}

// DeleteSecret removes the stored secret (no error if there is none).
func DeleteSecret(dir string) error {
	err := os.Remove(SecretPath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// clientErr is a non-2xx answer.
func clientErr(name string, resp *http.Response) error {
	return fmt.Errorf("%s answered %d %s", name, resp.StatusCode, http.StatusText(resp.StatusCode))
}
