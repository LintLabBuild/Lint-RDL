package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// fakeClient is an in-memory torrent client.
type fakeClient struct {
	mu       sync.Mutex
	t        map[string]*fakeT
	adds     int
	calls    int
	down     error // every call fails with this
	removed  map[string]bool
	autoStep int64 // bytes added per Status call
}

type fakeT struct {
	dir, name   string
	done, total int64
	paused      bool
	stalled     bool // client reports no speed
}

func newFakeClient() *fakeClient {
	return &fakeClient{t: map[string]*fakeT{}, removed: map[string]bool{}}
}

func (f *fakeClient) Name() string { return "FakeTorrent" }
func (f *fakeClient) Check(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.down
}
func (f *fakeClient) Add(_ context.Context, src torrent.Source, dir string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down != nil {
		return "", f.down
	}
	f.adds++
	ft := &fakeT{dir: dir, total: 1000, name: "from-magnet"}
	var h string
	if src.Magnet != "" {
		m, err := torrent.ParseMagnet(src.Magnet)
		if err != nil {
			return "", err
		}
		h = m.InfoHash
	} else {
		m, err := torrent.ParseTorrent(src.Torrent)
		if err != nil {
			return "", err
		}
		h, ft.name, ft.total = m.InfoHash, m.Name, m.TotalSize
	}
	f.t[h] = ft
	return h, nil
}
func (f *fakeClient) Status(_ context.Context, h string) (*torrent.Progress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down != nil {
		return nil, f.down
	}
	ft, ok := f.t[h]
	if !ok {
		return nil, torrent.ErrNotFound
	}
	if !ft.paused {
		ft.done = min(ft.total, ft.done+f.autoStep)
	}
	p := &torrent.Progress{Name: ft.name, Done: ft.done, Total: ft.total, Peers: 7, Speed: 123, State: torrent.StateDownloading}
	if ft.stalled {
		p.Speed = 0
	}
	if ft.paused {
		p.State = torrent.StatePaused
	}
	if ft.done == ft.total {
		p.Complete, p.State = true, torrent.StateSeeding
	}
	return p, nil
}
func (f *fakeClient) Files(context.Context, string) ([]torrent.File, error) {
	return []torrent.File{{Path: "a"}, {Path: "b"}}, nil
}
func (f *fakeClient) set(h string, fn func(*fakeT)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.t[h])
}
func (f *fakeClient) get(h string) *fakeT {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ft, ok := f.t[h]; ok {
		cp := *ft
		return &cp
	}
	return nil
}
func (f *fakeClient) Pause(_ context.Context, h string) error {
	f.set(h, func(t *fakeT) { t.paused = true })
	return nil
}
func (f *fakeClient) Resume(_ context.Context, h string) error {
	f.set(h, func(t *fakeT) { t.paused = false })
	return nil
}
func (f *fakeClient) Remove(_ context.Context, h string, del bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.t, h)
	f.removed[h] = del
	return nil
}

func testTorrentFile() ([]byte, *torrent.Meta) {
	b := torrent.Encode(torrent.Dict{"announce": "udp://t.example:80", "info": torrent.Dict{
		"name": "My Album", "piece length": int64(16384), "pieces": strings.Repeat("p", 40),
		"files": torrent.List{
			torrent.Dict{"length": int64(600), "path": torrent.List{"01.flac"}},
			torrent.Dict{"length": int64(400), "path": torrent.List{"02.flac"}},
		}}})
	m, _ := torrent.ParseTorrent(b)
	return b, m
}

const testMagnet = "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=Linux+ISO"

func torrentEnv(t *testing.T) (*env, *fakeClient) {
	e := newEnv(t)
	fc := newFakeClient()
	e.opts.Torrent = fc
	e.opts.TorrentPoll = 5 * time.Millisecond
	return e, fc
}

func TestTorrentOffByDefault(t *testing.T) {
	e := newEnv(t)
	m := e.manager(t)
	defer m.Close()
	b, _ := testTorrentFile()
	for _, r := range []AddRequest{{URL: testMagnet}, {URL: "x.torrent", TorrentData: b}, {URL: "https://example.com/x", As: "torrent"}} {
		if _, err := m.Add(r); !errors.Is(err, ErrTorrentOff) || !errors.Is(err, policy.ErrBlocked) {
			t.Errorf("%s: %v", r.URL, err)
		}
	}
	if _, err := m.Probe(context.Background(), testMagnet); !errors.Is(err, ErrTorrentOff) {
		t.Errorf("probe magnet: %v", err)
	}
	// Without a client a .torrent link is an ordinary small file.
	if m.IsTorrent("https://example.com/a.torrent", "", false) {
		t.Error(".torrent link treated as a torrent without a client")
	}
}

