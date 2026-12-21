package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/service"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// syncBuf is a goroutine-safe buffer.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// setupEnv points rdl at a fresh config and state folder (short path: Unix
// socket paths are limited to about 100 bytes).
func setupEnv(t *testing.T) (stateDir, root string) {
	base, err := os.MkdirTemp("", "rdl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	stateDir = filepath.Join(base, "st")
	if runtime.GOOS == "windows" {
		// The path policy forbids the whole AppData tree, and the temp
		// folder lives there: point the profile folders elsewhere.
		prof := filepath.Join(base, "profile")
		t.Setenv("USERPROFILE", prof)
		t.Setenv("APPDATA", filepath.Join(prof, "AppData", "Roaming"))
		t.Setenv("LOCALAPPDATA", filepath.Join(prof, "AppData", "Local"))
	}
	root, _ = policy.RealPath(t.TempDir())
	cfgPath := filepath.Join(base, "config.yaml")
	t.Setenv("RDL_STATE_DIR", stateDir)
	t.Setenv("RDL_CONFIG", cfgPath)
	t.Setenv("RDL_CONFIG_DIR", base)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Roots = []string{root}
	cfg.AllowPrivate = []string{"127.0.0.0/8"}
	cfg.DiskMinFreeGB = 0
	cfg.FavoriteFolders = false
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return stateDir, root
}

func rdl(t *testing.T, args ...string) (string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return out.String() + errOut.String(), code
}

func listJobs(t *testing.T) []engine.JobView {
	t.Helper()
	out, code := rdl(t, "list", "--json")
	if code != 0 {
		t.Fatalf("list: %s", out)
	}
	var views []engine.JobView
	if strings.TrimSpace(out) == "no jobs" {
		return nil
	}
	if err := json.Unmarshal([]byte(out), &views); err != nil {
		t.Fatalf("list --json: %v\n%s", err, out)
	}
	return views
}

func TestServiceAndClientMode(t *testing.T) {
	sd, _ := setupEnv(t)
	srv := testserver.New(testserver.Content(64<<10, 1), testserver.Options{})
	t.Cleanup(srv.Close)

	// No service: commands work locally as before.
	if out, code := rdl(t, "list"); code != 0 || !strings.Contains(out, "no jobs") {
		t.Fatalf("local list: %d %s", code, out)
	}
	if out, code := rdl(t, "serve", "status"); code != 3 || !strings.Contains(out, "not running") {
		t.Fatalf("status without service: %d %s", code, out)
	}

	var serveErr syncBuf
	served := make(chan int, 1)
	go func() { served <- run([]string{"serve"}, io.Discard, &serveErr) }()
	t.Cleanup(func() {
		// t.Context() is already cancelled when cleanups run.
		if c, err := client.Find(sd); err == nil {
			c.Stop(context.Background())
			c.Close()
			select {
			case <-served:
			case <-time.After(10 * time.Second):
				t.Error("service did not stop")
			}
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := client.Find(sd)
		if err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not start: %v\n%s", err, serveErr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A second service is refused, without touching the live socket.
	if out, code := rdl(t, "serve"); code == 0 || !strings.Contains(out, "already running") {
		t.Fatalf("second serve: %d %s", code, out)
	}
	if out, code := rdl(t, "serve", "status"); code != 0 || !strings.Contains(out, "running") {
		t.Fatalf("status: %d %s", code, out)
	}

	// Commands go to the service.
	out, code := rdl(t, "add", srv.FileURL()+"?token=SECRET123")
	if code != 0 || !strings.Contains(out, "service downloads it now") {
		t.Fatalf("add via service: %d %s", code, out)
	}
	if out, code := rdl(t, "wait", "--timeout", "30s"); code != 0 || !strings.Contains(out, "1 done") {
		t.Fatalf("wait: %d %s", code, out)
	}
	if out, code := rdl(t, "run"); code != 0 || !strings.Contains(out, "already running") {
		t.Fatalf("run while the service runs: %d %s", code, out)
	}
	if out, code := rdl(t, "get", "-y", srv.FileURL()+"?n=2"); code != 0 || !strings.Contains(out, "done ") {
		t.Fatalf("get via service: %d %s", code, out)
	}
	if out, code := rdl(t, "ls"); code != 0 || !strings.Contains(out, "file (1).bin") {
		t.Fatalf("ls via service: %d %s", code, out)
	}
	if out, _ := rdl(t, "config", "set", "chunk_mb", "8"); !strings.Contains(out, "Restart it to apply") {
		t.Fatalf("config set while the service runs: %s", out)
	}

	// rdl mcp connects to the service as mcp:<client> with the agent role.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	stdin = inR
	t.Cleanup(func() { stdin = os.Stdin })
	mcpDone := make(chan int, 1)
	go func() {
		mcpDone <- run([]string{"mcp"}, outW, io.Discard)
		outW.Close()
	}()
	sc := bufio.NewScanner(outR)
	send := func(id int, method string, params any) string {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		inW.Write(append(b, '\n'))
		if !sc.Scan() {
			t.Fatal("mcp: no answer")
		}
		return sc.Text()
	}
	send(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Test Agent"}})
	if ans := send(2, "tools/call", map[string]any{"name": "add", "arguments": map[string]any{"url": srv.FileURL() + "?m=3"}}); strings.Contains(ans, "isError") {
		t.Fatalf("mcp add: %s", ans)
	}
	inW.Close()
	if code := <-mcpDone; code != 0 {
		t.Fatalf("mcp exit %d", code)
	}
	if out, code := rdl(t, "wait", "--timeout", "30s"); code != 0 || !strings.Contains(out, "3 done") {
		t.Fatalf("wait after mcp: %d %s", code, out)
	}
	byOwner := map[string]int{}
	for _, v := range listJobs(t) {
		byOwner[v.Owner+" via "+v.Via]++
	}
	if byOwner["mcp:test-agent via mcp"] != 1 || len(byOwner) != 2 {
		t.Fatalf("job owners: %v", byOwner)
	}

	// The service log has the redacted link and never the token.
	tok, _ := os.ReadFile(filepath.Join(sd, api.TokenName))
	logText, err := os.ReadFile(filepath.Join(sd, service.LogName))
	if err != nil {
		t.Fatal(err)
	}
	all := string(logText) + serveErr.String()
	if strings.Contains(all, "SECRET123") || strings.Contains(all, strings.TrimSpace(string(tok))) || !strings.Contains(all, "token=REDACTED") {
		t.Fatalf("service log:\n%s", all)
	}

	// serve --stop stops it; jobs stay; commands work locally again.
	if out, code := rdl(t, "serve", "--stop"); code != 0 || !strings.Contains(out, "stopped") {
		t.Fatalf("stop: %d %s", code, out)
	}
	// Once --stop says "stopped", the engine is closed and the lock is
	// free: a mutating command right after it works locally.
	if l, err := state.AcquireLock(sd); err != nil {
		t.Fatalf("lock still held after serve --stop returned: %v", err)
	} else {
		l.Release()
	}
	select {
	case code := <-served:
		if code != 0 {
			t.Fatalf("serve exit %d: %s", code, serveErr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not exit")
	}
	for _, n := range []string{api.SocketName, api.TokenName} {
		if _, err := os.Stat(filepath.Join(sd, n)); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", n, err)
		}
	}
	if n := len(listJobs(t)); n != 3 {
		t.Fatalf("local list after stop: %d jobs", n)
	}
}

type recorder struct{ calls [][]string }

func (r *recorder) run(name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return nil, nil
}

func TestServeInstall(t *testing.T) {
	cfgDir := t.TempDir()
	rec := &recorder{}
	old := newAutostart
	t.Cleanup(func() { newAutostart = old })
	newAutostart = func() (*service.Autostart, error) {
		return &service.Autostart{GOOS: "linux", Exe: "/opt/rdl/rdl", ConfigDir: cfgDir, Run: rec.run,
			LookPath: func(string) (string, error) { return "/bin/systemctl", nil }}, nil
	}
	out, code := rdl(t, "serve", "--install")
	if code != 0 || !strings.Contains(out, "Installed") {
		t.Fatalf("install: %d %s", code, out)
	}
	unit, err := os.ReadFile(filepath.Join(cfgDir, "systemd", "user", "rdl.service"))
	if err != nil || !strings.Contains(string(unit), "ExecStart=\"/opt/rdl/rdl\" serve") {
		t.Fatalf("unit: %s %v", unit, err)
	}
	want := [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", "rdl.service"}}
	if !reflect.DeepEqual(rec.calls, want) {
		t.Fatalf("calls %v", rec.calls)
	}
	if out, code := rdl(t, "serve", "--uninstall"); code != 0 || !strings.Contains(out, "Removed") {
		t.Fatalf("uninstall: %d %s", code, out)
	}
	if _, code := rdl(t, "serve", "bogus"); code == 0 {
		t.Fatal("bad serve argument accepted")
	}
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestWebThroughService(t *testing.T) {
	sd, _ := setupEnv(t)
	cfg, _ := loadConfig()

	// A bind other devices can reach is refused without a password.
	cfg.Web.Enabled = true
	cfg.Web.Bind = "0.0.0.0:" + strings.Split(freePort(t), ":")[1]
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if out, code := rdl(t, "serve"); code == 0 || !strings.Contains(out, "no remote access password is set") {
		t.Fatalf("non-loopback bind without a password: %d %s", code, out)
	}
	if out, _ := rdl(t, "web", "link"); !strings.Contains(out, "not running") {
		t.Fatalf("web link without a service: %s", out)
	}

	// rdl web password: asked twice, stored hashed in the config folder.
	passwordInput = strings.NewReader("correct horse battery\nsomething else\n")
	secretReader = nil
	if out, code := rdl(t, "web", "password"); code == 0 || !strings.Contains(out, "differ") {
		t.Fatalf("mismatched passwords: %d %s", code, out)
	}
	passwordInput = strings.NewReader("correct horse battery\ncorrect horse battery\n")
	secretReader = nil
	t.Cleanup(func() { passwordInput = os.Stdin; secretReader = nil })
	if out, code := rdl(t, "web", "password"); code != 0 || !strings.Contains(out, "saved") {
		t.Fatalf("web password: %d %s", code, out)
	}
	pwFile, _ := os.ReadFile(filepath.Join(config.ConfigDir(), "web-password"))
	cfgText, _ := os.ReadFile(cfg.Path())
	if !strings.HasPrefix(string(pwFile), "pbkdf2-sha256$") || strings.Contains(string(pwFile)+string(cfgText), "horse") {
		t.Fatalf("password file %q / config", pwFile)
	}

	// Loopback bind: the service starts the web UI.
	addr := freePort(t)
	cfg.Web.Bind = addr
	cfg.Web.Hosts = []string{"rdl.example.ts.net"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var serveErr syncBuf
	served := make(chan int, 1)
	go func() { served <- run([]string{"serve"}, io.Discard, &serveErr) }()
	t.Cleanup(func() {
		if c, err := client.Find(sd); err == nil {
			c.Stop(context.Background())
			c.Close()
			<-served
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(serveErr.String(), "web UI on") {
		if time.Now().After(deadline) {
			t.Fatalf("web UI did not start:\n%s", serveErr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, code := rdl(t, "web", "link")
	link := strings.TrimSpace(strings.Split(out, "\n")[0])
	if code != 0 || !strings.HasPrefix(link, "http://"+addr+"/login?code=") {
		t.Fatalf("web link: %d %s", code, out)
	}
	if out, code := rdl(t, "web", "link", "--host", "rdl.example.ts.net"); code != 0 || !strings.HasPrefix(out, "https://rdl.example.ts.net/login?code=") {
		t.Fatalf("web link --host: %d %s", code, out)
	}
	var opened string
	old := openURL
	openURL = func(u string) error { opened = u; return nil }
	t.Cleanup(func() { openURL = old })
	if out, code := rdl(t, "web", "open"); code != 0 || !strings.HasPrefix(opened, "http://"+addr+"/login?code=") || strings.Contains(out, opened) {
		t.Fatalf("web open: %d %s (%s)", code, out, opened)
	}

	// The link signs in; the session runs commands as web:owner.
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Transport: &http.Transport{Proxy: nil}}
	useCode := func() *http.Response {
		code := link[strings.Index(link, "code=")+5:]
		r, _ := http.NewRequest("POST", "http://"+addr+"/login", strings.NewReader(`{"code":"`+code+`"}`))
		r.Header.Set("Origin", "http://"+addr)
		resp, err := hc.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp, err := hc.Get(link); err != nil || resp.StatusCode != 200 {
		t.Fatalf("opening the link: %v %v", resp, err)
	}
	if resp := useCode(); resp.StatusCode != 200 {
		t.Fatalf("login link: %v", resp.Status)
	}
	var resp *http.Response
	var err error
	resp, err = hc.Get("http://" + addr + "/session")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("session: %v %v", resp, err)
	}
	var s struct{ CSRF string }
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	r, _ := http.NewRequest("POST", "http://"+addr+"/v1/command", strings.NewReader(`{"name":"whoami"}`))
	r.Header.Set("Origin", "http://"+addr)
	r.Header.Set("X-Rdl-Csrf", s.CSRF)
	resp, err = hc.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "web:owner") {
		t.Fatalf("whoami via web: %d %s", resp.StatusCode, body)
	}
	// Used once only.
	if resp := useCode(); resp.StatusCode != 401 {
		t.Fatalf("second use: %d", resp.StatusCode)
	}
	// The log never has the code.
	code1 := link[strings.Index(link, "code=")+5:]
	logText, _ := os.ReadFile(filepath.Join(sd, service.LogName))
	if strings.Contains(string(logText)+serveErr.String(), code1) {
		t.Fatal("login code in the log")
	}
}
