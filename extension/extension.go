// Package extension holds the browser extension's sources (src) and turns
// them into what each browser loads. rdl carries them inside itself and
// keeps the Chrome variant in one folder (Sync), so an extension loaded
// from there is updated together with rdl.
package extension

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/lintlabbuild/lint-rdl/internal/brand"
)

//go:embed src
var embedded embed.FS

// Variant is one browser's extension.
type Variant struct {
	Files map[string][]byte // slash-separated path -> content
	// Build identifies the content ("0.2.0 (1a2b3c4d5e6f)"). Chrome's
	// manifest carries it as version_name, so a loaded extension knows
	// which files it runs. Firefox's is "": it cannot update from a folder.
	Build string
}

// Embedded is the extension this program carries: Chrome and Firefox.
func Embedded() (chrome, firefox Variant, err error) {
	src, err := fs.Sub(embedded, "src")
	if err != nil {
		return chrome, firefox, err
	}
	return Make(src)
}

// Make builds both variants from the sources.
func Make(src fs.FS) (chrome, firefox Variant, err error) {
	b, err := fs.ReadFile(src, "manifest.json")
	if err != nil {
		return chrome, firefox, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return chrome, firefox, fmt.Errorf("manifest.json: %w", err)
	}
	files := map[string][]byte{}
	err = fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "manifest.json" {
			return err
		}
		files[p], err = fs.ReadFile(src, p)
		return err
	})
	if err != nil {
		return chrome, firefox, err
	}
	// The company logo (from internal/brand) at the sizes the manifest asks for.
	for _, n := range []int{16, 32, 48, 128} {
		files[fmt.Sprintf("icons/%d.png", n)] = brand.PNG(n)
	}
	chrome.Files, firefox.Files = map[string][]byte{}, map[string][]byte{}
	for k, v := range files {
		chrome.Files[k], firefox.Files[k] = v, v
	}
	firefox.Files["manifest.json"] = marshal(firefoxManifest(m))
	chrome.Build = fmt.Sprintf("%v (%s)", m["version"], sum(chrome.Files, marshal(m)))
	m["version_name"] = chrome.Build
	chrome.Files["manifest.json"] = marshal(m)
	return chrome, firefox, nil
}

func marshal(m map[string]any) []byte {
	b, _ := json.MarshalIndent(m, "", "  ")
	return append(b, '\n')
}

// Names lists a variant's files in a fixed order, the manifest last.
func (v Variant) Names() []string {
	names := make([]string, 0, len(v.Files))
	for k := range v.Files {
		if k != "manifest.json" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return append(names, "manifest.json")
}

func sum(files map[string][]byte, manifest []byte) string {
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, k := range names {
		fmt.Fprintf(h, "%s %d\n", k, len(files[k]))
		h.Write(files[k])
	}
	h.Write(manifest)
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// firefoxManifest turns the Chrome manifest into Firefox's.
func firefoxManifest(m map[string]any) map[string]any {
	f := map[string]any{}
	for k, v := range m {
		f[k] = v
	}
	delete(f, "key")
	delete(f, "minimum_chrome_version")
	f["background"] = map[string]any{"scripts": []string{"lib.js", "native.js", "background.js"}}
	f["browser_specific_settings"] = map[string]any{"gecko": map[string]any{"id": "rdl@lintlab", "strict_min_version": "128.0"}}
	return f
}

// Sync makes dir hold exactly v: changed files are replaced (the manifest
// last) and files v does not have are removed. dir belongs to rdl.
func (v Variant) Sync(dir string) error {
	for _, name := range v.Names() {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, v.Files[name]) {
			continue
		}
		if err := writeFile(p, v.Files[name]); err != nil {
			return err
		}
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if _, ok := v.Files[filepath.ToSlash(rel)]; !ok {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}

// writeFile replaces p in one step, so the browser never reads half a file.
func writeFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".rdl-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
