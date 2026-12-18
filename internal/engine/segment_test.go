package engine

import (
	"context"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/netif"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/testserver"
)

// segEnv is newEnv with small segments, so test files split well.
func segEnv(t *testing.T) *env {
	e := newEnv(t)
	e.opts.MinSegment = 16 << 10
	return e
}

// notices collects notice messages.
type notices struct {
	mu   sync.Mutex
	msgs []string
}

func (n *notices) hook(ev Event) {
	if ev.Type == EvNotice {
		n.mu.Lock()
		n.msgs = append(n.msgs, ev.Message)
		n.mu.Unlock()
	}
}

func (n *notices) has(sub string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, m := range n.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func (n *notices) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.Join(n.msgs, " | ")
}

// segRunJob downloads content from a server with opts in n segments.
func segRunJob(t *testing.T, o testserver.Options, content []byte, n int, sha bool, mod func(*env)) (JobView, *testserver.Server, *notices) {
	t.Helper()
	srv := testserver.New(content, o)
	t.Cleanup(srv.Close)
	e := segEnv(t)
	ns := &notices{}
	e.opts.OnEvent = ns.hook
	if mod != nil {
		mod(e)
	}
	m := e.manager(t)
	t.Cleanup(m.Close)
	m.Start()
	req := AddRequest{URL: srv.FileURL(), Segments: n}
	if sha {
		req.SHA256 = testserver.SHA256(content)
	}
	job, err := m.Add(req)
	if err != nil {
		t.Fatal(err)
	}
	return waitDone(t, m, job.ID, 60*time.Second), srv, ns
}

// rangeStarts returns the start offsets of every segment GET (not the
// 1-byte probe).
func rangeStarts(srv *testserver.Server) map[int64]bool {
	out := map[int64]bool{}
	for _, r := range srv.Ranges() {
		if r == "" || r == "bytes=0-0" {
			continue
		}
		a := strings.TrimPrefix(r, "bytes=")
		a = a[:strings.IndexByte(a, '-')]
		n, _ := strconv.ParseInt(a, 10, 64)
		out[n] = true
	}
	return out
}

func TestSegmentsCorrectForN1to8(t *testing.T) {
	content := testserver.Content(1<<20+12345, 7)
	for n := 1; n <= 8; n++ {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			v, srv, _ := segRunJob(t, testserver.Options{}, content, n, true, nil)
			checkFile(t, v, content)
			if !v.Verified {
				t.Fatal("expected verified")
			}
			starts := rangeStarts(srv)
			if n == 1 && len(srv.Ranges()) != 1 {
				t.Fatalf("one segment must be the plain single-stream download, got requests %v", srv.Ranges())
			}
			if n > 1 && len(starts) < n {
				t.Fatalf("expected at least %d ranges, got %v", n, srv.Ranges())
			}
			if v.Seg != nil {
				t.Fatal("segment state must be cleared when done")
			}
		})
	}
}

func TestSegmentsRandomCuts(t *testing.T) {
	content := testserver.Content(2<<20, 9)
	rng := rand.New(rand.NewSource(3))
	o := testserver.Options{PerRequest: func(n int) (bool, int64) {
		if n == 1 {
			return false, 0 // the probe
		}
		return false, 1 + rng.Int63n(96<<10)
	}}
	v, srv, _ := segRunJob(t, o, content, 4, true, nil)
	checkFile(t, v, content)
	if srv.Gets() < 20 {
		t.Fatalf("expected many cut and resumed segment requests, got %d", srv.Gets())
	}
	for _, r := range srv.Ranges() {
		if r == "" {
			t.Fatal("a segment request went out without a Range")
		}
	}
}

