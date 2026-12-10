package api_test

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
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/mcp"
	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

var owner = command.Identity{ID: "cli:me", Via: "cli", Role: command.RoleOwner}

// shortDir is a temp dir with a short path: Unix socket paths are limited
// to about 100 bytes, and t.TempDir() includes the test name.
func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "rdl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

type fixture struct {
	dir   string
	token string
	srv   *api.Server
	m     *engine.Manager
	d     *command.Dispatcher
	root  string
	http  *http.Client
	logMu sync.Mutex
	logs  []string
}

func (f *fixture) logged() string {
	f.logMu.Lock()
	defer f.logMu.Unlock()
	return strings.Join(f.logs, "\n")
}

// extra authenticators for tests (e.g. one that grants the user role).
func start(t *testing.T, extra ...api.Authenticator) *fixture {
	f := &fixture{dir: shortDir(t)}
	root, _ := policy.RealPath(t.TempDir())
	f.root = root
	j, _ := state.OpenJournal(filepath.Join(t.TempDir(), "jobs"))
	up := &policy.URLPolicy{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	paths := &policy.PathPolicy{Roots: []string{root}}
	m, err := engine.New(engine.Options{URLPolicy: up, Paths: paths, Journal: j, Disk: &policy.DiskGuard{}, MaxParallel: 4,
		ChunkSize: 64 << 10, Backoff: []time.Duration{10 * time.Millisecond},
		OnEvent: func(ev engine.Event) {
			if f.srv != nil {
				f.srv.Publish(ev)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	f.m = m
	f.d = &command.Dispatcher{M: m, Paths: paths, URLs: up, Limits: command.Limits{CommandsPerMinute: 1000},
		Places: places.Open(filepath.Join(t.TempDir(), places.FileName))}
	l, tok, err := api.Listen(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.token = tok
	auth := append([]api.Authenticator{api.TokenAuth{Token: tok, Owner: owner}}, extra...)
	f.srv = &api.Server{D: f.d, Auth: auth, Version: "test", Started: time.Now(), Heartbeat: 50 * time.Millisecond,
		Logf: func(format string, a ...any) {
			f.logMu.Lock()
			f.logs = append(f.logs, fmt.Sprintf(format, a...))
			f.logMu.Unlock()
		}}
	m.Start()
	hs := &http.Server{Handler: f.srv}
	go hs.Serve(l)
	t.Cleanup(func() {
		hs.Close()
		m.Close()
		api.Cleanup(f.dir)
	})
	sock := filepath.Join(f.dir, api.SocketName)
	f.http = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
	return f
}

// raw sends a request with the given headers and returns status and body.
func (f *fixture) raw(t *testing.T, method, path string, body []byte, hdr map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://rdl"+path, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := f.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (f *fixture) bearer() string { return "Bearer " + f.token }

func (f *fixture) client(t *testing.T) *client.Client {
	c, err := client.Find(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestAuthRequired(t *testing.T) {
	f := start(t)
	who := []byte(`{"name":"whoami"}`)
	for _, path := range []string{"/v1/command", "/v1/health", "/v1/events", "/v1/stop"} {
		method := http.MethodPost
		if path == "/v1/health" || path == "/v1/events" {
			method = http.MethodGet
		}
		if code, _ := f.raw(t, method, path, who, nil); code != http.StatusUnauthorized {
			t.Errorf("%s without token: %d", path, code)
		}
		if code, _ := f.raw(t, method, path, who, map[string]string{"Authorization": "Bearer " + strings.Repeat("0", 64)}); code != http.StatusUnauthorized {
			t.Errorf("%s with wrong token: %d", path, code)
		}
	}
	if code, _ := f.raw(t, "POST", "/v1/command", who, map[string]string{"Authorization": f.token}); code != http.StatusUnauthorized {
		t.Errorf("token without Bearer: %d", code)
	}
	code, body := f.raw(t, "POST", "/v1/command", who, map[string]string{"Authorization": f.bearer()})
	if code != 200 || !strings.Contains(body, `"role":"owner"`) {
		t.Fatalf("owner whoami: %d %s", code, body)
	}
	// The token never shows up in the service log.
	if strings.Contains(f.logged(), f.token) {
		t.Fatal("token logged")
	}
}

func TestFilePermissions(t *testing.T) {
	f := start(t)
	b, err := os.ReadFile(filepath.Join(f.dir, api.TokenName))
	if err != nil || strings.TrimSpace(string(b)) != f.token || len(f.token) != 64 {
		t.Fatalf("token file: %q %v", b, err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("file modes are ACLs on Windows; the state folder is user-only")
	}
	for _, n := range []string{api.TokenName, api.SocketName} {
		st, err := os.Stat(filepath.Join(f.dir, n))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v, want 0600", n, st.Mode().Perm())
		}
	}
}

// A state folder that others can enter (made by hand with the default
// umask) is tightened to 0700 before the socket is created, so there is
// no moment in which another account can reach the socket.
func TestListenTightensStateDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are ACLs on Windows")
	}
	dir := shortDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	l, _, err := api.Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	defer api.Cleanup(dir)
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("state folder mode %v %v, want 0700", st.Mode().Perm(), err)
	}
	// A file where the folder should be is refused.
	f := filepath.Join(shortDir(t), "file")
	os.WriteFile(f, nil, 0o600)
	if _, _, err := api.Listen(f); err == nil {
		t.Fatal("Listen in a file accepted")
	}
}

func TestDowngradeToAgent(t *testing.T) {
	f := start(t)
	srv := testserver.New(testserver.Content(4096, 1), testserver.Options{})
	t.Cleanup(srv.Close)
	ctx := context.Background()
	c := f.client(t)
	agent := command.Identity{ID: "mcp:claude", Via: "mcp", Role: command.RoleAgent}

	r := c.Dispatch(ctx, command.Command{Name: "whoami", Identity: agent})
	if id, _ := r.Data.(command.Identity); id != agent {
		t.Fatalf("whoami as agent: %+v", r.Data)
	}
	// Owner-only commands are refused for the downgraded identity.
	if r := c.Dispatch(ctx, command.Command{Name: "parent", Args: []string{"add", f.root}, Identity: agent}); r.OK || !strings.Contains(r.Message, command.ErrDenied.Error()) {
		t.Fatalf("agent parent add: %+v", r)
	}
	if code, _ := f.raw(t, "POST", "/v1/stop", nil, map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "mcp:claude", api.HeaderRole: "agent"}); code != http.StatusForbidden {
		t.Fatalf("agent stop: %d", code)
	}
	// The owner's job is invisible to the agent.
	r = c.Dispatch(ctx, command.Command{Name: "add", Args: []string{srv.FileURL()}, Identity: owner})
	ownerJob, _ := r.Data.(*state.Job)
	if !r.OK || ownerJob == nil || ownerJob.Owner != owner.ID {
		t.Fatalf("owner add: %+v", r)
	}
	r = c.Dispatch(ctx, command.Command{Name: "add", Args: []string{srv.FileURL() + "?a=1"}, Identity: agent})
	agentJob, _ := r.Data.(*state.Job)
	if !r.OK || agentJob == nil || agentJob.Owner != "mcp:claude" || agentJob.Via != "mcp" {
		t.Fatalf("agent add: %+v", r)
	}
	r = c.Dispatch(ctx, command.Command{Name: "list", Identity: agent})
	views, _ := r.Data.([]engine.JobView)
	if len(views) != 1 || views[0].ID != agentJob.ID {
		t.Fatalf("agent list: %+v", views)
	}
	if r := c.Dispatch(ctx, command.Command{Name: "status", Args: []string{ownerJob.ID}, Identity: agent}); r.OK {
		t.Fatal("agent saw the owner's job")
	}
	if r := c.Dispatch(ctx, command.Command{Name: "cancel", Args: []string{ownerJob.ID}, Identity: agent}); r.OK {
		t.Fatal("agent cancelled the owner's job")
	}
	// The owner sees both.
	r = c.Dispatch(ctx, command.Command{Name: "list"})
	if views, _ := r.Data.([]engine.JobView); len(views) != 2 {
		t.Fatalf("owner list: %d", len(views))
	}
}

// userAuth grants the user role to requests with X-Test-User (stands in
// for task 04's pairing tokens).
type userAuth struct{}

func (userAuth) Authenticate(r *http.Request) (command.Identity, bool) {
	if n := r.Header.Get("X-Test-User"); n != "" {
		return command.Identity{ID: "web:" + n, Via: "web", Role: command.RoleUser}, true
	}
	return command.Identity{}, false
}

type agentAuth struct{}

func (agentAuth) Authenticate(r *http.Request) (command.Identity, bool) {
	if r.Header.Get("X-Test-Agent") != "" {
		return command.Identity{ID: "mcp:x", Via: "mcp", Role: command.RoleAgent}, true
	}
	return command.Identity{}, false
}

func TestUpgradeRejected(t *testing.T) {
	f := start(t, userAuth{}, agentAuth{})
	who := []byte(`{"name":"whoami"}`)
	cases := []struct {
		hdr  map[string]string
		code int
		role string
	}{
		{map[string]string{"X-Test-User": "bob"}, 200, "user"},
		{map[string]string{"X-Test-User": "bob", api.HeaderRole: "agent"}, 200, "agent"},
		{map[string]string{"X-Test-User": "bob", api.HeaderIdentity: "web:bob", api.HeaderRole: "agent"}, 200, "agent"},
		// A non-owner can't pick another name: bob must not become alice.
		{map[string]string{"X-Test-User": "bob", api.HeaderIdentity: "web:alice", api.HeaderRole: "user"}, 403, ""},
		{map[string]string{"X-Test-User": "bob", api.HeaderIdentity: "mcp:bot", api.HeaderRole: "agent"}, 403, ""},
		{map[string]string{"X-Test-Agent": "1", api.HeaderIdentity: "mcp:other", api.HeaderRole: "agent"}, 403, ""},
		{map[string]string{"X-Test-User": "bob", api.HeaderIdentity: "cli:bob", api.HeaderRole: "owner"}, 403, ""},
		{map[string]string{"X-Test-Agent": "1", api.HeaderIdentity: "web:bob", api.HeaderRole: "user"}, 403, ""},
		{map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "cli:me", api.HeaderRole: "owner"}, 403, ""},
		{map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "cli:me", api.HeaderRole: "admin"}, 403, ""},
		{map[string]string{"Authorization": f.bearer(), api.HeaderRole: "agent"}, 403, ""},                                 // no identity
		{map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "mcp:x"}, 403, ""},                             // no role
		{map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "no colon", api.HeaderRole: "agent"}, 403, ""}, // bad id
		{map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "web:alice", api.HeaderRole: "user"}, 200, "user"},
	}
	for i, c := range cases {
		code, body := f.raw(t, "POST", "/v1/command", who, c.hdr)
		if code != c.code || (c.role != "" && !strings.Contains(body, `"role":"`+c.role+`"`)) ||
			(c.hdr["X-Test-User"] == "bob" && code == 200 && !strings.Contains(body, `"id":"web:bob"`)) {
			t.Errorf("case %d: %d %s", i, code, body)
		}
	}
}

