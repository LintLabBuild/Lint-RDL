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
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lintlabbuild/lint-rdl/extension"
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

func build(src, out string) error {
	chrome, firefox, err := extension.Make(os.DirFS(src))
	if err != nil {
		return err
	}
	for name, v := range map[string]extension.Variant{"chrome": chrome, "firefox": firefox} {
		dir := filepath.Join(out, name)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := v.Sync(dir); err != nil {
			return err
		}
		var zb bytes.Buffer
		zw := zip.NewWriter(&zb)
		for _, k := range v.Names() {
			w, err := zw.Create(k)
			if err != nil {
				return err
			}
			w.Write(v.Files[k])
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