// TestSegmentsCrashRecovery kills the manager 20 times at random points.
// Before each restart, garbage is written into every segment after its
// last checkpoint (data that reached the disk but not the journal). The
// final SHA-256 must still match.
func TestSegmentsCrashRecovery(t *testing.T) {
	content := testserver.Content(3<<20, 11)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	e := segEnv(t)
	e.opts.SpeedLimit = 6 << 20
	rng := rand.New(rand.NewSource(5))
	m := e.manager(t)
	m.Start()
	job, err := m.Add(AddRequest{URL: srv.FileURL(), SHA256: testserver.SHA256(content), Segments: 4})
	if err != nil {
		t.Fatal(err)
	}
	segmented := 0
	for kill := 0; kill < 20; kill++ {
		time.Sleep(time.Duration(rng.Intn(60)) * time.Millisecond)
		m.Close()
		if j, err := e.journal.Load(job.ID); err == nil && j.PartPath != "" && j.State != state.StateDone {
			if j.Seg != nil {
				segmented++
				if f, err := os.OpenFile(j.PartPath, os.O_WRONLY, 0); err == nil {
					for _, p := range j.Seg.Parts {
						if n := p.End - p.Start - p.Done; n > 0 {
							junk := make([]byte, rng.Int63n(min(n, 64<<10))+1)
							for i := range junk {
								junk[i] = 0xEE
							}
							f.WriteAt(junk, p.Start+p.Done)
						}
					}
					f.Close()
				}
			}
		}
		m = e.manager(t)
		m.Start()
	}
	defer m.Close()
	v := waitDone(t, m, job.ID, 60*time.Second)
	checkFile(t, v, content)
	if segmented < 5 {
		t.Fatalf("only %d kills hit a segmented checkpoint; the test is not exercising segments", segmented)
	}
}

// TestSegmentsETagChangeRestarts: the file changes on the server while
// segments run. Every segment stops, the part restarts from 0, and the
// result is entirely the new version.
func TestSegmentsETagChangeRestarts(t *testing.T) {
	content := testserver.Content(1<<20, 13)
	o := testserver.Options{ChangeAfter: 3, Throttle: func(int64) int64 { return 2 << 20 }}
	v, srv, ns := segRunJob(t, o, content, 4, false, nil)
	checkFile(t, v, srv.CurrentContent())
	if string(srv.CurrentContent()) == string(content) {
		t.Fatal("the server's file should have changed")
	}
	if !ns.has("file changed on server") || !ns.has("restarting from 0") {
		t.Fatalf("expected a restart notice, got %s", ns)
	}
}

func TestSegmentsServerIgnoresRangesFallsBack(t *testing.T) {
	content := testserver.Content(512<<10, 15)
	v, srv, ns := segRunJob(t, testserver.Options{IgnoreRange: true}, content, 4, true, nil)
	checkFile(t, v, content)
	if !v.SegOff {
		t.Fatal("job should remember the server can't do segments")
	}
	if srv.Gets() != 2 {
		t.Fatalf("expected probe + one full request, got %d: %v", srv.Gets(), srv.Log)
	}
	if !ns.has("one connection") {
		t.Fatalf("expected a notice, got %s", ns)
	}
}

func TestSegmentsNoValidatorsFallsBack(t *testing.T) {
	content := testserver.Content(512<<10, 15)
	v, _, ns := segRunJob(t, testserver.Options{NoValidators: true}, content, 4, true, nil)
	checkFile(t, v, content)
	if !v.SegOff || !ns.has("mix two versions") {
		t.Fatalf("no ETag/Last-Modified must mean one connection; notices: %s", ns)
	}
}

func TestSegmentsWrongContentRangeFallsBack(t *testing.T) {
	content := testserver.Content(512<<10, 15)
	v, _, _ := segRunJob(t, testserver.Options{WrongContentRange: true}, content, 4, true, nil)
	// The probe asks for byte 0 and gets 1-1: no segments. The
	// single-stream path then works without ranges.
	checkFile(t, v, content)
	if !v.SegOff {
		t.Fatal("expected one connection")
	}
}

func TestSegmentsBusyServerUsesFewerConnections(t *testing.T) {
	content := testserver.Content(1<<20, 17)
	o := testserver.Options{BusyAbove: 2, Throttle: func(int64) int64 { return 4 << 20 }}
	v, srv, ns := segRunJob(t, o, content, 4, true, nil)
	checkFile(t, v, content)
	if srv.BusySent() == 0 {
		t.Fatal("the server never said busy; the test proves nothing")
	}
	if !ns.has("using 2 connection(s)") {
		t.Fatalf("expected the job to drop to 2 connections, notices: %s", ns)
	}
}

