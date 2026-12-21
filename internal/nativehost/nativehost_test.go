package nativehost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
)

func frame(body string) []byte {
	b := make([]byte, 4+len(body))
	binary.LittleEndian.PutUint32(b, uint32(len(body)))
	copy(b[4:], body)
	return b
}

func TestFraming(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMessage(&buf, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), frame(`{"a":1}`)) || buf.Bytes()[0] != 7 {
		t.Fatalf("frame: %v", buf.Bytes())
	}
	// Two messages, read one byte at a time (pipes deliver partial reads).
	buf.Write(frame(`"second"`))
	r := iotest.OneByteReader(&buf)
	for _, want := range []string{`{"a":1}`, `"second"`} {
		got, err := ReadMessage(r)
		if err != nil || string(got) != want {
			t.Fatalf("read %q: %q %v", want, got, err)
		}
	}
	if _, err := ReadMessage(r); err != io.EOF {
		t.Fatalf("clean end: %v", err)
	}
	// Empty message is fine.
	if got, err := ReadMessage(bytes.NewReader(frame(""))); err != nil || len(got) != 0 {
		t.Fatalf("empty: %q %v", got, err)
	}
	// Cut inside the header or the body.
	if _, err := ReadMessage(bytes.NewReader([]byte{5, 0})); err != io.ErrUnexpectedEOF {
		t.Fatalf("short header: %v", err)
	}
	if _, err := ReadMessage(bytes.NewReader(frame("hello")[:7])); err != io.ErrUnexpectedEOF {
		t.Fatalf("short body: %v", err)
	}
	// Exactly 1 MB is accepted, one byte more is refused without reading it.
	big := make([]byte, 4+MaxMessage)
	binary.LittleEndian.PutUint32(big, MaxMessage)
	if got, err := ReadMessage(bytes.NewReader(big)); err != nil || len(got) != MaxMessage {
		t.Fatalf("1 MB: %d %v", len(got), err)
	}
	hdr := make([]byte, 4)
	binary.LittleEndian.PutUint32(hdr, MaxMessage+1)
	if _, err := ReadMessage(bytes.NewReader(hdr)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	binary.LittleEndian.PutUint32(hdr, 0xFFFFFFFF)
	if _, err := ReadMessage(bytes.NewReader(hdr)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("4 GB: %v", err)
	}
	if err := WriteMessage(io.Discard, make([]byte, MaxMessage+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize write: %v", err)
	}
}

// fakeRunner records commands.
type fakeRunner struct {
	mu   sync.Mutex
	got  []command.Command
	data any
}

func (f *fakeRunner) Dispatch(_ context.Context, c command.Command) command.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, c)
	return command.Result{OK: true, Message: "ok " + c.Name, Data: f.data}
}

// serve runs a Host over in-memory pipes and returns the answers to msgs
// (sent in order), indexed by ID.
func serve(t *testing.T, h *Host, msgs ...[]byte) []Response {
	t.Helper()
	var in bytes.Buffer
	for _, m := range msgs {
		in.Write(frame(string(m)))
	}
	var out bytes.Buffer
	if err := h.Serve(context.Background(), &in, &out); err != nil {
		t.Fatalf("serve: %v", err)
	}
	var res []Response
	for {
		b, err := ReadMessage(&out)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var r Response
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		res = append(res, r)
	}
	return res
}

func mustMarshal(v any) []byte { b, _ := json.Marshal(v); return b }

