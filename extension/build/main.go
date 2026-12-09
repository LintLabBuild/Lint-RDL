// Command build makes the browser extension from extension/src:
//
//	go run ./extension/build
//
// It writes extension/dist/chrome (Chrome, Edge, Brave: Manifest V3 with a
// service worker and the public key that fixes the extension ID) and
// extension/dist/firefox (Manifest V3 with background scripts and the gecko
// ID), draws the icons, and zips both. No third-party code, no network.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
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

// icon draws rdl's logo (a white down arrow over a line on an accent-blue
// rounded square) at n×n pixels, 4×4 supersampled.
func icon(n int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const ss = 4
	accent := [3]float64{0x2f, 0x6f, 0xd6}
	s := float64(n) / 32 // the SVG is 32×32
	segs := [][4]float64{{16, 7, 16, 20}, {16, 20, 10.5, 14.5}, {16, 20, 21.5, 14.5}, {9, 24.5, 23, 24.5}}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var a, wsum float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := (float64(x) + (float64(sx)+.5)/ss) / s
					py := (float64(y) + (float64(sy)+.5)/ss) / s
					if !inRoundRect(px, py, 32, 8) {
						continue
					}
					a++
					for _, g := range segs {
						if distSeg(px, py, g) <= 1.3 {
							wsum++
							break
						}
					}
				}
			}
			total := float64(ss * ss)
			if a == 0 {
				continue
			}
			wf := wsum / a
			c := color.NRGBA{A: uint8(math.Round(255 * a / total))}
			c.R = uint8(math.Round(accent[0]*(1-wf) + 255*wf))
			c.G = uint8(math.Round(accent[1]*(1-wf) + 255*wf))
			c.B = uint8(math.Round(accent[2]*(1-wf) + 255*wf))
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func inRoundRect(x, y, size, r float64) bool {
	if x < 0 || y < 0 || x > size || y > size {
		return false
	}
	cx := math.Max(r, math.Min(size-r, x))
	cy := math.Max(r, math.Min(size-r, y))
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
}

func distSeg(px, py float64, g [4]float64) float64 {
	dx, dy := g[2]-g[0], g[3]-g[1]
	t := ((px-g[0])*dx + (py-g[1])*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	ex, ey := g[0]+t*dx-px, g[1]+t*dy-py
	return math.Sqrt(ex*ex + ey*ey)
}
