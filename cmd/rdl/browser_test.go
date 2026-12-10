package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/nativehost"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// hostConn drives rdl as a native messaging host over pipes.
type hostConn struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *io.PipeReader
	done chan int
}

func startHost(t *testing.T, args ...string) *hostConn {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	stdin = inR
	t.Cleanup(func() { stdin = os.Stdin })
	h := &hostConn{t: t, in: inW, out: outR, done: make(chan int, 1)}
	go func() {
		h.done <- run(args, outW, io.Discard)
		outW.Close()
	}()
	return h
}

func (h *hostConn) call(req map[string]any) nativehost.Response {
	h.t.Helper()
	b, _ := json.Marshal(req)
	if err := nativehost.WriteMessage(h.in, b); err != nil {
		h.t.Fatal(err)
	}
	msg, err := nativehost.ReadMessage(h.out)
	if err != nil {
		h.t.Fatalf("no answer to %v: %v", req, err)
	}
	var r nativehost.Response
	if err := json.Unmarshal(msg, &r); err != nil {
		h.t.Fatalf("answer %s: %v", msg, err)
	}
	return r
}

func (h *hostConn) close() int {
	h.in.Close()
	select {
	case c := <-h.done:
		return c
	case <-time.After(10 * time.Second):
		h.t.Fatal("host did not exit")
		return -1
	}
}

func TestNativeHostThroughService(t *testing.T) {
	sd, root := setupEnv(t)
	srv := testserver.New(testserver.Content(32<<10, 1), testserver.Options{})
	t.Cleanup(srv.Close)

	// The service isn't running: the host starts it (here in-process,
	// instead of a detached `rdl serve`).
	started := 0
	served := make(chan int, 1)
	startService = func() error {
		started++
		go func() { served <- run([]string{"serve"}, io.Discard, io.Discard) }()
		return nil
	}
	t.Cleanup(func() {
		startService = func() error { return nil }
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

	// Started directly by Chrome (origin as the first argument, Windows
	// adds --parent-window).
	h := startHost(t, "chrome-extension://"+nativehost.ChromeExtensionID+"/", "--parent-window=0")
	if r := h.call(map[string]any{"id": 1, "cmd": "list"}); !r.OK || r.ID != 1 {
		t.Fatalf("list: %+v", r)
	}
	if started != 1 {
		t.Fatalf("service started %d times", started)
	}
	url := srv.FileURL() + "?token=SECRET123"
	if r := h.call(map[string]any{"id": 2, "cmd": "probe", "args": []string{url}}); !r.OK {
		t.Fatalf("probe: %+v", r)
	}
	r := h.call(map[string]any{"id": 3, "cmd": "add", "args": []string{url}, "flags": map[string]string{"to": root, "reason": "picked in the browser", "kind": "other"}})
	if !r.OK {
		t.Fatalf("add: %+v", r)
	}
	// Owner-only and non-allowlisted commands never run.
	for i, c := range []map[string]any{
		{"cmd": "parent", "args": []string{"add", root}},
		{"cmd": "power", "args": []string{"shutdown"}},
		{"cmd": "move", "args": []string{"x", root}},
		{"cmd": "whoami"},
		{"cmd": "add", "args": []string{url}, "flags": map[string]string{"dup": "copy"}},
	} {
		c["id"] = 10 + i
		if r := h.call(c); r.OK || r.ID != int64(10+i) {
			t.Fatalf("%v should be refused: %+v", c, r)
		}
	}
	if r := h.call(map[string]any{"id": 20, "browser": "firefox", "cmd": "list"}); !r.OK {
		t.Fatalf("firefox list: %+v", r)
	}
	if code := h.close(); code != 0 {
		t.Fatalf("host exit %d", code)
	}
	if out, code := rdl(t, "wait", "--timeout", "30s"); code != 0 || !strings.Contains(out, "1 done") {
		t.Fatalf("wait: %d %s", code, out)
	}
	jobs := listJobs(t)
	if len(jobs) != 1 || jobs[0].Owner != "browser:chrome" || jobs[0].Via != "browser" || jobs[0].DestReason != "picked in the browser" {
		t.Fatalf("jobs: %+v", jobs)
	}
	// The browser user sees only its own jobs; Firefox is another user.
	h = startHost(t, "native-host")
	if r := h.call(map[string]any{"id": 1, "browser": "firefox", "cmd": "list"}); !r.OK || r.Data != nil {
		t.Fatalf("firefox sees: %+v", r)
	}
	h.close()
	log, err := os.ReadFile(filepath.Join(sd, "native-host.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "SECRET123") || !strings.Contains(string(log), "browser:chrome add: ok") {
		t.Fatalf("native-host.log:\n%s", log)
	}
}

func TestNativeHostNotRunning(t *testing.T) {
	setupEnv(t)
	startService = func() error { return os.ErrPermission }
	t.Cleanup(func() { startService = func() error { return nil } })
	h := startHost(t, "/x/com.lintlab.rdl.json", nativehost.FirefoxID)
	r := h.call(map[string]any{"id": 7, "cmd": "list"})
	if r.OK || r.ID != 7 || !strings.Contains(r.Message, "rdl serve --install") {
		t.Fatalf("answer: %+v", r)
	}
	h.close()
}

func TestBrowserInstallDir(t *testing.T) {
	setupEnv(t)
	dir := t.TempDir()
	if out, code := rdl(t, "browser", "install", "--dir", dir, "--extension-id", strings.Repeat("b", 32)); code != 0 {
		t.Fatalf("install: %s", out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "com.lintlab.rdl.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Path    string   `json:"path"`
		Origins []string `json:"allowed_origins"`
	}
	json.Unmarshal(b, &m)
	exe, _ := rdlPath()
	if m.Path != exe || len(m.Origins) != 2 || m.Origins[1] != "chrome-extension://"+strings.Repeat("b", 32)+"/" {
		t.Fatalf("manifest: %s", b)
	}
	if out, _ := rdl(t, "browser", "status", "--dir", dir); !strings.Contains(out, "installed") {
		t.Fatalf("status: %s", out)
	}
	if out, code := rdl(t, "browser", "install", "--dir", dir, "--extension-id", "nope"); code == 0 {
		t.Fatalf("bad id accepted: %s", out)
	}
	if out, code := rdl(t, "browser", "uninstall", "--dir", dir); code != 0 || !strings.Contains(out, "removed") {
		t.Fatalf("uninstall: %s", out)
	}
	if out, code := rdl(t, "browser", "frob"); code == 0 {
		t.Fatalf("bad subcommand: %s", out)
	}
}
