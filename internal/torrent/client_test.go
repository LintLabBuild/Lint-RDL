package torrent

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const testSecret = "s3cret-Pa55word!"

type fakeServer struct {
	kind  string
	url   string
	user  string
	store *store
}

func fakes(t *testing.T) []fakeServer {
	qb := newFakeQB(t, "admin", testSecret)
	tr := newFakeTR(t, "rdl", testSecret)
	a2 := newFakeAria2(t, testSecret)
	return []fakeServer{
		{KindQBittorrent, qb.srv.URL, "admin", qb.store},
		{KindTransmission, tr.srv.URL + "/transmission/rpc", "rdl", tr.store},
		{KindAria2, a2.srv.URL + "/jsonrpc", "", a2.store},
	}
}

func testTorrent() ([]byte, *Meta) {
	top, _ := multiFile()
	b := Encode(top)
	m, _ := ParseTorrent(b)
	return b, m
}

func TestAdaptersFullCycle(t *testing.T) {
	ctx := context.Background()
	for _, f := range fakes(t) {
		t.Run(f.kind, func(t *testing.T) {
			c, err := New(Config{Kind: f.kind, URL: f.url, User: f.user, Secret: testSecret})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Check(ctx); err != nil {
				t.Fatalf("check: %v", err)
			}
			b, meta := testTorrent()
			dir := t.TempDir()
			hash, err := c.Add(ctx, Source{Torrent: b}, dir)
			if err != nil || hash != meta.InfoHash {
				t.Fatalf("add: %v %s", err, hash)
			}
			if got := f.store.get(hash); got == nil || got.dir != dir {
				t.Fatalf("client got %+v, want save folder %s", got, dir)
			}
			p, err := c.Status(ctx, hash)
			if err != nil || p.Complete || p.Total != meta.TotalSize || p.Done != 0 || p.Name != "album" {
				t.Fatalf("status: %v %+v", err, p)
			}
			f.store.step(hash, 100)
			p, _ = c.Status(ctx, hash)
			if p.Done != 100 || p.Complete || p.Peers == 0 {
				t.Fatalf("partial: %+v", p)
			}
			if err := c.Pause(ctx, hash); err != nil {
				t.Fatal(err)
			}
			if p, _ = c.Status(ctx, hash); p.State != StatePaused || !f.store.get(hash).paused {
				t.Fatalf("paused: %+v", p)
			}
			if err := c.Resume(ctx, hash); err != nil {
				t.Fatal(err)
			}
			f.store.step(hash, 1000)
			p, _ = c.Status(ctx, hash)
			if !p.Complete || p.Done != p.Total || (p.State != StateSeeding && p.State != StateComplete) {
				t.Fatalf("complete: %+v", p)
			}
			files, err := c.Files(ctx, hash)
			if err != nil || len(files) == 0 {
				t.Fatalf("files: %v %v", err, files)
			}
			if err := c.Remove(ctx, hash, false); err != nil {
				t.Fatal(err)
			}
			if del, ok := f.store.removed[hash]; !ok || del {
				t.Fatalf("removed=%v deleteData=%v", ok, del)
			}
			if _, err := c.Status(ctx, hash); !errors.Is(err, ErrNotFound) {
				t.Fatalf("after remove: %v", err)
			}

			// A magnet: metadata first, then the file list.
			mag := "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=Linux+ISO"
			h2, err := c.Add(ctx, Source{Magnet: mag}, dir)
			if err != nil || h2 != "c12fe1c06bba254a9dc9f519b335aa7c1367a88a" {
				t.Fatalf("magnet: %v %s", err, h2)
			}
			if p, _ = c.Status(ctx, h2); p.State != StateMetadata || p.Complete {
				t.Fatalf("metadata: %+v", p)
			}
			f.store.step(h2, 0)
			f.store.step(h2, 1000)
			if p, _ = c.Status(ctx, h2); !p.Complete || p.Total != 1000 {
				t.Fatalf("magnet complete: %+v", p)
			}

			// The secret never travels in a URL.
			for _, r := range f.store.requests {
				if strings.Contains(strings.SplitN(r, "\n", 2)[0], testSecret) {
					t.Fatalf("secret in a request URL: %q", r)
				}
			}
		})
	}
}