func TestAllowlistAndIdentity(t *testing.T) {
	f := &fakeRunner{}
	h := &Host{Browser: "chrome", Connect: func(context.Context) (command.Runner, error) { return f, nil }, MaxInFlight: 1}
	allowedReqs := []Request{
		{ID: 1, Cmd: "probe", Args: []string{"https://huggingface.co/a/b/resolve/main/m.safetensors"}},
		{ID: 2, Cmd: "suggest", Args: []string{"https://x.test/f.zip", "f.zip"}, Flags: map[string]string{"kind": "archive"}},
		{ID: 3, Cmd: "add", Args: []string{"https://x.test/f.zip"}, Flags: map[string]string{"to": "/d", "name": "f.zip", "sha256": "ab", "reason": "r", "kind": "archive", "size": "5"}},
		{ID: 4, Cmd: "mkdir", Args: []string{"New"}, Flags: map[string]string{"in": "/d"}},
		{ID: 5, Cmd: "list"}, {ID: 6, Cmd: "folders"}, {ID: 7, Cmd: "ls"}, {ID: 8, Cmd: "children", Args: []string{"/d"}},
		{ID: 9, Cmd: "status", Args: []string{"j"}}, {ID: 10, Cmd: "pause", Args: []string{"j"}}, {ID: 11, Cmd: "resume", Args: []string{"j"}},
		{ID: 12, Cmd: "cancel", Args: []string{"j"}}, {ID: 13, Cmd: "retry", Args: []string{"j"}}, {ID: 14, Cmd: "why", Args: []string{"j"}},
		{ID: 16, Cmd: "remove", Args: []string{"j"}},
		{ID: 17, Cmd: "move", Args: []string{"j", "/d"}},
		{ID: 18, Cmd: "reveal", Args: []string{"j"}},
		{ID: 15, Browser: "firefox", Cmd: "list"},
	}
	refused := []Request{
		{ID: 101, Cmd: "parent", Args: []string{"add", "/d"}},
		{ID: 102, Cmd: "power", Args: []string{"shutdown"}},
		{ID: 103, Cmd: "when-done", Args: []string{"sleep"}},
		{ID: 104, Cmd: "move", Args: []string{"j"}},
		{ID: 118, Cmd: "reveal", Args: []string{"j", "/d"}},
		{ID: 105, Cmd: "remove", Args: []string{"j", "k"}},
		{ID: 106, Cmd: "relink", Args: []string{"j", "https://x"}},
		{ID: 107, Cmd: "whoami"}, {ID: 108, Cmd: "limit"}, {ID: 109, Cmd: "disk"}, {ID: 110, Cmd: "verify", Args: []string{"j"}},
		{ID: 111, Cmd: "add", Args: []string{"https://x"}, Flags: map[string]string{"dup": "copy"}},
		{ID: 112, Cmd: "add", Args: []string{"https://x"}, Flags: map[string]string{"resume-mode": "restart"}},
		{ID: 113, Cmd: "add"},
		{ID: 114, Cmd: "probe", Args: []string{"a", "b"}},
		{ID: 115, Cmd: "list", Browser: "owner"},
		{ID: 116, Cmd: "probe", Args: []string{strings.Repeat("a", 9000)}},
		{ID: 117, Cmd: "PROBE", Args: []string{"x"}},
	}
	var msgs [][]byte
	for _, r := range append(allowedReqs, refused...) {
		msgs = append(msgs, mustMarshal(r))
	}
	// Unknown fields (e.g. an attempt to pass an identity) and junk.
	msgs = append(msgs, []byte(`{"id":200,"cmd":"list","identity":{"id":"cli:me","role":"owner"}}`), []byte(`not json`))
	res := serve(t, h, msgs...)
	if len(res) != len(msgs) {
		t.Fatalf("%d answers for %d messages", len(res), len(msgs))
	}
	byID := map[int64]Response{}
	for _, r := range res {
		byID[r.ID] = r
	}
	for _, r := range allowedReqs {
		if !byID[r.ID].OK {
			t.Errorf("%s refused: %+v", r.Cmd, byID[r.ID])
		}
	}
	for _, r := range refused {
		if byID[r.ID].OK {
			t.Errorf("%s allowed: %+v", r.Cmd, byID[r.ID])
		}
	}
	if len(f.got) != len(allowedReqs) {
		t.Fatalf("runner got %d commands, want %d", len(f.got), len(allowedReqs))
	}
	for i, c := range f.got {
		want := command.Identity{ID: "browser:chrome", Via: "browser", Role: command.RoleUser}
		if i == len(f.got)-1 {
			want.ID = "browser:firefox"
		}
		if c.Identity != want {
			t.Fatalf("%s ran as %+v", c.Name, c.Identity)
		}
	}
	if !reflect.DeepEqual(f.got[2].Flags, allowedReqs[2].Flags) {
		t.Fatalf("add flags: %v", f.got[2].Flags)
	}
	if Identity("owner").Role != command.RoleUser || Identity("").ID != "browser:chrome" {
		t.Fatal("Identity must always be a user")
	}
}