func TestSegmentsWorkStealing(t *testing.T) {
	content := testserver.Content(1<<20, 19)
	// The range starting at 0 is slow; every other range is fast.
	o := testserver.Options{Throttle: func(start int64) int64 {
		if start == 0 {
			return 256 << 10
		}
		return 0
	}}
	v, srv, _ := segRunJob(t, o, content, 2, true, nil)
	checkFile(t, v, content)
	starts := rangeStarts(srv)
	half := int64(len(content) / 2)
	extra := 0
	for s := range starts {
		if s != 0 && s != half {
			extra++
		}
	}
	if extra < 2 {
		t.Fatalf("the fast connection should have taken over parts of the slow range several times; ranges: %v", srv.Ranges())
	}
}

func TestSegmentsPauseResumeCancel(t *testing.T) {
	content := testserver.Content(2<<20, 21)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	e := segEnv(t)
	e.opts.SpeedLimit = 1 << 20
	m := e.manager(t)
	defer m.Close()
	m.Start()
	job, _ := m.Add(AddRequest{URL: srv.FileURL(), SHA256: testserver.SHA256(content), Segments: 4})
	// Wait until several connections are working and some bytes are saved.
	// A fixed sleep was flaky on slow CI runners (race detector), where the
	// segments had not started yet.
	conns := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		v, _ := m.Get(job.ID)
		if v.Conns > conns {
			conns = v.Conns
		}
		if conns >= 2 && v.Seg != nil && v.Downloaded > 0 {
			break
		}
	}
	if conns < 2 {
		t.Fatalf("expected several connections at work, got %d", conns)
	}
	if err := m.Pause(job.ID); err != nil {
		t.Fatal(err)
	}
	v := waitDone(t, m, job.ID, 5*time.Second)
	if v.State != state.StatePaused {
		t.Fatalf("state %s", v.State)
	}
	if v.Seg == nil || v.Downloaded == 0 {
		t.Fatal("paused job should keep its segment progress")
	}
	if v.Seg.HashState != nil {
		t.Fatal("views must not carry hash state")
	}
	m.SetLimit(0)
	if err := m.Resume(job.ID); err != nil {
		t.Fatal(err)
	}
	v = waitDone(t, m, job.ID, 20*time.Second)
	checkFile(t, v, content)

	job2, _ := m.Add(AddRequest{URL: srv.FileURL(), AllowDuplicate: true, Segments: 4})
	m.SetLimit(256 << 10)
	time.Sleep(300 * time.Millisecond)
	m.Cancel(job2.ID)
	v = waitDone(t, m, job2.ID, 5*time.Second)
	if v.State != state.StateCancelled {
		t.Fatalf("state %s", v.State)
	}
	if _, err := os.Stat(v.PartPath); !os.IsNotExist(err) {
		t.Fatal("part file should be deleted on cancel")
	}
}