func TestWrongPassword(t *testing.T) {
	ctx := context.Background()
	for _, f := range fakes(t) {
		c, err := New(Config{Kind: f.kind, URL: f.url, User: f.user, Secret: "wrong"})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Check(ctx); !errors.Is(err, ErrAuth) {
			t.Errorf("%s: wrong password gave %v", f.kind, err)
		}
		b, _ := testTorrent()
		if _, err := c.Add(ctx, Source{Torrent: b}, t.TempDir()); !errors.Is(err, ErrAuth) {
			t.Errorf("%s: add with wrong password gave %v", f.kind, err)
		}
	}
}

func TestClientDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	for _, k := range Kinds {
		c, err := New(Config{Kind: k, URL: "http://" + addr, Secret: testSecret, Timeout: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		err = c.Check(context.Background())
		if err == nil || errors.Is(err, ErrAuth) || strings.Contains(err.Error(), testSecret) {
			t.Errorf("%s down: %v", k, err)
		}
	}
}

func TestQBittorrentRelogin(t *testing.T) {
	f := newFakeQB(t, "admin", testSecret)
	c, _ := New(Config{Kind: KindQBittorrent, URL: f.srv.URL, User: "admin", Secret: testSecret})
	ctx := context.Background()
	if err := c.Check(ctx); err != nil {
		t.Fatal(err)
	}
	// The session expires (qBittorrent restarted): one 403, then a new login.
	f.mu.Lock()
	f.expireNextSIDHit = true
	f.mu.Unlock()
	if err := c.Check(ctx); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if f.logins != 2 {
		t.Fatalf("logins = %d, want 2", f.logins)
	}
	if f.refererFailures != 0 {
		t.Fatalf("%d requests without a matching Referer/Origin", f.refererFailures)
	}
	// qBittorrent 4.x names: pause/resume instead of stop/start.
	f.mu.Lock()
	f.legacy = true
	f.mu.Unlock()
	b, _ := testTorrent()
	h, err := c.Add(ctx, Source{Torrent: b}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Pause(ctx, h); err != nil || !f.get(h).paused {
		t.Fatalf("legacy pause: %v", err)
	}
	if err := c.Resume(ctx, h); err != nil || f.get(h).paused {
		t.Fatalf("legacy resume: %v", err)
	}
	// An invalid .torrent is refused by qBittorrent with 415.
	if _, err := c.Add(ctx, Source{Torrent: []byte("d4:infod4:name1:xee")}, t.TempDir()); err == nil {
		t.Fatal("broken torrent accepted")
	}
}

func TestTransmissionSessionHandshake(t *testing.T) {
	f := newFakeTR(t, "", "")
	c, _ := New(Config{Kind: KindTransmission, URL: f.srv.URL + "/transmission/rpc"})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := c.Check(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if f.conflicts != 1 {
		t.Fatalf("409 handshakes = %d, want 1 (the session id is kept)", f.conflicts)
	}
}

func TestCheckEndpoint(t *testing.T) {
	ok := []string{"http://127.0.0.1:8080", "http://localhost:9091/transmission/rpc", "https://[::1]:6800/jsonrpc", "http://127.1.2.3"}
	for _, u := range ok {
		if _, err := CheckEndpoint(u, false); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{"http://192.168.1.10:8080", "http://example.com", "ftp://127.0.0.1", "http://user:pw@127.0.0.1",
		"file:///etc/passwd", "http://127.0.0.1:8080/?x=1", "127.0.0.1:8080", "http://[::ffff:10.0.0.1]/"}
	for _, u := range bad {
		if _, err := CheckEndpoint(u, false); !errors.Is(err, ErrEndpoint) {
			t.Errorf("%s accepted (%v)", u, err)
		}
	}
	// With allow_remote_client: any host, still only http(s).
	if _, err := CheckEndpoint("http://192.168.1.10:8080", true); err != nil {
		t.Error(err)
	}
	if _, err := CheckEndpoint("gopher://192.168.1.10", true); err == nil {
		t.Error("gopher accepted")
	}
	if _, err := New(Config{Kind: KindQBittorrent, URL: "http://10.0.0.5:8080"}); !errors.Is(err, ErrEndpoint) {
		t.Errorf("New with LAN address: %v", err)
	}
	if _, err := New(Config{Kind: "deluge"}); err == nil {
		t.Error("unknown client accepted")
	}
}

// A name that resolves elsewhere can't be used to reach another host:
// the dialer checks the real address, and redirects are not followed.
func TestNoRedirectsNoPivot(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/jsonrpc", http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	c, _ := New(Config{Kind: KindAria2, URL: redir.URL + "/jsonrpc", Secret: testSecret})
	if err := c.Check(context.Background()); err == nil || hit {
		t.Fatalf("redirect followed: err=%v hit=%v", err, hit)
	}
	hc := newHTTPClient(Config{})
	if _, err := hc.Get("http://192.0.2.1:9/"); err == nil || !strings.Contains(err.Error(), "not a loopback") {
		t.Fatalf("non-loopback dial: %v", err)
	}
}

func TestRedactsSecret(t *testing.T) {
	r := &redacting{secret: testSecret}
	err := r.clean(errors.Join(ErrAuth, errors.New("echo "+testSecret)))
	if strings.Contains(err.Error(), testSecret) || !errors.Is(err, ErrAuth) {
		t.Fatalf("%v", err)
	}
}

func TestSecretFile(t *testing.T) {
	dir := t.TempDir()
	if s, err := LoadSecret(dir); s != "" || err != nil {
		t.Fatal("secret before saving")
	}
	if err := SaveSecret(dir, testSecret); err != nil {
		t.Fatal(err)
	}
	if s, _ := LoadSecret(dir); s != testSecret {
		t.Fatalf("got %q", s)
	}
	if st, err := os.Stat(filepath.Join(dir, SecretFile)); err != nil || (st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Fatalf("mode %v %v", st.Mode(), err)
	}
	if err := SaveSecret(dir, "a\nb"); err == nil {
		t.Fatal("line break accepted")
	}
	DeleteSecret(dir)
	if s, _ := LoadSecret(dir); s != "" {
		t.Fatal("not deleted")
	}
}

// A client's own error text is shown to the user: no terminal escapes, no
// line breaks, and a cut never splits a character.
func TestTruncateStripsControlAndKeepsRunes(t *testing.T) {
	if got := truncate("bad\x1b[31m red\nline\r\x00", 200); strings.ContainsAny(got, "\x1b\n\r\x00") {
		t.Errorf("control characters survived: %q", got)
	}
	got := truncate(strings.Repeat("é", 10), 5) // é is 2 bytes
	if !utf8.ValidString(got) || got != "éé..." {
		t.Errorf("cut inside a character: %q", got)
	}
}

func TestSecretStoreRoundTripAndLegacyPlain(t *testing.T) {
	dir := t.TempDir()
	if err := SaveSecret(dir, "s3cret pass"); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadSecret(dir); err != nil || got != "s3cret pass" {
		t.Fatalf("%q %v", got, err)
	}
	// A plain file from before encryption still loads.
	if err := os.WriteFile(SecretPath(dir), []byte("old plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadSecret(dir); err != nil || got != "old plain" {
		t.Fatalf("%q %v", got, err)
	}
	if err := os.WriteFile(SecretPath(dir), []byte("dpapi:!!!\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecret(dir); err == nil {
		t.Fatal("damaged secret loaded")
	}
}
