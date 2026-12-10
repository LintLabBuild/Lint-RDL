// Command build makes the browser extension from extension/src:
//
//	go run ./extension/build
//
// It writes extension/dist/chrome (Chrome, Edge, Brave: Manifest V3 with a
// service worker and the public key that fixes the extension ID) and
// extension/dist/firefox (Manifest V3 with background scripts and the gecko
// ID), adds the logo icons, and zips both. No third-party code, no network.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/lintlabbuild/lint-rdl/internal/brand"
)

func main() {
	src := flag.String("src", filepath.Join("extension", "src"), "source folder")
	out := flag.String("out", filepath.Join("extension", "dist"), "output folder")
	flag.Parse()
	if err := build(*src, *out); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
	fmt.Println("built", filepath.Join(*out, "chrome"), "and", filepath.Join(*out, "firefox"), "(+ zips)")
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

func build(src, out string) error {
	b, err := os.ReadFile(filepath.Join(src, "manifest.json"))
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("manifest.json: %w", err)
	}
	icons := map[string][]byte{}
	for _, n := range []int{16, 32, 48, 128} {
		icons[fmt.Sprintf("icons/%d.png", n)] = icon(n)
	}
	for name, man := range map[string]map[string]any{"chrome": m, "firefox": firefoxManifest(m)} {
		files := map[string][]byte{}
		err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			rel = filepath.ToSlash(rel)
			if rel == "manifest.json" {
				return nil
			}
			files[rel], err = os.ReadFile(p)
			return err
		})
		if err != nil {
			return err
		}
		mb, _ := json.MarshalIndent(man, "", "  ")
		files["manifest.json"] = append(mb, '\n')
		for k, v := range icons {
			files[k] = v
		}
		dir := filepath.Join(out, name)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		var zb bytes.Buffer
		zw := zip.NewWriter(&zb)
		names := make([]string, 0, len(files))
		for k := range files {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			p := filepath.Join(dir, filepath.FromSlash(k))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, files[k], 0o644); err != nil {
				return err
			}
			w, err := zw.Create(k)
			if err != nil {
				return err
			}
			w.Write(files[k])
		}
		if err := zw.Close(); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, "rdl-"+name+".zip"), zb.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// icon returns the company logo at n×n pixels (from internal/brand; the
// manifest asks for 16, 32, 48 and 128).
func icon(n int) []byte { return brand.PNG(n) }