func TestSegmentsDiskFullPausesAndResumes(t *testing.T) {
	content := testserver.Content(512<<10, 23)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	e := segEnv(t)
	var mu sync.Mutex
	free := uint64(0)
	e.opts.Disk = &policy.DiskGuard{MinFree: 1 << 20, Stat: func(string) (policy.DiskInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		return policy.DiskInfo{Free: free}, nil
	}}
	m := e.manager(t)
	defer m.Close()
	m.Start()
	job, _ := m.Add(AddRequest{URL: srv.FileURL(), Segments: 4})
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, _ := m.Get(job.ID)
		if v.State == state.StatePausedDisk {
			if v.Seg == nil {
				t.Fatal("disk pause should come from the segmented path")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never paused for disk; state %s", v.State)
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	free = 1 << 30
	mu.Unlock()
	v := waitDone(t, m, job.ID, 10*time.Second)
	checkFile(t, v, content)
	if len(rangeStarts(srv)) < 4 {
		t.Fatalf("expected a segmented download after the pause: %v", srv.Ranges())
	}
}

func TestSegmentsMaxConnectionsPerHost(t *testing.T) {
	content := testserver.Content(1<<20, 25)
	srv := testserver.New(content, testserver.Options{Throttle: func(int64) int64 { return 2 << 20 }})
	defer srv.Close()
	e := segEnv(t)
	e.opts.MaxConnsPerHost = 3
	cc := &countingTransport{base: http.DefaultTransport.(*http.Transport).Clone()}
	e.opts.Client = &http.Client{Transport: cc}
	m := e.manager(t)
	defer m.Close()
	m.Start()
	var ids []string
	for i := 0; i < 2; i++ {
		job, err := m.Add(AddRequest{URL: srv.FileURL(), AllowDuplicate: true, Segments: 4, SHA256: testserver.SHA256(content)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job.ID)
	}
	for _, id := range ids {
		checkFile(t, waitDone(t, m, id, 30*time.Second), content)
	}
	if got := cc.maxOpen(); got > 3 || got < 2 {
		t.Fatalf("max concurrent requests = %d, want 2..3 (limit 3 shared by both jobs)", got)
	}
	t.Logf("server saw up to %d at once (closed connections are noticed late)", srv.MaxConcurrent())
}

func TestSegmentsFromSingleStreamPart(t *testing.T) {
	// A job that saved part of the file with one connection continues in
	// segments, keeping that part.
	content := testserver.Content(1<<20, 27)
	srv := testserver.New(content, testserver.Options{CutEvery: 300 << 10})
	defer srv.Close()
	e := segEnv(t)
	m := e.manager(t)
	job, err := m.Add(AddRequest{URL: srv.FileURL(), SHA256: testserver.SHA256(content)})
	if err != nil {
		t.Fatal(err)
	}
	m.Start()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, _ := m.Get(job.ID); v.Written > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress")
		}
		time.Sleep(2 * time.Millisecond)
	}
	m.Close()
	j, _ := e.journal.Load(job.ID)
	have := j.Written
	j.Segments = 4
	e.journal.Save(j)
	srv.Update(func(o *testserver.Options) { o.CutEvery = 0 })
	m = e.manager(t)
	defer m.Close()
	m.Start()
	v := waitDone(t, m, job.ID, 20*time.Second)
	checkFile(t, v, content)
	for s := range rangeStarts(srv) {
		if s > 0 && s < have {
			t.Fatalf("bytes below %d were saved already but range %d was requested again", have, s)
		}
	}
}

func TestSegmentHostsConfig(t *testing.T) {
	m := &Manager{o: Options{SegmentsPerFile: 2, SegmentHosts: map[string]int{"example.com": 6, "slow.example.com": 1}}}
	cases := map[string]int{
		"https://example.com/a":          6,
		"https://cdn.example.com/a":      6,
		"https://slow.example.com/a":     1,
		"https://other.org/a":            2,
		"https://notexample.com/a":       2,
		"https://x.slow.example.com/a/b": 1,
	}
	for u, want := range cases {
		if got := m.segmentsFor(&state.Job{URL: u}); got != want {
			t.Errorf("%s: %d, want %d", u, got, want)
		}
	}
	if got := m.segmentsFor(&state.Job{URL: "https://example.com/a", Segments: 3}); got != 3 {
		t.Errorf("per-job --segments must win: %d", got)
	}
}

func TestNewSegState(t *testing.T) {
	s := newSegState(1000, 0, nil, 4, 100)
	if !s.Valid() || len(s.Parts) != 4 || s.Prefix() != 0 {
		t.Fatalf("%+v", s)
	}
	s = newSegState(1000, 300, []byte{1}, 8, 200)
	if !s.Valid() || s.Prefix() != 300 || s.Hashed != 300 || len(s.Parts) != 4 { // [0,300) + 3 parts of >= 200
		t.Fatalf("%+v", s)
	}
	s.Parts[1].Done = s.Parts[1].End - s.Parts[1].Start
	s.Parts[2].Done = 5
	if s.Prefix() != s.Parts[2].Start+5 {
		t.Fatalf("prefix %d", s.Prefix())
	}
	j := &state.Job{Seg: s}
	segToSingle(j)
	if j.Seg != nil || j.Written != s.Parts[2].Start+5 || j.HashState != nil {
		t.Fatalf("segToSingle: written %d, hash state %v", j.Written, j.HashState)
	}
}

// fakeAdapters simulates network adapters with loopback source addresses.
func fakeAdapters(addrs ...string) func() ([]netif.Iface, error) {
	return func() ([]netif.Iface, error) {
		var out []netif.Iface
		for _, a := range addrs {
			out = append(out, netif.Iface{Name: "lo", Index: 1, Up: true, Addrs: []netip.Addr{netip.MustParseAddr(a)}})
		}
		return out, nil
	}
}

// TestSegmentsSpreadOverAdapters simulates two network adapters with two
// loopback source addresses: segments must use both.
func TestSegmentsSpreadOverAdapters(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("127.0.0.2 as a source address is a Linux loopback feature")
	}
	content := testserver.Content(1<<20, 29)
	o := testserver.Options{Throttle: func(int64) int64 { return 4 << 20 }}
	v, srv, _ := segRunJob(t, o, content, 4, true, func(e *env) {
		e.opts.Adapters = fakeAdapters("127.0.0.1", "127.0.0.2")
		e.opts.Warn = func(string) {}
	})
	checkFile(t, v, content)
	p := srv.Peers()
	if p["127.0.0.1"] == 0 || p["127.0.0.2"] == 0 {
		t.Fatalf("segments should come over both adapters: %v", p)
	}
}

