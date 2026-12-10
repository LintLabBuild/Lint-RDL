package nativehost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/lintlabbuild/lint-rdl/internal/command"
)

// Request is one message from the extension.
type Request struct {
	ID      int64             `json:"id"`
	Browser string            `json:"browser,omitempty"` // chrome, edge, brave, chromium, firefox...
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Flags   map[string]string `json:"flags,omitempty"`
}

// Response answers one Request (same ID).
type Response struct {
	ID      int64  `json:"id"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// rule is what the extension may send for one command.
type rule struct {
	maxArgs, minArgs int
	flags            []string
}

// allowed is the whole command set the extension can use. Everything else
// (power, parent, move, relink, verify, disk...) is refused here,
// before the service sees it; the service also applies the user role.
var allowed = map[string]rule{
	"probe":    {1, 1, nil},
	"suggest":  {2, 1, []string{"kind"}},
	"children": {1, 1, nil},
	"folders":  {0, 0, nil},
	"ls":       {1, 0, nil},
	"add":      {1, 1, []string{"to", "name", "sha256", "reason", "kind", "size"}},
	"list":     {0, 0, nil},
	"status":   {1, 1, nil},
	"pause":    {1, 1, nil},
	"resume":   {1, 1, nil},
	"cancel":   {1, 1, nil},
	"retry":    {1, 1, nil},
	// remove only forgets one of the browser's own finished, failed or
	// cancelled jobs (the saved file is never touched): it is how the
	// popup clears its history.
	"remove": {1, 1, nil},
	"why":    {1, 1, nil},
	"mkdir":  {1, 1, []string{"in"}},
}

// Allowed reports whether the extension may send cmd.
func Allowed(cmd string) bool { _, ok := allowed[cmd]; return ok }

// Browsers are the names accepted in Request.Browser.
var Browsers = map[string]bool{"chrome": true, "chromium": true, "edge": true, "brave": true, "firefox": true, "opera": true, "vivaldi": true}

const maxArg = 8 << 10

// Validate checks a request's shape against the allowlist.
func Validate(r Request) error {
	ru, ok := allowed[r.Cmd]
	if !ok {
		return fmt.Errorf("%q is not available from the browser", r.Cmd)
	}
	if len(r.Args) < ru.minArgs || len(r.Args) > ru.maxArgs {
		return fmt.Errorf("%s: wrong number of arguments", r.Cmd)
	}
	for _, a := range r.Args {
		if len(a) > maxArg || strings.ContainsRune(a, 0) {
			return fmt.Errorf("%s: bad argument", r.Cmd)
		}
	}
	for k, v := range r.Flags {
		ok := false
		for _, f := range ru.flags {
			ok = ok || f == k
		}
		if !ok {
			return fmt.Errorf("%s: flag %q is not allowed", r.Cmd, k)
		}
		if len(v) > maxArg || strings.ContainsRune(v, 0) {
			return fmt.Errorf("%s: bad flag %q", r.Cmd, k)
		}
	}
	if r.Browser != "" && !Browsers[r.Browser] {
		return fmt.Errorf("unknown browser %q", r.Browser)
	}
	return nil
}

// Host serves one browser connection.
type Host struct {
	// Connect returns a runner for the service (starting it if needed).
	Connect func(ctx context.Context) (command.Runner, error)
	// Browser is the default browser name (from how the browser started
	// the host); a request may name another from Browsers.
	Browser string
	// Logf, if set, gets one line per request: command name and result,
	// never arguments (they can hold signed links). The caller redacts.
	Logf func(format string, args ...any)
	// MaxInFlight bounds concurrent requests (0 = 4).
	MaxInFlight int
}

// Identity is who the host acts as: browser:<name>, role user.
func Identity(browser string) command.Identity {
	if !Browsers[browser] {
		browser = "chrome"
	}
	return command.Identity{ID: "browser:" + browser, Via: "browser", Role: command.RoleUser}
}

func (h *Host) logf(format string, args ...any) {
	if h.Logf != nil {
		h.Logf(format, args...)
	}
}

// Serve reads requests until r ends, answering each on w. Requests run
// concurrently (a slow probe doesn't hold up the job list); answers carry
// the request ID. It returns nil when the browser closes the pipe.
func (h *Host) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wmu sync.Mutex
	send := func(resp Response) {
		b, err := json.Marshal(resp)
		if err == nil && len(b) > MaxMessage {
			b, err = json.Marshal(Response{ID: resp.ID, Message: "the answer is too large for the browser (over 1 MB)"})
		}
		if err != nil {
			b, _ = json.Marshal(Response{ID: resp.ID, Message: "could not encode the answer"})
		}
		wmu.Lock()
		defer wmu.Unlock()
		if err := WriteMessage(w, b); err != nil {
			h.logf("write: %v", err)
			cancel()
		}
	}
	n := h.MaxInFlight
	if n <= 0 {
		n = 4
	}
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		msg, err := ReadMessage(r)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				send(Response{Message: "message too large (over 1 MB)"})
			}
			h.logf("read: %v", err)
			return err
		}
		var req Request
		dec := json.NewDecoder(bytes.NewReader(msg))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			h.logf("bad message: %v", err)
			send(Response{Message: "bad message: expected {id, cmd, args, flags}"})
			continue
		}
		if err := Validate(req); err != nil {
			h.logf("refused %q: %v", req.Cmd, err)
			send(Response{ID: req.ID, Message: err.Error()})
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			send(h.handle(ctx, req))
		}()
	}
}

func (h *Host) handle(ctx context.Context, req Request) Response {
	b := req.Browser
	if b == "" {
		b = h.Browser
	}
	id := Identity(b)
	run, err := h.Connect(ctx)
	if err != nil {
		h.logf("%s %s: %v", id.ID, req.Cmd, err)
		return Response{ID: req.ID, Message: err.Error()}
	}
	res := run.Dispatch(ctx, command.Command{Name: req.Cmd, Args: req.Args, Flags: req.Flags, Identity: id})
	if res.OK {
		h.logf("%s %s: ok", id.ID, req.Cmd)
	} else {
		h.logf("%s %s: error: %s", id.ID, req.Cmd, res.Message)
	}
	return Response{ID: req.ID, OK: res.OK, Message: res.Message, Data: res.Data}
}
