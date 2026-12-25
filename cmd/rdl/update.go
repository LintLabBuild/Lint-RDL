package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

const updateUsage = "usage: rdl update [--check] [-y]"

// updateClient is replaced in tests.
var updateClient = &update.Client{}

// cmdUpdate checks GitHub Releases for a newer rdl, asks, downloads the
// file for this computer, verifies its SHA-256 (and the signature of the
// checksum file, once rdl has a signing key) and replaces this program.
// It never updates without asking unless -y is given.
func cmdUpdate(args []string, w io.Writer) error {
	fs := newFlags("update")
	checkOnly := fs.Bool("check", false, "")
	yes := fs.Bool("y", false, "")
	if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
		return errors.New(updateUsage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	rel, err := updateClient.Latest(ctx)
	if err != nil {
		return fmt.Errorf("could not check for updates: %v", err)
	}
	if !update.Newer(rel.Tag, version) {
		fmt.Fprintf(w, "rdl %s is up to date (latest release: %s).\n", version, rel.Tag)
		// The same release: the desktop app may still be an older one.
		if !update.Newer(version, rel.Tag) {
			return repairApp(ctx, rel, *checkOnly, *yes, w)
		}
		return nil
	}
	fmt.Fprintf(w, "A newer rdl is available: %s (you have %s).\n", rel.Tag, version)
	if *checkOnly {
		fmt.Fprintln(w, "Run `rdl update` to install it.")
		return exitError{code: 10}
	}
	if !*yes {
		if !isInteractive() {
			return errors.New("not updating without asking: run `rdl update` in a terminal, or add -y")
		}
		if !confirm(w, "Update now?") {
			fmt.Fprintln(w, "Not updated.")
			return nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	newPath, err := updateClient.Fetch(ctx, rel, runtime.GOOS, runtime.GOARCH, filepath.Dir(exe), nil)
	if err != nil {
		return err
	}
	newSum, err := update.FileSum(newPath)
	if err != nil {
		os.Remove(newPath)
		return err
	}
	if update.Signed() {
		fmt.Fprintln(w, "Downloaded and verified (signed checksum, SHA-256 matches).")
	} else {
		fmt.Fprintln(w, "Downloaded and verified (SHA-256 matches; this rdl has no signing key, so the release signature was not checked).")
	}
	// Installed on Windows: the tray app (rdl-tray.exe) is updated too.
	tr, err := fetchTray(ctx, rel, filepath.Dir(exe), w)
	if err != nil {
		os.Remove(newPath)
		return err
	}
	// And the desktop window (rdl-app.exe), when it is installed.
	dapp, err := fetchApp(ctx, rel, installedApp(), runtime.GOARCH, w)
	if err != nil {
		os.Remove(newPath)
		tr.discard()
		return err
	}
	// Asked before anything is replaced: it compares with this version.
	extNote := extensionNotice(ctx, rel)
	// A running service keeps using the old program; stop it so the
	// downloads it holds are saved and resume on the next start. The tray
	// app goes first: it would start the service again.
	tr.stop()
	cmdServe([]string{"--stop"}, io.Discard, io.Discard)
	if err := update.ReplaceChecked(exe, newPath, newSum, runtime.GOOS); err != nil {
		tr.discard()
		dapp.discard()
		tr.start(w) // the old tray and service come back
		return fmt.Errorf("could not replace %s: %v (nothing was changed)", exe, err)
	}
	if err := tr.replace(); err != nil {
		fmt.Fprintf(w, "rdl.exe is updated, but the tray app was not: %v\n", err)
	}
	if err := dapp.replace(w); err != nil {
		fmt.Fprintf(w, "rdl.exe is updated, but the desktop app was not: %v\nClose the rdl window and run `rdl update` again.\n", err)
	}
	if tr.start(w) {
		fmt.Fprintf(w, "Updated to %s. rdl restarted: its tray icon is back and the service starts with it.\n", rel.Tag)
	} else {
		fmt.Fprintf(w, "Updated to %s. Start rdl again (`rdl serve`, or the tray icon) to use it.\n", rel.Tag)
	}
	fmt.Fprint(w, extNote)
	return nil
}