func TestTorrentJobLifecycle(t *testing.T) {
	e, fc := torrentEnv(t)
	e.opts.MaxParallel = 1
	m := e.manager(t)
	m.Start()
	defer m.Close()
	b, meta := testTorrentFile()
	job, err := m.Add(AddRequest{URL: "album.torrent", TorrentData: b, Owner: "cli:me", Via: "cli"})
	if err != nil {
		t.Fatal(err)
	}
	if job.Kind != "torrent" || job.InfoHash != meta.InfoHash || job.Name != "My Album" || job.ExpectedSize != 1000 || job.Dir != e.root {
		t.Fatalf("%+v", job)
	}
	if _, err := m.Add(AddRequest{URL: "again.torrent", TorrentData: b, AllowDuplicate: true}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("same info-hash twice: %v", err)
	}
	// A magnet runs at the same time: torrents don't take worker slots.
	mj, err := m.Add(AddRequest{URL: testMagnet})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fc.get(meta.InfoHash) != nil && fc.get(mj.InfoHash) != nil })
	if got := fc.get(meta.InfoHash); got.dir != e.root {
		t.Fatalf("client save folder %s, want %s", got.dir, e.root)
	}
	fc.set(meta.InfoHash, func(ft *fakeT) { ft.done = 300 })
	waitFor(t, func() bool { v, _ := m.Get(job.ID); return v.Downloaded == 300 && v.Peers == 7 })

	// Pause and resume map to the client.
	if err := m.Pause(job.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { v, _ := m.Get(job.ID); return v.State == state.StatePaused })
	if !fc.get(meta.InfoHash).paused {
		t.Fatal("not paused in the client")
	}
	if err := m.Resume(job.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !fc.get(meta.InfoHash).paused })

	fc.set(meta.InfoHash, func(ft *fakeT) { ft.done = ft.total })
	v := waitDone(t, m, job.ID, 5*time.Second)
	if v.State != state.StateDone || v.FinalPath != filepath.Join(e.root, "My Album") || v.Downloaded != 1000 || v.SHA256 != "" {
		t.Fatalf("%+v", v)
	}
	if _, _, err := m.Verify(context.Background(), job.ID); err == nil {
		t.Fatal("verify of a torrent should explain the client checked it")
	}
	if _, err := m.Move(job.ID, e.root, ""); err == nil {
		t.Fatal("move of a torrent accepted")
	}
	if fc.get(meta.InfoHash) == nil {
		t.Fatal("finished torrent removed from the client (seeding is the client's business)")
	}

	// Cancel removes the magnet from the client and keeps its data.
	if err := m.Cancel(mj.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { v, _ := m.Get(mj.ID); return v.State == state.StateCancelled })
	if del, ok := fc.removed[mj.InfoHash]; !ok || del {
		t.Fatalf("removed=%v deleteData=%v", ok, del)
	}
	// The journal never shows the .torrent bytes to interfaces.
	if v.TorrentFile != nil {
		t.Fatal("torrent bytes in the view")
	}
}

func TestTorrentCancelDeleteData(t *testing.T) {
	e, fc := torrentEnv(t)
	m := e.manager(t)
	m.Start()
	defer m.Close()
	j, err := m.Add(AddRequest{URL: testMagnet})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fc.get(j.InfoHash) != nil })
	if err := m.CancelTorrent(j.ID, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { v, _ := m.Get(j.ID); return v.State == state.StateCancelled })
	if !fc.removed[j.InfoHash] {
		t.Fatal("deleteData not passed")
	}
}

func TestTorrentClientDownBacksOff(t *testing.T) {
	e, fc := torrentEnv(t)
	e.opts.Backoff = []time.Duration{100 * time.Millisecond}
	fc.down = errors.New("connection refused")
	m := e.manager(t)
	m.Start()
	defer m.Close()
	j, err := m.Add(AddRequest{URL: testMagnet})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		v, _ := m.Get(j.ID)
		return v.State == state.StateRetrying && strings.Contains(v.Error, "connection refused")
	})
	fc.mu.Lock()
	start := fc.calls
	fc.mu.Unlock()
	time.Sleep(500 * time.Millisecond)
	fc.mu.Lock()
	calls := fc.calls - start
	fc.down = nil
	fc.mu.Unlock()
	// One call per 100 ms back-off: about 5. Spinning would be thousands.
	if calls > 12 {
		t.Fatalf("%d calls in 500 ms: spinning instead of backing off", calls)
	}
	// The client comes back: the job goes on by itself.
	waitFor(t, func() bool { return fc.get(j.InfoHash) != nil })
}

func TestTorrentWrongPasswordFails(t *testing.T) {
	e, fc := torrentEnv(t)
	fc.down = torrent.ErrAuth
	m := e.manager(t)
	m.Start()
	defer m.Close()
	j, _ := m.Add(AddRequest{URL: testMagnet})
	v := waitDone(t, m, j.ID, 5*time.Second)
	if v.State != state.StateFailed || !strings.Contains(v.Error, "password") {
		t.Fatalf("%s %q", v.State, v.Error)
	}
}

