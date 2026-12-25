package main

// The parts of rdl besides the program itself: the desktop window and the
// browser extension.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

// appUpdate is the desktop window part of an update.
type appUpdate struct {
	path    string // the installed rdl-app.exe
	newPath string // downloaded, verified new one; "" = nothing to do
	sum     string // its SHA-256 when it was checked
}

// fetchApp downloads the new desktop window for the one installed at path.
// path "" means none is installed. Releases have an amd64 build only.
func fetchApp(ctx context.Context, rel *update.Release, path, goarch string, w io.Writer) (*appUpdate, error) {
	a := &appUpdate{path: path}
	if path == "" {
		return a, nil
	}
	name := update.AppAssetName(rel.Tag, goarch)
	if _, ok := rel.FindAsset(name); !ok && goarch != "amd64" {
		fmt.Fprintf(w, "The desktop app is not updated: the release has no build of it for %s.\n", goarch)
		return a, nil
	}
	p, err := updateClient.FetchAsset(ctx, rel, name, "windows", filepath.Dir(path), nil)
	if err != nil {
		return nil, fmt.Errorf("could not get the new desktop app: %v (nothing was changed)", err)
	}
	sum, err := update.FileSum(p)
	if err != nil {
		os.Remove(p)
		return nil, err
	}
	a.newPath, a.sum = p, sum
	fmt.Fprintln(w, "Downloaded and verified the desktop app too.")
	return a, nil
}

func (a *appUpdate) discard() {
	if a.newPath != "" {
		os.Remove(a.newPath)
		a.newPath = ""
	}
}

// replace swaps the new window in. A window that is open keeps running the
// old program (Windows lets it be renamed), so the user is told to reopen it.
func (a *appUpdate) replace(w io.Writer) error {
	if a.newPath == "" {
		return nil
	}
	p := a.newPath
	a.newPath = ""
	open := inUse(a.path)
	if err := update.ReplaceChecked(a.path, p, a.sum, "windows"); err != nil {
		return err
	}
	if open {
		fmt.Fprintln(w, "The rdl window is open: close it and open it again to get the new one.")
	}
	return nil
}

// inUse reports whether a program is running: Windows (and Linux) refuse to
// open a running program for writing. Nothing is written.
func inUse(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	f.Close()
	return false
}

// repairApp runs when rdl is already the latest release: it replaces a
// desktop window that is not that release's (rdl 0.1.5 and older did not
// update it, and an update can fail on it alone).
func repairApp(ctx context.Context, rel *update.Release, checkOnly, yes bool, w io.Writer) error {
	path := installedApp()
	if path == "" {
		return nil
	}
	name := update.AppAssetName(rel.Tag, runtime.GOARCH)
	if _, ok := rel.FindAsset(name); !ok {
		return nil
	}
	sums, err := updateClient.Sums(ctx, rel)
	if err != nil {
		fmt.Fprintf(w, "Could not check the desktop app: %v\n", err)
		return nil
	}
	have, err := update.FileSum(path)
	if err != nil {
		fmt.Fprintf(w, "Could not check the desktop app: %v\n", err)
		return nil
	}
	if want, ok := sums[name]; !ok || want == have {
		return nil
	}
	fmt.Fprintf(w, "The desktop app (rdl-app.exe) is not the one of %s.\n", rel.Tag)
	if checkOnly {
		fmt.Fprintln(w, "Run `rdl update` to update it.")
		return exitError{code: 10}
	}
	if !yes {
		if !isInteractive() {
			return errors.New("not updating without asking: run `rdl update` in a terminal, or add -y")
		}
		if !confirm(w, "Update the desktop app now?") {
			fmt.Fprintln(w, "Not updated.")
			return nil
		}
	}
	a, err := fetchApp(ctx, rel, path, runtime.GOARCH, w)
	if err != nil {
		return err
	}
	if err := a.replace(w); err != nil {
		return fmt.Errorf("could not replace %s: %v (close the rdl window and try again)", path, err)
	}
	fmt.Fprintln(w, "Updated the desktop app.")
	return nil
}

// extensionNotice is what to tell the user about the browser extension when
// updating from this version to rel. rdl cannot update it: the browser loads
// it from a folder the user unzipped. It says nothing when the extension of
// both releases is the same file (the build is reproducible).
func extensionNotice(ctx context.Context, rel *update.Release) string {
	name := update.ExtensionAssetName(rel.Tag)
	if _, ok := rel.FindAsset(name); !ok {
		return ""
	}
	changed := "may have changed"
	if old, err := updateClient.ByTag(ctx, "v"+version); err == nil {
		was, err1 := updateClient.Sums(ctx, old)
		now, err2 := updateClient.Sums(ctx, rel)
		a, b := was[update.ExtensionAssetName(old.Tag)], now[name]
		if err1 == nil && err2 == nil && a != "" && b != "" {
			if a == b {
				return ""
			}
			changed = "changed too"
		}
	}
	return fmt.Sprintf("\nThe browser extension %s, and rdl cannot update it. If you use it:\n"+
		"  1. Download %s (Firefox: the -firefox.zip) from\n"+
		"     https://github.com/LintLabBuild/Lint-RDL/releases/tag/%s\n"+
		"  2. Unzip it over the folder you loaded the extension from.\n"+
		"  3. Press Reload on the browser's extensions page.\n", changed, name, rel.Tag)
}