// TestSegmentsDropFailingAdapter: one "adapter" can't connect at all
// (its source address isn't on this computer); its ranges move to the
// working one and the download completes.
//
// No timing: the server holds every data reply (Gate) until the drop notice
// has been sent, so the download cannot finish before the failing adapter
// has used up its tries.
func TestSegmentsDropFailingAdapter(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses loopback source addresses")
	}
	content := testserver.Content(1<<20, 31)
	gate := make(chan struct{})
	var once sync.Once
	o := testserver.Options{Gate: gate}
	v, srv, ns := segRunJob(t, o, content, 4, true, func(e *env) {
		e.opts.Adapters = fakeAdapters("127.0.0.2", "192.0.2.1")
		e.opts.Warn = func(string) {}
		record := e.opts.OnEvent
		e.opts.OnEvent = func(ev Event) {
			record(ev)
			if ev.Type == EvNotice && strings.Contains(ev.Message, "network adapter lo (192.0.2.1) failed") {
				once.Do(func() { close(gate) })
			}
		}
	})
	checkFile(t, v, content)
	if p := srv.Peers(); p["192.0.2.1"] != 0 || p["127.0.0.2"] == 0 {
		t.Fatalf("peers: %v", p)
	}
	if !ns.has("network adapter lo (192.0.2.1) failed") {
		t.Fatalf("expected the failing adapter to be dropped, notices: %s", ns)
	}
}

func TestSegmentsAdapterSelectionErrorRetries(t *testing.T) {
	content := testserver.Content(256<<10, 33)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	e := segEnv(t)
	e.opts.Adapters = func() ([]netif.Iface, error) {
		return nil, context.DeadlineExceeded
	}
	e.opts.MaxAttempts = 2
	m := e.manager(t)
	defer m.Close()
	m.Start()
	job, _ := m.Add(AddRequest{URL: srv.FileURL(), Segments: 2})
	v := waitDone(t, m, job.ID, 10*time.Second)
	if v.State != state.StateFailed || srv.Gets() != 0 {
		t.Fatalf("no adapter: nothing may be sent; state %s, gets %d", v.State, srv.Gets())
	}
}

// countingTransport counts requests whose reply body is still open.
type countingTransport struct {
	base      http.RoundTripper
	mu        sync.Mutex
	open, max int
}

func (c *countingTransport) maxOpen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.max
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.open++
	c.max = max(c.max, c.open)
	c.mu.Unlock()
	resp, err := c.base.RoundTrip(r)
	if err != nil {
		c.done()
		return nil, err
	}
	resp.Body = &countedBody{ReadCloser: resp.Body, c: c}
	return resp, nil
}

func (c *countingTransport) done() {
	c.mu.Lock()
	c.open--
	c.mu.Unlock()
}

type countedBody struct {
	io.ReadCloser
	c    *countingTransport
	once sync.Once
}

func (b *countedBody) Close() error {
	b.once.Do(b.c.done)
	return b.ReadCloser.Close()
}

