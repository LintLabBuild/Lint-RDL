package extension

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBuildFollowsContent(t *testing.T) {
	src := fstest.MapFS{
		"manifest.json": {Data: []byte(`{"version":"1.0"}`)},
		"a.js":          {Data: []byte("one")},
	}
	c, f, err := Make(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c.Build, "1.0 (") || !strings.Contains(string(c.Files["manifest.json"]), c.Build) {
		t.Fatalf("build %q", c.Build)
	}
	if strings.Contains(string(f.Files["manifest.json"]), "version_name") {
		t.Fatal("firefox manifest has version_name")
	}
	again, _, _ := Make(src)
	src["a.js"] = &fstest.MapFile{Data: []byte("two")}
	changed, _, _ := Make(src)
	if again.Build != c.Build || changed.Build == c.Build {
		t.Fatalf("%q %q %q", c.Build, again.Build, changed.Build)
	}
}

func TestSync(t *testing.T) {
	c, _, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "extension")
	for range 2 { // the second run finds everything in place
		if err := c.Sync(dir); err != nil {
			t.Fatal(err)
		}
	}
	stale, bg := filepath.Join(dir, "gone.js"), filepath.Join(dir, "background.js")
	os.WriteFile(stale, []byte("x"), 0o600)
	os.WriteFile(bg, []byte("old"), 0o600)
	if err := c.Sync(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bg); string(b) != string(c.Files["background.js"]) {
		t.Error("background.js not replaced")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("stale file kept")
	}
	for _, n := range c.Names() {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(n))); err != nil {
			t.Error(err)
		}
	}
}