func TestTorrentReattachAfterRestart(t *testing.T) {
	e, fc := torrentEnv(t)
	m := e.manager(t)
	m.Start()
	j, err := m.Add(AddRequest{URL: testMagnet})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { v, _ := m.Get(j.ID); return v.TorrentAdded && v.State == state.StateRunning })
	m.Close()

	// The client keeps downloading while rdl is stopped.
	fc.set(j.InfoHash, func(ft *fakeT) { ft.done = 500 })
	m2 := e.manager(t)
	m2.Start()
	defer m2.Close()
	waitFor(t, func() bool { v, _ := m2.Get(j.ID); return v.Downloaded == 500 })
	fc.set(j.InfoHash, func(ft *fakeT) { ft.done = ft.total })
	v := waitDone(t, m2, j.ID, 5*time.Second)
	if v.State != state.StateDone || fc.adds != 1 {
		t.Fatalf("state %s, handed over %d times (want 1: re-attached by info-hash)", v.State, fc.adds)
	}
	if v.Name != "from-magnet" {
		t.Fatalf("name from the client: %q", v.Name)
	}
}

func TestTorrentRemovedInClient(t *testing.T) {
	e, fc := torrentEnv(t)
	m := e.manager(t)
	m.Start()
	defer m.Close()
	j, _ := m.Add(AddRequest{URL: testMagnet})
	waitFor(t, func() bool { return fc.get(j.InfoHash) != nil })
	fc.Remove(context.Background(), j.InfoHash, false)
	v := waitDone(t, m, j.ID, 5*time.Second)
	if v.State != state.StateFailed || !strings.Contains(v.Error, "no longer has") {
		t.Fatalf("%s %q", v.State, v.Error)
	}
	// Retry hands it over again.
	if err := m.Retry(j.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fc.get(j.InfoHash) != nil })
}

func TestTorrentSaveFolderPolicy(t *testing.T) {
	e, _ := torrentEnv(t)
	m := e.manager(t)
	defer m.Close()
	if _, err := m.Add(AddRequest{URL: testMagnet, Dir: t.TempDir()}); !errors.Is(err, policy.ErrPathBlocked) {
		t.Fatalf("folder outside the save folders: %v", err)
	}
	for _, bad := range []string{"magnet:?dn=x", "magnet:?xt=urn:btih:123"} {
		if _, err := m.Add(AddRequest{URL: bad}); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if _, err := m.Add(AddRequest{URL: "x.torrent", TorrentData: []byte("d4:infodee")}); err == nil {
		t.Error("broken .torrent accepted")
	}
}

// A .torrent link is fetched through the normal policy-checked client,
// and probe shows the file list before anything starts.
func TestTorrentLinkFetchAndProbe(t *testing.T) {
	b, meta := testTorrentFile()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		w.Write(b)
	}))
	defer srv.Close()
	e, fc := torrentEnv(t)
	m := e.manager(t)
	m.Start()
	defer m.Close()
	p, err := m.Probe(context.Background(), srv.URL+"/dl?id=1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "torrent" || p.Torrent == nil || p.Torrent.InfoHash != meta.InfoHash || p.Contents == nil || p.Contents.Files != 2 ||
		p.Contents.Entries[0].Name != "01.flac" || p.Size != 1000 || !strings.Contains(p.Verdict, "FakeTorrent") {
		t.Fatalf("%+v", p)
	}
	j, err := m.Add(AddRequest{URL: srv.URL + "/dl?id=1", As: "torrent"})
	if err != nil {
		t.Fatal(err)
	}
	if j.InfoHash != meta.InfoHash || j.URL != srv.URL+"/dl?id=1" {
		t.Fatalf("%+v", j)
	}
	waitFor(t, func() bool { return fc.get(meta.InfoHash) != nil })

	pm, err := m.Probe(context.Background(), testMagnet)
	if err != nil || pm.Torrent == nil || !pm.Torrent.Magnet || pm.Torrent.Name != "Linux ISO" {
		t.Fatalf("magnet probe: %v %+v", err, pm)
	}
	// The policy still applies to .torrent links: a private address is refused.
	e.opts.URLPolicy.AllowPrivate = nil
	if _, err := m.Add(AddRequest{URL: srv.URL + "/x.torrent"}); !errors.Is(err, policy.ErrBlocked) {
		t.Fatalf("private .torrent link: %v", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A torrent holds keep-awake only while bytes move.
func TestTorrentKeepAwakeOnlyWhileMoving(t *testing.T) {
	e, fc := torrentEnv(t)
	m := e.manager(t)
	m.Start()
	defer m.Close()
	b, meta := testTorrentFile()
	if _, err := m.Add(AddRequest{URL: "a.torrent", TorrentData: b}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fc.get(meta.InfoHash) != nil && m.KeepingAwake() })
	fc.set(meta.InfoHash, func(ft *fakeT) { ft.stalled = true })
	waitFor(t, func() bool { return !m.KeepingAwake() })
	fc.set(meta.InfoHash, func(ft *fakeT) { ft.stalled = false })
	waitFor(t, m.KeepingAwake)
}
