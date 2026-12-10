// Package client talks to a running background service (`rdl serve`)
// over its local socket. The CLI and `rdl mcp` use it when a service runs,
// so downloads continue after they exit.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
)

// ErrNotRunning means no service answers in the state folder.
var ErrNotRunning = errors.New("the rdl service is not running")

// Client is a connection to the service. It is safe for concurrent use.
type Client struct {
	token string
	hc    *http.Client
	// As, if set and not the owner, is sent as a downgrade
	// (X-Rdl-Identity / X-Rdl-Role) on every request whose command has no
	// identity of its own.
	As command.Identity
}

// New returns a client for the socket and token in dir without checking
// that the service answers.
func New(dir string) (*Client, error) {
	b, err := os.ReadFile(filepath.Join(dir, api.TokenName))
	if err != nil {
		return nil, ErrNotRunning
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return nil, ErrNotRunning
	}
	sock := filepath.Join(dir, api.SocketName)
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
		// Never use a proxy for the local socket.
		Proxy: nil,
	}
	return &Client{token: tok, hc: &http.Client{Transport: tr}}, nil
}

// Find returns a client if a service answers in dir, else ErrNotRunning.
func Find(dir string) (*Client, error) {
	c, err := New(dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.Health(ctx); err != nil {
		c.Close()
		var ae *APIError
		if errors.As(err, &ae) {
			return nil, err // it answers, but refuses us: say why
		}
		return nil, ErrNotRunning
	}
	return c, nil
}

// Close drops idle connections.
func (c *Client) Close() { c.hc.CloseIdleConnections() }

// APIError is a non-200 answer.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("rdl service: %s (HTTP %d)", e.Message, e.Status)
}

func (c *Client) do(ctx context.Context, method, path string, body any, as command.Identity) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://rdl"+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if as.Role == "" {
		as = c.As
	}
	if as.Role != "" && as.Role != command.RoleOwner {
		req.Header.Set(api.HeaderIdentity, as.ID)
		req.Header.Set(api.HeaderRole, string(as.Role))
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		var m struct {
			Message string `json:"message"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&m)
		if m.Message == "" {
			m.Message = resp.Status
		}
		return nil, &APIError{Status: resp.StatusCode, Message: m.Message}
	}
	return resp, nil
}

// Dispatch runs a command in the service. The command's Identity, if it
// is not the owner, is sent as a downgrade; the service decides the real
// identity from the token. Data has the same Go types as an in-process
// Dispatcher returns. Transport errors become a failed Result.
func (c *Client) Dispatch(ctx context.Context, cmd command.Command) command.Result {
	resp, err := c.do(ctx, http.MethodPost, "/v1/command", api.CommandRequest{Name: cmd.Name, Args: cmd.Args, Flags: cmd.Flags}, cmd.Identity)
	if err != nil {
		if ctx.Err() != nil {
			return command.Result{Message: ctx.Err().Error()}
		}
		return command.Result{Message: err.Error()}
	}
	defer resp.Body.Close()
	var w command.WireResult
	if err := json.NewDecoder(resp.Body).Decode(&w); err != nil {
		return command.Result{Message: "rdl service: bad answer: " + err.Error()}
	}
	r, err := w.Decode(strings.ToLower(strings.TrimSpace(cmd.Name)), cmd.Args)
	if err != nil {
		return command.Result{Message: err.Error()}
	}
	return r
}

// Health asks the service how it is.
func (c *Client) Health(ctx context.Context) (api.Health, error) {
	var h api.Health
	resp, err := c.do(ctx, http.MethodGet, "/v1/health", nil, command.Identity{})
	if err != nil {
		return h, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(resp.Body).Decode(&h)
	return h, err
}

// Stop asks the service to stop (owner only).
func (c *Client) Stop(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodPost, "/v1/stop", nil, command.Identity{})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Events streams job events to fn until ctx ends or the stream breaks.
// It returns nil when ctx ended.
func (c *Client) Events(ctx context.Context, fn func(engine.Event)) error {
	return c.EventsAs(ctx, command.Identity{}, fn)
}

// EventsAs is Events as another identity: the stream carries only the
// events that identity may see (a browser sees its own jobs).
func (c *Client) EventsAs(ctx context.Context, as command.Identity, fn func(engine.Event)) error {
	resp, err := c.do(ctx, http.MethodGet, "/v1/events", nil, as)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case line == "":
			if data.Len() > 0 {
				var ev engine.Event
				if json.Unmarshal([]byte(data.String()), &ev) == nil {
					fn(ev)
				}
				data.Reset()
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("rdl service closed the event stream")
}

// WebLink asks the service for a one-time web UI login link (owner only).
// host, if set, is a tunnel host name from web.hosts to put in the link.
func (c *Client) WebLink(ctx context.Context, host string) (string, error) {
	resp, err := c.do(ctx, http.MethodPost, "/v1/web/link", map[string]string{"host": host}, command.Identity{})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var m struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&m); err != nil {
		return "", err
	}
	if m.URL == "" {
		return "", errors.New("rdl service: empty login link")
	}
	return m.URL, nil
}

// Pair asks the service for a one-time pairing code for a chat adapter
// (owner only).
func (c *Client) Pair(ctx context.Context, via string, role command.Role) (api.PairResponse, error) {
	var pr api.PairResponse
	resp, err := c.do(ctx, http.MethodPost, "/v1/pair", api.PairRequest{Via: via, Role: role}, command.Identity{})
	if err != nil {
		return pr, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&pr); err != nil {
		return pr, err
	}
	if pr.Code == "" {
		return pr, errors.New("rdl service: empty pairing code")
	}
	return pr, nil
}