func TestBadRequests(t *testing.T) {
	f := start(t)
	auth := map[string]string{"Authorization": f.bearer()}
	big := []byte(`{"name":"add","args":["` + strings.Repeat("a", api.MaxBody) + `"]}`)
	if code, _ := f.raw(t, "POST", "/v1/command", big, auth); code != http.StatusRequestEntityTooLarge {
		t.Errorf("1 MB body: %d", code)
	}
	for _, b := range []string{`{`, `{"name":"list","extra":1}`, `{"args":["x"]}`, `{"name":"list"}{"name":"list"}`} {
		if code, _ := f.raw(t, "POST", "/v1/command", []byte(b), auth); code != http.StatusBadRequest {
			t.Errorf("%s: %d", b, code)
		}
	}
	// A command error is still 200 with ok=false.
	code, body := f.raw(t, "POST", "/v1/command", []byte(`{"name":"status","args":["nope"]}`), auth)
	if code != 200 || !strings.Contains(body, `"ok":false`) {
		t.Errorf("failed command: %d %s", code, body)
	}
	if code, _ := f.raw(t, "GET", "/v1/command", nil, auth); code != http.StatusMethodNotAllowed {
		t.Errorf("GET command: %d", code)
	}
}

func TestHealthAndStop(t *testing.T) {
	f := start(t)
	stopped := make(chan struct{})
	f.srv.Stop = func() { close(stopped) }
	c := f.client(t)
	h, err := c.Health(context.Background())
	if err != nil || h.PID != os.Getpid() || h.Version != "test" || h.Started.IsZero() {
		t.Fatalf("health %+v %v", h, err)
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop not called")
	}
}

