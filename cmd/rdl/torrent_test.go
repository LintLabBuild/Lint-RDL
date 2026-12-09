package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

const ariaSecret = "rpc-Secret-42xyz"

// miniAria2 is a tiny aria2 JSON-RPC fake: every torrent it gets is
// complete at once (seeding).
type miniAria2 struct {
	*httptest.Server
	mu   sync.Mutex
	have map[string][2]string // hash -> name, dir
}

func newMiniAria2(t *testing.T) *miniAria2 {
	m := &miniAria2{have: map[string][2]string{}}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "result": v}) }
		if len(req.Params) == 0 || req.Params[0] != "token:"+ariaSecret {
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "error": map[string]any{"code": 1, "message": "Unauthorized"}})
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		switch req.Method {
		case "aria2.getVersion":
			reply(map[string]any{"version": "1.37.0"})
		case "aria2.addTorrent":
			b, _ := base64.StdEncoding.DecodeString(req.Params[1].(string))
			meta, err := torrent.ParseTorrent(b)
			if err != nil {
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "error": map[string]any{"code": 1, "message": "bad torrent"}})
				return
			}
			dir := req.Params[3].(map[string]any)["dir"].(string)
			m.have[meta.InfoHash] = [2]string{meta.Name, dir}
			reply(meta.InfoHash[:16])
		case "aria2.tellActive":
			var out []map[string]any
			for h, nd := range m.have {
				out = append(out, map[string]any{"gid": h[:16], "status": "active", "infoHash": h, "totalLength": "5",
					"completedLength": "5", "downloadSpeed": "0", "connections": "2", "seeder": "true",
					"bittorrent": map[string]any{"info": map[string]any{"name": nd[0]}}})
			}
			reply(out)
		case "aria2.tellWaiting", "aria2.tellStopped":
			reply([]any{})
		default:
			reply("OK")
		}
	}))
	t.Cleanup(m.Close)
	return m
}

func writeTorrent(t *testing.T, dir string) (string, string) {
	b := torrent.Encode(torrent.Dict{"info": torrent.Dict{"name": "notes.txt", "length": int64(5), "piece length": int64(16384), "pieces": strings.Repeat("p", 20)}})
	meta, _ := torrent.ParseTorrent(b)
	p := filepath.Join(dir, "notes.torrent")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p, meta.InfoHash
}

func TestTorrentCLI(t *testing.T) {
	sd, root := setupEnv(t)
	aria := newMiniAria2(t)
	tf, hash := writeTorrent(t, t.TempDir())
	t.Cleanup(func() { passwordInput = os.Stdin; secretReader = nil })
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=notes.txt"

	// Off by default: magnets refused, a local .torrent can still be probed.
	if out, code := rdl(t, "probe", magnet); code == 0 || !strings.Contains(out, "torrent setup") {
		t.Fatalf("probe magnet while off: %d %s", code, out)
	}
	if out, code := rdl(t, "add", magnet); code == 0 || !strings.Contains(out, "torrents are off") {
		t.Fatalf("add magnet while off: %d %s", code, out)
	}
	out, code := rdl(t, "probe", tf)
	if code != 0 || !strings.Contains(out, hash) || !strings.Contains(out, "notes.txt") || !strings.Contains(out, "Torrents are off") {
		t.Fatalf("probe local torrent: %d %s", code, out)
	}

	// Setup: a wrong secret saves nothing.
	passwordInput, secretReader = strings.NewReader("wrong\n"), nil
	out, code = rdl(t, "torrent", "setup", "--client", "aria2", "--url", aria.URL+"/jsonrpc")
	if code == 0 || !strings.Contains(out, "refused") {
		t.Fatalf("wrong secret: %d %s", code, out)
	}
	if s, _ := torrent.LoadSecret(config.ConfigDir()); s != "" {
		t.Fatal("secret saved after a failed check")
	}
	// A client that is not on this PC is refused.
	passwordInput, secretReader = strings.NewReader(ariaSecret+"\n"), nil
	if out, code := rdl(t, "torrent", "setup", "--client", "aria2", "--url", "http://192.0.2.7:6800/jsonrpc"); code == 0 || !strings.Contains(out, "not on this PC") {
		t.Fatalf("LAN client: %d %s", code, out)
	}
	passwordInput, secretReader = strings.NewReader(ariaSecret+"\n"), nil
	out, code = rdl(t, "torrent", "setup", "--client", "aria2", "--url", aria.URL+"/jsonrpc")
	if code != 0 || !strings.Contains(out, "Connected to aria2") || strings.Contains(out, ariaSecret) {
		t.Fatalf("setup: %d %s", code, out)
	}
	cfg, _ := loadConfig()
	cfgText, _ := os.ReadFile(cfg.Path())
	if cfg.Torrent.Client != "aria2" || strings.Contains(string(cfgText), ariaSecret) {
		t.Fatalf("config: %s", cfgText)
	}
	if st, err := os.Stat(torrent.SecretPath(config.ConfigDir())); err != nil || (os.PathSeparator == '/' && st.Mode().Perm() != 0o600) {
		t.Fatalf("secret file: %v %v", st, err)
	}
	if out, _ := rdl(t, "torrent", "status"); !strings.Contains(out, "connection           OK") || strings.Contains(out, ariaSecret) {
		t.Fatalf("status: %s", out)
	}

	// probe and add a local .torrent file; the client reports it complete.
	if out, _ := rdl(t, "probe", tf); !strings.Contains(out, "Will be handed to aria2") {
		t.Fatalf("probe: %s", out)
	}
	out, code = rdl(t, "add", tf)
	if code != 0 || !strings.Contains(out, "queued") {
		t.Fatalf("add: %d %s", code, out)
	}
	if out, code := rdl(t, "run", "--exit-when-done"); code != 0 {
		t.Fatalf("run: %d %s", code, out)
	}
	views := listJobs(t)
	if len(views) != 1 || views[0].Kind != "torrent" || views[0].State != "done" || views[0].InfoHash != hash ||
		views[0].FinalPath != filepath.Join(root, "notes.txt") || views[0].TorrentFile != nil {
		t.Fatalf("%+v", views)
	}
	if aria.have[hash][1] != root {
		t.Fatalf("client save folder %q, want %q", aria.have[hash][1], root)
	}
	// Same torrent again: refused as a duplicate.
	if out, code := rdl(t, "add", magnet); code == 0 || !strings.Contains(out, "already") {
		t.Fatalf("duplicate: %d %s", code, out)
	}

	// The secret is never logged.
	logs, _ := os.ReadFile(filepath.Join(sd, "audit.log"))
	if strings.Contains(string(logs), ariaSecret) || !strings.Contains(string(logs), "handed to aria2") {
		t.Fatalf("audit log:\n%s", logs)
	}
	jobs, _ := os.ReadDir(filepath.Join(sd, "jobs"))
	for _, j := range jobs {
		b, _ := os.ReadFile(filepath.Join(sd, "jobs", j.Name()))
		if strings.Contains(string(b), ariaSecret) {
			t.Fatal("secret in the journal")
		}
	}

	// disable: off, secret deleted.
	if out, code := rdl(t, "torrent", "disable"); code != 0 || !strings.Contains(out, "off") {
		t.Fatalf("disable: %s", out)
	}
	if s, _ := torrent.LoadSecret(config.ConfigDir()); s != "" {
		t.Fatal("secret still stored")
	}
	if cfg, _ := loadConfig(); cfg.TorrentEnabled() {
		t.Fatal("still on")
	}
}