func TestOversizeMessageAndAnswer(t *testing.T) {
	// An answer over 1 MB becomes an error answer.
	f := &fakeRunner{data: strings.Repeat("x", MaxMessage)}
	h := &Host{Connect: func(context.Context) (command.Runner, error) { return f, nil }}
	res := serve(t, h, mustMarshal(Request{ID: 4, Cmd: "list"}))
	if len(res) != 1 || res[0].OK || res[0].ID != 4 || !strings.Contains(res[0].Message, "too large") {
		t.Fatalf("big answer: %+v", res)
	}
	// A message over 1 MB gets an error answer and ends the connection.
	hdr := make([]byte, 4)
	binary.LittleEndian.PutUint32(hdr, MaxMessage+10)
	var out bytes.Buffer
	err := h.Serve(context.Background(), io.MultiReader(bytes.NewReader(hdr), strings.NewReader(strings.Repeat("x", 100))), &out)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	b, _ := ReadMessage(&out)
	if !strings.Contains(string(b), "too large") {
		t.Fatalf("answer: %s", b)
	}
}

// fakeService is a Service whose health can fail.
type fakeService struct {
	fakeRunner
	dead   bool
	closed bool
}

func (s *fakeService) Health(context.Context) (api.Health, error) {
	if s.dead {
		return api.Health{}, errors.New("gone")
	}
	return api.Health{}, nil
}
func (s *fakeService) Close() { s.closed = true }

func TestAutoStart(t *testing.T) {
	var svc atomic.Pointer[fakeService]
	var starts, finds atomic.Int32
	c := &Connector{
		Find: func() (Service, error) {
			finds.Add(1)
			if s := svc.Load(); s != nil {
				return s, nil
			}
			return nil, client.ErrNotRunning
		},
		Start: func() error {
			starts.Add(1)
			go func() { time.Sleep(30 * time.Millisecond); svc.Store(&fakeService{}) }()
			return nil
		},
		Poll: 10 * time.Millisecond, Wait: 2 * time.Second,
	}
	// Not running: started once, then found.
	if r, err := c.Connect(context.Background()); err != nil || r != svc.Load() || starts.Load() != 1 {
		t.Fatalf("connect: %v %v starts=%d", r, err, starts.Load())
	}
	// Cached while healthy.
	before := finds.Load()
	if _, err := c.Connect(context.Background()); err != nil || finds.Load() != before {
		t.Fatalf("cache: %v finds %d->%d", err, before, finds.Load())
	}
	// The service restarted: the stale connection is dropped and found again.
	old := svc.Load()
	old.dead = true
	svc.Store(&fakeService{})
	if r, err := c.Connect(context.Background()); err != nil || r != svc.Load() || !old.closed || starts.Load() != 1 {
		t.Fatalf("reconnect: %v %v closed=%v starts=%d", r, err, old.closed, starts.Load())
	}

	// Start fails, or the service never comes up: a clear error.
	for _, start := range []func() error{
		func() error { return errors.New("exec failed") },
		func() error { return nil },
	} {
		c := &Connector{Find: func() (Service, error) { return nil, client.ErrNotRunning }, Start: start, Poll: 5 * time.Millisecond, Wait: 50 * time.Millisecond}
		if _, err := c.Connect(context.Background()); !errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), "rdl serve --install") {
			t.Fatalf("not running: %v", err)
		}
	}
	// A service that answers but refuses us is reported as is.
	c = &Connector{Find: func() (Service, error) { return nil, &client.APIError{Status: 403, Message: "no"} }, Start: func() error { t.Fatal("must not start"); return nil }}
	if _, err := c.Connect(context.Background()); err == nil || errors.Is(err, ErrNotRunning) {
		t.Fatalf("refused: %v", err)
	}
}