// sse reads events of one stream into a channel.
func (f *fixture) sse(t *testing.T, ctx context.Context, hdr map[string]string) <-chan engine.Event {
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://rdl/v1/events", nil)
	req.Header.Set("Authorization", f.bearer())
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := f.http.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("events: %v %v", resp, err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	ch := make(chan engine.Event, 1000)
	go func() {
		defer resp.Body.Close()
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<16), 1<<22)
		for sc.Scan() {
			line := sc.Text()
			if line == ": ping" {
				ch <- engine.Event{Type: "ping"}
			}
			if d, ok := strings.CutPrefix(line, "data: "); ok {
				var ev engine.Event
				if json.Unmarshal([]byte(d), &ev) == nil {
					ch <- ev
				}
			}
		}
	}()
	return ch
}

func TestEventsDoneAndFiltered(t *testing.T) {
	f := start(t)
	srv := testserver.New(testserver.Content(64<<10, 2), testserver.Options{})
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentEvents := f.sse(t, ctx, map[string]string{api.HeaderIdentity: "mcp:a", api.HeaderRole: "agent"})
	ownerEvents := f.sse(t, ctx, nil)
	for _, ch := range []<-chan engine.Event{agentEvents, ownerEvents} {
		select {
		case ev := <-ch:
			if ev.Type != "ping" {
				t.Fatalf("first event %+v, want a heartbeat", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no heartbeat")
		}
	}
	c := f.client(t)
	r := c.Dispatch(ctx, command.Command{Name: "add", Args: []string{srv.FileURL()}})
	ownerJob := r.Data.(*state.Job)
	r = c.Dispatch(ctx, command.Command{Name: "add", Args: []string{srv.FileURL() + "?b=2"}, Identity: command.Identity{ID: "mcp:a", Role: command.RoleAgent}})
	agentJob := r.Data.(*state.Job)

	done := func(ch <-chan engine.Event, want ...string) map[string]bool {
		seen := map[string]bool{}
		deadline := time.After(10 * time.Second)
		for len(want) > 0 {
			select {
			case ev := <-ch:
				seen[ev.Job.ID] = true
				for i, id := range want {
					if ev.Type == engine.EvDone && ev.Job.ID == id {
						want = append(want[:i], want[i+1:]...)
						break
					}
				}
			case <-deadline:
				t.Fatalf("no done event for %v", want)
			}
		}
		return seen
	}
	if seen := done(agentEvents, agentJob.ID); seen[ownerJob.ID] {
		t.Fatal("agent got an event for the owner's job")
	}
	done(ownerEvents, ownerJob.ID, agentJob.ID)
	// Nothing about the owner's job arrives later either.
	time.Sleep(100 * time.Millisecond)
	for {
		select {
		case ev := <-agentEvents:
			if ev.Job.ID == ownerJob.ID {
				t.Fatal("agent got an event for the owner's job")
			}
			continue
		default:
		}
		break
	}
}

func TestWaitStopsOnDisconnect(t *testing.T) {
	f := start(t)
	srv := testserver.New(testserver.Content(1<<20, 3), testserver.Options{StallAfter: 1000})
	t.Cleanup(srv.Close)
	c := f.client(t)
	r := c.Dispatch(context.Background(), command.Command{Name: "add", Args: []string{srv.FileURL()}})
	job := r.Data.(*state.Job)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	r = c.Dispatch(ctx, command.Command{Name: "wait", Args: []string{job.ID}, Flags: map[string]string{"timeout": "1h"}})
	if r.OK || time.Since(began) > 5*time.Second {
		t.Fatalf("wait: %+v after %v", r, time.Since(began))
	}
	// The service's handler ends too (it logs after Dispatch returns).
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(f.logged(), "wait "+job.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("service still waiting; log: %s", f.logged())
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.m.Cancel(job.ID)
}

func TestResultTypesSurviveJSON(t *testing.T) {
	f := start(t)
	srv := testserver.New(testserver.Content(4096, 4), testserver.Options{})
	t.Cleanup(srv.Close)
	os.Mkdir(filepath.Join(f.root, "sub"), 0o755)
	ctx := context.Background()
	c := f.client(t)
	r := c.Dispatch(ctx, command.Command{Name: "add", Args: []string{srv.FileURL()}, Flags: map[string]string{"to": "sub", "reason": "test"}})
	job := r.Data.(*state.Job)
	c.Dispatch(ctx, command.Command{Name: "wait", Args: []string{job.ID}})
	checks := []struct {
		name string
		args []string
		ok   func(any) bool
	}{
		{"probe", []string{srv.FileURL()}, func(d any) bool { p, _ := d.(*engine.ProbeResult); return p != nil && p.Size == 4096 }},
		{"list", nil, func(d any) bool { v, _ := d.([]engine.JobView); return len(v) == 1 && v[0].State == state.StateDone }},
		{"status", []string{job.ID}, func(d any) bool { v, _ := d.(engine.JobView); return v.ID == job.ID && v.Downloaded == 4096 }},
		{"wait", []string{job.ID}, func(d any) bool { v, _ := d.([]engine.JobView); return len(v) == 1 }},
		{"suggest", []string{srv.FileURL()}, func(d any) bool { s, _ := d.([]places.Suggestion); return len(s) > 0 && s[0].Reason != "" }},
		{"folders", nil, func(d any) bool { s, _ := d.([]policy.SaveFolder); return len(s) == 1 }},
		{"ls", []string{"sub"}, func(d any) bool { e, _ := d.([]policy.Entry); return len(e) == 1 && e[0].Name == "file.bin" }},
		{"disk", nil, func(d any) bool { r, _ := d.([]command.DiskRow); return len(r) == 1 && r[0].Total > 0 }},
		{"why", []string{job.ID}, func(d any) bool { m, _ := d.(map[string]string); return m["reason"] == "test" }},
		{"verify", []string{job.ID}, func(d any) bool { m, _ := d.(map[string]any); return m["match"] == true }},
		{"whoami", nil, func(d any) bool { id, _ := d.(command.Identity); return id == owner }},
		{"parent", []string{"list"}, func(d any) bool { _, ok := d.([]string); return ok || d == nil }},
		{"mkdir", []string{"new"}, func(d any) bool { s, _ := d.(string); return strings.HasSuffix(s, "new") }},
	}
	for _, ch := range checks {
		r := c.Dispatch(ctx, command.Command{Name: ch.name, Args: ch.args})
		if !r.OK || !ch.ok(r.Data) {
			t.Errorf("%s: %+v (%T)", ch.name, r, r.Data)
		}
	}
	r = c.Dispatch(ctx, command.Command{Name: "move", Args: []string{job.ID, "new"}})
	if v, _ := r.Data.(engine.JobView); !r.OK || !strings.HasSuffix(v.Dir, "new") {
		t.Errorf("move: %+v", r)
	}
	if r := c.Dispatch(ctx, command.Command{Name: "remove", Args: []string{job.ID}}); !r.OK {
		t.Errorf("remove: %+v", r)
	}
}

func TestMCPThroughService(t *testing.T) {
	f := start(t)
	// The first request gets 429 + Retry-After: 1, so the job is still
	// running when the agent goes away.
	srv := testserver.New(testserver.Content(64<<10, 5), testserver.Options{BusyFirst: 1})
	t.Cleanup(srv.Close)
	c := f.client(t)
	s := &mcp.Server{D: c, Name: "rdl", Version: "test"}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan struct{})
	go func() {
		s.Serve(context.Background(), inR, outW)
		outW.Close()
		close(served)
	}()
	sc := bufio.NewScanner(outR)
	call := func(id int, method string, params any) map[string]any {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		inW.Write(append(b, '\n'))
		if !sc.Scan() {
			t.Fatal("no answer")
		}
		var m map[string]any
		json.Unmarshal(sc.Bytes(), &m)
		return m
	}
	call(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Test Agent"}})
	m := call(2, "tools/call", map[string]any{"name": "add", "arguments": map[string]any{"url": srv.FileURL()}})
	text := m["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var ref struct{ ID string }
	if err := json.Unmarshal([]byte(text), &ref); err != nil || ref.ID == "" {
		t.Fatalf("add: %s", text)
	}
	// An agent can't do owner things through the service either.
	m = call(3, "tools/call", map[string]any{"name": "status", "arguments": map[string]any{"id": ref.ID}})
	if m["result"].(map[string]any)["isError"] == true {
		t.Fatalf("status of own job: %v", m)
	}
	inW.Close() // the agent disconnects
	<-served
	v, err := f.m.Get(ref.ID)
	if err != nil || v.Owner != "mcp:test-agent" || v.Via != "mcp" {
		t.Fatalf("job %+v %v", v, err)
	}
	if v.State == state.StateDone {
		t.Log("job finished before the agent left (fast machine)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	views, err := f.m.Wait(ctx, ref.ID)
	if err != nil || views[0].State != state.StateDone {
		t.Fatalf("download did not continue after the agent left: %+v %v", views, err)
	}
}

func TestStaleSocket(t *testing.T) {
	dir := shortDir(t)
	sock := filepath.Join(dir, api.SocketName)
	// A crashed service leaves its socket file behind.
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("stale socket not left behind: %v", err)
	}
	l, _, err = api.Listen(dir)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	tok, _ := os.ReadFile(filepath.Join(dir, api.TokenName))
	// A live service's socket is never taken over.
	if _, _, err := api.Listen(dir); !errors.Is(err, api.ErrAnswering) {
		t.Fatalf("second Listen: %v", err)
	}
	if c, err := net.Dial("unix", sock); err != nil {
		t.Fatalf("live socket broken: %v", err)
	} else {
		c.Close()
	}
	if tok2, _ := os.ReadFile(filepath.Join(dir, api.TokenName)); string(tok2) != string(tok) {
		t.Fatal("live service's token replaced")
	}
	// A leftover plain file is replaced too.
	dir2 := shortDir(t)
	os.WriteFile(filepath.Join(dir2, api.SocketName), []byte("junk"), 0o600)
	l2, _, err := api.Listen(dir2)
	if err != nil {
		t.Fatal(err)
	}
	l2.Close()
}

func TestWebLinkRoute(t *testing.T) {
	f := start(t)
	c := f.client(t)
	if _, err := c.WebLink(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "web UI is off") {
		t.Fatalf("web off: %v", err)
	}
	f.srv.WebLink = func(host string) (string, error) { return "http://127.0.0.1:8765/login?code=SECRETCODE" + host, nil }
	u, err := c.WebLink(context.Background(), "")
	if err != nil || u != "http://127.0.0.1:8765/login?code=SECRETCODE" {
		t.Fatalf("link %q %v", u, err)
	}
	// Owner only: a downgraded client gets 403.
	c.As = command.Identity{ID: "mcp:x", Via: "mcp", Role: command.RoleAgent}
	if _, err := c.WebLink(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("agent made a link: %v", err)
	}
	if strings.Contains(f.logged(), "SECRETCODE") {
		t.Fatal("login link logged")
	}
}

func TestSessionsExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := &api.Sessions{Now: func() time.Time { return now }}
	a, _ := s.New()
	b, _ := s.New()
	if len(a.ID) != 64 || a.ID == b.ID || a.CSRF == a.ID {
		t.Fatalf("ids %q %q", a.ID, b.ID)
	}
	now = now.Add(11 * time.Hour)
	if _, ok := s.Get(a.ID); !ok {
		t.Fatal("a expired too early")
	}
	now = now.Add(2 * time.Hour) // b idle for 13 h
	if _, ok := s.Get(b.ID); ok {
		t.Fatal("idle session b still valid")
	}
	for i := 0; i < 14; i++ {
		now = now.Add(11 * time.Hour)
		s.Get(a.ID)
	}
	if _, ok := s.Get(a.ID); ok {
		t.Fatal("session older than 7 days still valid")
	}
	s.Delete("nope")
}

func TestPairRoute(t *testing.T) {
	f := start(t)
	c := f.client(t)
	ctx := context.Background()
	// No chat adapter running: a clear 409.
	if _, err := c.Pair(ctx, "telegram", command.RoleUser); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("no bot: %v", err)
	}
	var got command.Role
	f.srv.Pair = func(via string, role command.Role) (string, time.Time, error) {
		got = role
		return "424242", time.Now().Add(5 * time.Minute), nil
	}
	pr, err := c.Pair(ctx, "telegram", command.RoleOwner)
	if err != nil || pr.Code != "424242" || got != command.RoleOwner || pr.Expires.IsZero() {
		t.Fatalf("pair: %+v %v", pr, err)
	}
	if _, err := c.Pair(ctx, "discord", command.RoleUser); err == nil {
		t.Fatal("unknown adapter accepted")
	}
	// Not for anyone below the owner.
	code, _ := f.raw(t, "POST", "/v1/pair", []byte(`{"via":"telegram","role":"user"}`),
		map[string]string{"Authorization": f.bearer(), api.HeaderIdentity: "mcp:x", api.HeaderRole: "agent"})
	if code != 403 {
		t.Fatalf("agent: %d", code)
	}
	code, _ = f.raw(t, "POST", "/v1/pair", []byte(`{"via":"telegram","role":"user"}`), map[string]string{"Authorization": "Bearer nope"})
	if code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if strings.Contains(f.logged(), "424242") {
		t.Fatal("pairing code in the log")
	}
}

// A browser that falls too far behind is disconnected, so it reconnects and
// reloads a fresh snapshot instead of staying out of date.
func TestSlowEventsClientIsDisconnected(t *testing.T) {
	f := start(t)
	req, _ := http.NewRequest("GET", "http://rdl/v1/events", nil)
	req.Header.Set("Authorization", f.bearer())
	resp, err := f.http.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("events: %v %v", resp, err)
	}
	defer resp.Body.Close()
	// Never read, while far more events arrive than any buffer holds.
	big := strings.Repeat("x", 16<<10)
	for i := 0; i < 2000; i++ {
		f.srv.Publish(engine.Event{Type: engine.EvNotice, Job: engine.JobView{Job: state.Job{ID: "burstjob"}}, Message: big})
	}
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, resp.Body)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stream stayed open after events were dropped")
	}
}

// Sessions saved to a file survive a restart; the file holds only hashes.
func TestSessionsSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s1 := &api.Sessions{Path: path, Now: clock}
	a, _ := s1.NewWith(true)
	gone, _ := s1.New()
	s1.Delete(gone.ID)
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), a.ID) {
		t.Fatalf("file missing or holds the session ID: %v", err)
	}
	s2 := &api.Sessions{Path: path, Now: clock}
	s2.Load()
	got, ok := s2.Get(a.ID)
	if !ok || got.CSRF != a.CSRF || !got.Owner || got.ID != a.ID {
		t.Fatalf("session lost after restart: %+v %v", got, ok)
	}
	if _, ok := s2.Get(gone.ID); ok {
		t.Error("logged-out session came back")
	}
	now = now.Add(13 * time.Hour)
	s3 := &api.Sessions{Path: path, Now: clock}
	s3.Load()
	if _, ok := s3.Get(a.ID); ok {
		t.Error("idle session survived the restart")
	}
}
