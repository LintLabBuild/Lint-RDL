package main

import (
	"strings"
	"testing"

	"github.com/lintlabbuild/lint-rdl/testserver"
)

// TestNetList runs on Linux and Windows in CI: listing adapters works,
// and a config naming a missing adapter is reported, not crashed on.
func TestNetList(t *testing.T) {
	setupEnv(t)
	out, code := rdl(t, "net", "list")
	if code != 0 || !strings.Contains(out, "NAME") || !strings.Contains(out, "interfaces: off") {
		t.Fatalf("net list (%d): %s", code, out)
	}
	if out, code := rdl(t, "net", "list", "--json"); code != 0 || !strings.Contains(out, `"default_route"`) {
		t.Fatalf("net list --json (%d): %s", code, out)
	}
	cfg, _ := loadConfig()
	cfg.Interfaces, cfg.InterfaceNames = "list", []string{"rdl-missing-adapter"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	out, code = rdl(t, "net", "list")
	if code != 0 || !strings.Contains(out, "rdl-missing-adapter (not found)") {
		t.Fatalf("net list with a missing adapter (%d): %s", code, out)
	}
}

// TestGetWithSegments: `rdl get --segments 4` downloads in segments.
func TestGetWithSegments(t *testing.T) {
	setupEnv(t)
	content := testserver.Content(4<<20, 3)
	srv := testserver.New(content, testserver.Options{})
	defer srv.Close()
	out, code := rdl(t, "get", srv.FileURL(), "--segments", "4", "-y", "--sha256", testserver.SHA256(content))
	if code != 0 {
		t.Fatalf("get (%d): %s", code, out)
	}
	ranges := 0
	for _, r := range srv.Ranges() {
		if r != "" && r != "bytes=0-0" {
			ranges++
		}
	}
	if ranges < 4 {
		t.Fatalf("expected a segmented download, ranges: %v\n%s", srv.Ranges(), out)
	}
	if out, code := rdl(t, "add", srv.FileURL(), "--segments", "99", "--dup", "copy"); code == 0 || !strings.Contains(out, "1..16") {
		t.Fatalf("bad --segments must be refused (%d): %s", code, out)
	}
}