// TestSegmentsChangedRestartDoesNotLoop: a server that answers the 1-byte
// probe correctly but 416 to every other range (a broken CDN edge, or one
// whose nodes disagree) must not make the job restart in segments forever,
// re-downloading the file each time without any wait. After one
// "changed" restart the job continues with one connection.
func TestSegmentsChangedRestartDoesNotLoop(t *testing.T) {
	content := testserver.Content(1<<20, 35)
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		switch rg := r.Header.Get("Range"); rg {
		case "":
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Write(content)
		case "bytes=0-0":
			w.Header().Set("Content-Range", "bytes 0-0/"+strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(content[:1])
		default:
			w.Header().Set("Content-Range", "bytes */"+strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}
	}))
	defer srv.Close()
	e := segEnv(t)
	ns := &notices{}
	e.opts.OnEvent = ns.hook
	m := e.manager(t)
	defer m.Close()
	m.Start()
	job, err := m.Add(AddRequest{URL: srv.URL + "/file.bin", Segments: 4, SHA256: testserver.SHA256(content)})
	if err != nil {
		t.Fatal(err)
	}
	v := waitDone(t, m, job.ID, 10*time.Second)
	checkFile(t, v, content)
	mu.Lock()
	n := gets
	mu.Unlock()
	if n > 20 {
		t.Fatalf("%d requests: the job kept restarting in segments", n)
	}
	if !ns.has("restarting from 0") {
		t.Fatalf("expected a restart notice, got %s", ns)
	}
}

// TestSegmentsJournalWrittenIsInOrderPrefix: while a job is segmented,
// the journal's `written` (which every other path, and an older rdl that
// knows nothing about segments, reads as "bytes 0..written are on disk")
// must be the in-order durable prefix, not the sum of scattered segments.
// Here an older rdl is simulated by dropping the segment state and
// continuing with one connection, without a known SHA-256: the file must
// still be exactly right.
func TestSegmentsJournalWrittenIsInOrderPrefix(t *testing.T) {
	content := testserver.Content(2<<20, 37)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	e := segEnv(t)
	e.opts.SpeedLimit = 1 << 20
	m := e.manager(t)
	m.Start()
	job, err := m.Add(AddRequest{URL: srv.FileURL(), Segments: 4})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		// Load can fail for a moment on Windows while the journal file
		// is being replaced.
		if j, err := e.journal.Load(job.ID); err == nil && j.Seg != nil && j.Seg.DoneBytes() > j.Seg.Prefix() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no out-of-order segment progress reached the journal")
		}
		time.Sleep(5 * time.Millisecond)
	}
	m.Close()
	j, err := e.journal.Load(job.ID)
	if err != nil || j.Seg == nil {
		t.Fatalf("after close: %v, seg %v", err, j)
	}
	if j.Written != j.Seg.Prefix() {
		t.Fatalf("journal written = %d, but only [0, %d) is on disk in order (segments hold %d)", j.Written, j.Seg.Prefix(), j.Seg.DoneBytes())
	}
	if v, _ := func() (JobView, error) { m2 := e.manager(t); defer m2.Close(); return m2.Get(job.ID) }(); v.Downloaded != j.Seg.DoneBytes() {
		t.Fatalf("a paused segmented job should show all saved bytes: %d, want %d", v.Downloaded, j.Seg.DoneBytes())
	}
	j.Seg, j.Segments, j.HashState = nil, 0, nil // what an older rdl sees
	e.journal.Save(j)
	e.opts.SpeedLimit = 0
	m = e.manager(t)
	defer m.Close()
	m.Start()
	checkFile(t, waitDone(t, m, job.ID, 20*time.Second), content)
}

// Each range request is capped (MaxRequest), so a connection gives its
// host slot back often; the file is still complete and correct.
func TestSegmentsRequestsAreCapped(t *testing.T) {
	content := testserver.Content(1<<20+777, 31)
	const capB = 100 << 10
	for _, n := range []int{2, 4} {
		v, srv, _ := segRunJob(t, testserver.Options{}, content, n, true, func(e *env) { e.opts.MaxRequest = capB })
		checkFile(t, v, content)
		count := 0
		for _, r := range srv.Ranges() {
			r = strings.TrimPrefix(r, "bytes=")
			a, b, ok := strings.Cut(r, "-")
			if !ok || b == "" {
				continue
			}
			x, _ := strconv.ParseInt(a, 10, 64)
			y, _ := strconv.ParseInt(b, 10, 64)
			if y-x+1 > capB {
				t.Errorf("n=%d: request %s is bigger than the cap", n, r)
			}
			count++
		}
		if count < len(content)/capB {
			t.Errorf("n=%d: only %d ranged requests", n, count)
		}
	}
}
