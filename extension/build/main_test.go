package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuild builds both variants from the real sources and checks what
// each browser needs, and that no page or script uses innerHTML, eval or
// remote code.
func TestBuild(t *testing.T) {
	out := t.TempDir()
	if err := build(filepath.Join("..", "src"), out); err != nil {
		t.Fatal(err)
	}
	read := func(p string) map[string]any {
		b, err := os.ReadFile(filepath.Join(out, p))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	c := read("chrome/manifest.json")
	f := read("firefox/manifest.json")
	if c["version_name"] == nil || c["key"] == nil || c["background"].(map[string]any)["service_worker"] != "background.js" {
		t.Fatalf("chrome manifest: %v", c)
	}
	if f["key"] != nil || f["background"].(map[string]any)["scripts"] == nil ||
		f["browser_specific_settings"].(map[string]any)["gecko"].(map[string]any)["id"] != "rdl@lintlab" {
		t.Fatalf("firefox manifest: %v", f)
	}
	perms, _ := json.Marshal(c["permissions"])
	if string(perms) != `["downloads","contextMenus","nativeMessaging","storage","alarms"]` {
		t.Fatalf("permissions: %s", perms)
	}
	hp, _ := json.Marshal(c["host_permissions"])
	if string(hp) != `["https://github.com/*"]` {
		t.Fatalf("host permissions: %s", hp)
	}
	csp := c["content_security_policy"].(map[string]any)["extension_pages"].(string)
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") {
		t.Fatalf("csp: %s", csp)
	}
	for _, v := range []string{"chrome", "firefox"} {
		for _, n := range []string{"16", "32", "48", "128"} {
			if fi, err := os.Stat(filepath.Join(out, v, "icons", n+".png")); err != nil || fi.Size() < 60 {
				t.Fatalf("%s icon %s: %v", v, n, err)
			}
		}
		z, err := zip.OpenReader(filepath.Join(out, "rdl-"+v+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		has := false
		for _, zf := range z.File {
			has = has || zf.Name == "manifest.json"
		}
		z.Close()
		if !has {
			t.Fatalf("%s zip has no manifest", v)
		}
	}
	// No HTML injection, eval or remote scripts anywhere in the sources.
	files, _ := filepath.Glob(filepath.Join("..", "src", "*"))
	for _, p := range files {
		b, _ := os.ReadFile(p)
		s := string(b)
		s = strings.ReplaceAll(s, "http://www.w3.org/2000/svg", "")
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.write", "http://", "src=\"https"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains %q", p, bad)
			}
		}
	}
	// Content scripts share the DOM with the page: their click handlers
	// act only on real clicks, never on ones a page script dispatches.
	for _, name := range []string{"github.js", "alt.js"} {
		b, err := os.ReadFile(filepath.Join("..", "src", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "e.isTrusted") {
			t.Errorf("%s: the click handler must check e.isTrusted", name)
		}
	}
}
