package config

import (
	"path/filepath"
	"strings"
	"testing"
)

const specExample = `roots:
  - D:\Downloads
  - D:\files\A_Project_folder
deny:
  - D:\files\A_Project_folder\secrets
default_root: D:\Downloads
disk_min_free_gb: 10
max_parallel_jobs: 3
segments_per_file: 1          # >1 = parallel ranges
speed_limit: off
browse_show_files: false
block_extensions: warn        # off | warn | block
allow_private: []             # only editable at the PC
domain_allowlist: []          # empty = any public domain
web:
  enabled: true
  bind: 127.0.0.1:8765
telegram:
  enabled: true               # token lives in Credential Manager
power:
  countdown_seconds: 60
  agent_can_power: false
`

func TestParseSpecExample(t *testing.T) {
	c := Default()
	if err := c.parse(specExample); err != nil {
		t.Fatal(err)
	}
	if len(c.Roots) != 2 || c.Roots[1] != `D:\files\A_Project_folder` || c.DefaultRoot != `D:\Downloads` {
		t.Fatalf("%+v", c)
	}
	if !c.Web.Enabled || c.Web.Bind != "127.0.0.1:8765" || !c.Telegram.Enabled || c.Power.CountdownSeconds != 60 {
		t.Fatalf("%+v", c)
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	c := Default()
	c.path = path
	c.Roots = []string{filepath.Join(t.TempDir(), "it's a folder #1")}
	c.AllowPrivate = []string{"192.168.1.50"}
	c.SpeedLimit = "5MB/s"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	c2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c2.Roots[0] != c.Roots[0] || c2.AllowPrivate[0] != "192.168.1.50" || c2.SpeedLimit != "5MB/s" {
		t.Fatalf("%+v", c2)
	}
	if n, _ := c2.SpeedLimitBytes(); n != 5<<20 {
		t.Fatal(n)
	}
}

func TestRejects(t *testing.T) {
	bad := []string{
		"unknown_key: 1",
		"roots: notalist",
		"max_parallel_jobs: lots",
		"web:\n  surprise: 1",
		"roots:\n  - a\n  b: c",
		"  indented: 1",
		"block_extensions: maybe",
		"allow_private: [not-an-ip]",
		"roots: [relative/path]",
		"speed_limit: fast",
		"proxy: ftp://x",
		"a: 1\na: 2",
	}
	for _, s := range bad {
		if _, err := Parse(s, "x"); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"5MB": 5 << 20, "512k": 512 << 10, "1.5GB": 3 << 29, "1000": 1000, "2GiB": 2 << 30} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("%s = %d %v", in, got, err)
		}
	}
	if !strings.Contains(Default().Render(), "roots: []") {
		t.Fatal("render")
	}
}

func TestWebHosts(t *testing.T) {
	c := Default()
	if err := c.parse("web:\n  enabled: true\n  bind: 127.0.0.1:8765\n  hosts: [RDL.example.ts.net, 'rdl.example.com']\n"); err != nil {
		t.Fatal(err)
	}
	if len(c.Web.Hosts) != 2 || c.Web.Hosts[0] != "rdl.example.ts.net" || c.Web.Hosts[1] != "rdl.example.com" {
		t.Fatalf("hosts %v", c.Web.Hosts)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c2 := Default()
	if err := c2.parse(c.Render()); err != nil || strings.Join(c2.Web.Hosts, ",") != "rdl.example.ts.net,rdl.example.com" {
		t.Fatalf("round trip: %v %v", c2.Web.Hosts, err)
	}
	for _, bad := range []string{"https://x.ts.net", "x.ts.net:443", "x.ts.net/path", "*.ts.net"} {
		c.Web.Hosts = []string{bad}
		if err := c.Validate(); err == nil {
			t.Errorf("host %q accepted", bad)
		}
	}
	c.Web.Hosts = nil
	c.Web.Bind = "8765"
	if err := c.Validate(); err == nil {
		t.Error("bind without host accepted")
	}
	if err := Default().parse("web:\n  hosts: x.ts.net\n"); err == nil {
		t.Error("hosts without brackets accepted")
	}
}

func TestTorrentSection(t *testing.T) {
	c := Default()
	if c.TorrentEnabled() || c.Torrent.Remote {
		t.Fatal("torrents must be off by default, remote add off")
	}
	src := c.Render()
	src = strings.Replace(src, "client: none", "client: qbittorrent", 1)
	c2, err := Parse(src, "x.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !c2.TorrentEnabled() || c2.TorrentURL() != "http://127.0.0.1:8080" || c2.Torrent.Remote {
		t.Fatalf("%+v %s", c2.Torrent, c2.TorrentURL())
	}
	// A client that is not on this PC needs allow_remote_client.
	bad := strings.Replace(src, "url: ''", "url: http://192.168.1.20:8080", 1)
	if _, err := Parse(bad, "x.yaml"); err == nil || !strings.Contains(err.Error(), "torrent.url") {
		t.Fatalf("LAN client accepted: %v", err)
	}
	ok := strings.Replace(bad, "allow_remote_client: false", "allow_remote_client: true", 1)
	if _, err := Parse(ok, "x.yaml"); err != nil {
		t.Fatal(err)
	}
	ftp := strings.Replace(ok, "http://192.168.1.20:8080", "ftp://192.168.1.20", 1)
	if _, err := Parse(ftp, "x.yaml"); err == nil {
		t.Fatal("ftp client URL accepted")
	}
	if _, err := Parse(strings.Replace(src, "client: qbittorrent", "client: deluge", 1), "x.yaml"); err == nil {
		t.Fatal("unknown client accepted")
	}
	// No password key exists: it would be refused as unknown.
	if _, err := Parse(src+"  password: x\n", "x.yaml"); err == nil {
		t.Fatal("torrent.password accepted in config.yaml")
	}
}
