package nativehost

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
)

// Service is the part of *client.Client the host uses.
type Service interface {
	command.Runner
	Health(ctx context.Context) (api.Health, error)
	Close()
}

// ErrNotRunning is returned when the service isn't running and could not
// be started.
var ErrNotRunning = errors.New("rdl isn't running: run `rdl serve --install` (or `rdl serve` in a terminal to see why it doesn't start)")

// Connector finds the running service and starts it when it isn't running.
type Connector struct {
	// Find returns the service or client.ErrNotRunning.
	Find func() (Service, error)
	// Start launches the service in the background (StartDetached).
	Start func() error
	// Wait is how long to wait for a started service (0 = 8 s).
	Wait time.Duration
	// Poll is the wait between checks (0 = 100 ms).
	Poll time.Duration

	mu  sync.Mutex
	cur Service
}

// Connect returns the service. A cached connection is checked first (the
// service may have restarted with a new token); if nothing answers, the
// service is started once and waited for.
func (c *Connector) Connect(ctx context.Context) (command.Runner, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur != nil {
		hctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := c.cur.Health(hctx)
		cancel()
		if err == nil {
			return c.cur, nil
		}
		c.cur.Close()
		c.cur = nil
	}
	s, err := c.Find()
	if err == nil {
		c.cur = s
		return s, nil
	}
	if !errors.Is(err, client.ErrNotRunning) {
		return nil, err
	}
	if c.Start == nil {
		return nil, ErrNotRunning
	}
	if err := c.Start(); err != nil {
		return nil, ErrNotRunning
	}
	wait, poll := c.Wait, c.Poll
	if wait <= 0 {
		wait = 8 * time.Second
	}
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
		if s, err := c.Find(); err == nil {
			c.cur = s
			return s, nil
		}
	}
	return nil, ErrNotRunning
}

// Close drops the cached connection.
func (c *Connector) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur != nil {
		c.cur.Close()
		c.cur = nil
	}
}

// ClientFinder finds the service in a state folder with internal/client.
func ClientFinder(stateDir string) func() (Service, error) {
	return func() (Service, error) {
		cl, err := client.Find(stateDir)
		if err != nil {
			return nil, err
		}
		return cl, nil
	}
}

// StartDetached starts exe with args as a background process that
// outlives the host: no shell, stdin/stdout/stderr on the null device (so
// nothing can write into the browser's pipe), its own session (Unix) or a
// detached process group outside the browser's job (Windows).
func StartDetached(exe string, args ...string) error {
	start := func(breakaway bool) error {
		cmd := exec.Command(exe, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		cmd.SysProcAttr = detachAttr(breakaway)
		if home, err := os.UserHomeDir(); err == nil {
			cmd.Dir = home
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	err := start(true)
	if err != nil && runtime.GOOS == "windows" {
		// The browser's job may not allow breaking away.
		err = start(false)
	}
	return err
}
