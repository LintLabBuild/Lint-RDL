package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/lintlabbuild/lint-rdl/internal/command"
)

// Browse is the answer of the "browse" setup action: the subfolders of
// one folder anywhere on this PC (or, with no folder, its drives).
type Browse struct {
	// Path is the folder listed ("" for the list of drives).
	Path string `json:"path"`
	// Parent is the folder one level up ("" at a drive's top: go to the
	// drive list; Up is then true if there is a list to go back to).
	Parent string      `json:"parent"`
	Up     bool        `json:"up"`
	Dirs   []BrowseDir `json:"dirs"`
}

// BrowseDir is one subfolder (or drive).
type BrowseDir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// driveRoots lists the places to start from: drive letters on Windows,
// "/" and the home folder elsewhere. A variable so tests can replace it.
var driveRoots = func() []string {
	var out []string
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			d := string(c) + `:\`
			if _, err := os.Stat(d); err == nil {
				out = append(out, d)
			}
		}
		return out
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		out = append(out, h)
	}
	return append(out, string(filepath.Separator))
}

// BrowseDirs lists the subfolders of dir ("" lists the drives). Hidden
// folders (a leading dot or $) are left out.
func BrowseDirs(dir string) (*Browse, error) {
	b := &Browse{Dirs: []BrowseDir{}}
	if dir == "" {
		for _, d := range driveRoots() {
			b.Dirs = append(b.Dirs, BrowseDir{Name: d, Path: d})
		}
		return b, nil
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("give the folder's full path")
	}
	dir = filepath.Clean(dir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	b.Path = dir
	if p := filepath.Dir(dir); p != dir {
		b.Parent = p
	} else {
		b.Up = true
	}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "$") {
			continue
		}
		full := filepath.Join(dir, n)
		if fi, err := os.Stat(full); err != nil || !fi.IsDir() { // follows links, skips files
			continue
		}
		b.Dirs = append(b.Dirs, BrowseDir{Name: n, Path: full})
	}
	sort.Slice(b.Dirs, func(i, j int) bool {
		return strings.ToLower(b.Dirs[i].Name) < strings.ToLower(b.Dirs[j].Name)
	})
	return b, nil
}

// browse is the "browse" setup action: look at any folder on this PC to
// pick a save (or blocked) folder. It only lists names, never reads files,
// and like every setup action it is for the owner at the PC only: a phone
// or tunnel user never sees the rest of the disk. With --new <name> it
// first makes that subfolder (a plain name, no path) and lists it.
func (r *Runner) browse(_ context.Context, c command.Command) command.Result {
	dir := arg(c, 1)
	if n := strings.TrimSpace(c.Flags["new"]); n != "" {
		if dir == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\:*?"<>|`) {
			return fail(errors.New("a new folder needs a plain name (no slashes) inside an open folder"))
		}
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil && !os.IsExist(err) {
			return fail(err)
		}
		dir = filepath.Join(dir, n)
	}
	b, err := BrowseDirs(dir)
	if err != nil {
		return fail(err)
	}
	return command.Result{OK: true, Message: "ok", Data: b}
}