// TestStartDetached starts a real detached process (this test binary,
// running no tests) on every OS: the Windows creation flags and the Unix
// session are accepted, and the child writes nothing to our stdout.
func TestStartDetached(t *testing.T) {
	if os.Getenv("RDL_DETACH_CHILD") != "" {
		os.WriteFile(os.Getenv("RDL_DETACH_CHILD"), []byte("ran"), 0o644)
		os.Exit(0)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "child")
	t.Setenv("RDL_DETACH_CHILD", marker)
	if err := StartDetached(exe, "-test.run=^TestStartDetached$"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if b, err := os.ReadFile(marker); err == nil && string(b) == "ran" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("detached child did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := StartDetached(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing executable started")
	}
}

func TestLaunchedByBrowser(t *testing.T) {
	cases := []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"chrome-extension://" + ChromeExtensionID + "/"}, "chrome", true},
		{[]string{"chrome-extension://" + ChromeExtensionID + "/", "--parent-window=6620"}, "chrome", true},
		{[]string{"/home/u/.mozilla/native-messaging-hosts/com.lintlab.rdl.json", FirefoxID}, "firefox", true},
		{[]string{`C:\Users\u\AppData\Roaming\rdl\browser\com.lintlab.rdl.firefox.JSON`, FirefoxID}, "firefox", true},
		{[]string{"/x/manifest.json", "other@ext"}, "", false},
		{[]string{"get", "chrome-extension://x"}, "", false},
		{[]string{"native-host"}, "", false},
		{nil, "", false},
	}
	for _, c := range cases {
		got, ok := LaunchedByBrowser(c.args)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.args, got, ok)
		}
	}
}

// TestExtensionIDMatchesKey: the public key in the extension's manifest
// gives exactly ChromeExtensionID (Chrome: first 128 bits of the SHA-256
// of the key, hex digits 0-f written as a-p).
func TestExtensionIDMatchesKey(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "extension", "src", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	der, err := base64.StdEncoding.DecodeString(m.Key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	id := make([]byte, 0, 32)
	for _, x := range sum[:16] {
		id = append(id, 'a'+x>>4, 'a'+x&15)
	}
	if string(id) != ChromeExtensionID || !ValidExtensionID(string(id)) {
		t.Fatalf("key gives %s, constant is %s", id, ChromeExtensionID)
	}
}

// eventRunner is a fakeRunner with an event stream.
type eventRunner struct {
	fakeRunner
	as     atomic.Value
	events []engine.Event
}

func (e *eventRunner) EventsAs(ctx context.Context, as command.Identity, fn func(engine.Event)) error {
	e.as.Store(as)
	for _, ev := range e.events {
		fn(ev)
	}
	<-ctx.Done()
	return nil
}

func TestWatchPushesChangesNotProgress(t *testing.T) {
	er := &eventRunner{events: []engine.Event{
		{Type: engine.EvProgress}, {Type: engine.EvProgress}, {Type: engine.EvState}, {Type: engine.EvProgress}, {Type: engine.EvDone},
	}}
	h := &Host{Connect: func(context.Context) (command.Runner, error) { return er, nil }, Browser: "firefox"}
	inR, inW := io.Pipe()
	var out bytes.Buffer
	var omu sync.Mutex
	done := make(chan error, 1)
	go func() { done <- h.Serve(context.Background(), inR, &lockedWriter{&omu, &out}) }()
	inW.Write(frame(`{"id":1,"cmd":"watch"}`))
	inW.Write(frame(`{"id":2,"cmd":"watch"}`)) // a second watch does not start another stream
	deadline := time.Now().Add(3 * time.Second)
	var res []Response
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		omu.Lock()
		rd := bytes.NewReader(out.Bytes())
		omu.Unlock()
		res = res[:0]
		for {
			b, err := ReadMessage(rd)
			if err != nil {
				break
			}
			var r Response
			json.Unmarshal(b, &r)
			res = append(res, r)
		}
		if len(res) >= 4 {
			break
		}
	}
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ev, acks := 0, 0
	for _, r := range res {
		if r.Event == "changed" {
			ev++
		} else if r.OK {
			acks++
		}
	}
	if ev != 2 || acks != 2 {
		t.Fatalf("want 2 changed events (state, done; no progress) and 2 acks: %+v", res)
	}
	if id, _ := er.as.Load().(command.Identity); id.ID != "browser:firefox" || id.Role != command.RoleUser {
		t.Fatalf("stream identity %+v", id)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
