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
// file for this computer, verifies its SHA-256 and replaces this program.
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
	fmt.Fprintln(w, "Downloaded and verified (SHA-256 matches).")
	// A running service keeps using the old program; stop it so the
	// downloads it holds are saved and resume on the next start.
	cmdServe([]string{"--stop"}, io.Discard, io.Discard)
	if err := update.Replace(exe, newPath, runtime.GOOS); err != nil {
		return fmt.Errorf("could not replace %s: %v (nothing was changed)", exe, err)
	}
	fmt.Fprintf(w, "Updated to %s. Start rdl again (`rdl serve`, or the tray icon) to use it.\n", rel.Tag)
	return nil
}
