package command

import (
	"context"
	"encoding/base64"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// nopClient accepts torrents and reports them as downloading.
type nopClient struct {
	mu      sync.Mutex
	have    map[string]bool
	removed map[string]bool
}

func (c *nopClient) Name() string                { return "FakeClient" }
func (c *nopClient) Check(context.Context) error { return nil }
func (c *nopClient) Add(_ context.Context, s torrent.Source, _ string) (string, error) {
	h, err := s.Hash()
	c.mu.Lock()
	c.have[h] = true
	c.mu.Unlock()
	return h, err
}
func (c *nopClient) Status(_ context.Context, h string) (*torrent.Progress, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.have[h] {
		return nil, torrent.ErrNotFound
	}
	return &torrent.Progress{Total: 10, State: torrent.StateDownloading}, nil
}
func (c *nopClient) Files(context.Context, string) ([]torrent.File, error) { return nil, nil }
func (c *nopClient) Pause(context.Context, string) error                   { return nil }
func (c *nopClient) Resume(context.Context, string) error                  { return nil }
func (c *nopClient) Remove(_ context.Context, h string, del bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.have, h)
	c.removed[h] = del
	return nil
}

func torrentSetup(t *testing.T, client torrent.Client) *Dispatcher {
	root, _ := policy.RealPath(t.TempDir())
	j, _ := state.OpenJournal(filepath.Join(t.TempDir(), "jobs"))
	up := &policy.URLPolicy{AllowPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	paths := &policy.PathPolicy{Roots: []string{root}}
	m, err := engine.New(engine.Options{URLPolicy: up, Paths: paths, Journal: j, Disk: &policy.DiskGuard{}, Torrent: client, TorrentPoll: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	m.Start()
	t.Cleanup(m.Close)
	return &Dispatcher{M: m, Paths: paths, URLs: up, Places: places.Open(filepath.Join(t.TempDir(), places.FileName))}
}

const magnet = "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=Linux+ISO"

var (
	owner    = Identity{ID: "cli:me", Via: "cli", Role: RoleOwner}
	webOwner = Identity{ID: "web:owner", Via: "web", Role: RoleOwner}
	tgUser   = Identity{ID: "telegram:1", Via: "telegram", Role: RoleUser}
	agent    = Identity{ID: "mcp:a", Via: "mcp", Role: RoleAgent}
)

func TestTorrentRefusedWithoutClient(t *testing.T) {
	d := torrentSetup(t, nil)
	r := d.Dispatch(context.Background(), Command{Name: "add", Args: []string{magnet}, Identity: owner})
	if r.OK || !strings.Contains(r.Message, "torrent setup") {
		t.Fatalf("%v %s", r.OK, r.Message)
	}
	if r := d.Dispatch(context.Background(), Command{Name: "probe", Args: []string{magnet}, Identity: owner}); r.OK {
		t.Fatal("probe of a magnet without a client")
	}
}

func TestTorrentRemoteAdd(t *testing.T) {
	c := &nopClient{have: map[string]bool{}, removed: map[string]bool{}}
	d := torrentSetup(t, c)
	ctx := context.Background()
	// torrent.remote false: only the owner at the PC's command line.
	for _, id := range []Identity{webOwner, tgUser, agent} {
		for _, name := range []string{"add", "probe"} {
			r := d.Dispatch(ctx, Command{Name: name, Args: []string{magnet}, Identity: id})
			if r.OK || !strings.Contains(r.Message, ErrTorrentRemote.Error()) {
				t.Errorf("%s %s: %v %s", id.ID, name, r.OK, r.Message)
			}
		}
		r := d.Dispatch(ctx, Command{Name: "add", Args: []string{"https://example.com/x"}, Flags: map[string]string{"as": "torrent"}, Identity: id})
		if r.OK {
			t.Errorf("%s: --as torrent accepted", id.ID)
		}
	}
	r := d.Dispatch(ctx, Command{Name: "add", Args: []string{magnet}, Identity: owner})
	if !r.OK {
		t.Fatal(r.Message)
	}
	job := r.Data.(*state.Job)
	if job.Kind != "torrent" || !strings.Contains(r.Message, "FakeClient") {
		t.Fatalf("%+v %s", job, r.Message)
	}

	// A local .torrent file only from the PC, even with torrent.remote true.
	d.TorrentRemote = true
	tf := torrent.Encode(torrent.Dict{"info": torrent.Dict{"name": "x", "length": int64(5), "piece length": int64(16384), "pieces": strings.Repeat("p", 20)}})
	enc := base64.StdEncoding.EncodeToString(tf)
	r = d.Dispatch(ctx, Command{Name: "add", Args: []string{"/home/x/a.torrent"}, Flags: map[string]string{"torrent-data": enc}, Identity: tgUser})
	if r.OK {
		t.Fatal("remote user sent a local .torrent file")
	}
	r = d.Dispatch(ctx, Command{Name: "add", Args: []string{"/home/x/a.torrent"}, Flags: map[string]string{"torrent-data": enc}, Identity: owner})
	if !r.OK {
		t.Fatal(r.Message)
	}
	// With torrent.remote true, a Telegram user may add a magnet.
	other := "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20)
	r = d.Dispatch(ctx, Command{Name: "add", Args: []string{other}, Identity: tgUser})
	if !r.OK {
		t.Fatal(r.Message)
	}
	tj := r.Data.(*state.Job)
	// Only the owner may delete a torrent's data on cancel.
	r = d.Dispatch(ctx, Command{Name: "cancel", Args: []string{tj.ID}, Flags: map[string]string{"delete-data": "yes"}, Identity: tgUser})
	if r.OK {
		t.Fatal("user deleted torrent data")
	}
	r = d.Dispatch(ctx, Command{Name: "cancel", Args: []string{tj.ID}, Identity: tgUser})
	if !r.OK {
		t.Fatal(r.Message)
	}
}

// Smart destinations learn torrent folders like any other.
func TestTorrentLearnsFolder(t *testing.T) {
	c := &nopClient{have: map[string]bool{}, removed: map[string]bool{}}
	d := torrentSetup(t, c)
	ctx := context.Background()
	sub, err := d.Paths.Mkdir("", "Linux")
	if err != nil {
		t.Fatal(err)
	}
	r := d.Dispatch(ctx, Command{Name: "add", Args: []string{magnet}, Flags: map[string]string{"to": sub}, Identity: owner})
	if !r.OK {
		t.Fatal(r.Message)
	}
	r = d.Dispatch(ctx, Command{Name: "suggest", Args: []string{"magnet:?xt=urn:btih:" + strings.Repeat("cd", 20) + "&dn=other.iso"}, Identity: owner})
	if !r.OK {
		t.Fatal(r.Message)
	}
	s := r.Data.([]places.Suggestion)
	if len(s) == 0 || s[0].Path != sub {
		t.Fatalf("suggestions %+v, want %s first", s, sub)
	}
}
