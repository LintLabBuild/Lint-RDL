package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/lintlabbuild/lint-rdl/internal/install"
	"github.com/lintlabbuild/lint-rdl/internal/update"
)

// trayUpdate is the tray app part of an update.
type trayUpdate struct {
	newPath string // downloaded, verified setup file (becomes rdl-tray.exe)
	install bool   // rdl is installed: restart the tray app afterwards
}

// fetchTray downloads the new tray app when rdl is installed: the release's
// one-file setup is the tray app, so it replaces rdl-tray.exe as it is.
func fetchTray(ctx context.Context, rel *update.Release, dir string, w io.Writer) (*trayUpdate, error) {
	t := &trayUpdate{}
	if !install.Installed() {
		return t, nil
	}
	if _, err := os.Stat(install.TrayPath()); err != nil {
		return t, nil
	}
	t.install = true
	p, err := updateClient.FetchAsset(ctx, rel, update.SetupAssetName(rel.Tag, runtime.GOARCH), "windows", dir, nil)
	if err != nil {
		return nil, fmt.Errorf("could not get the new tray app: %v (nothing was changed)", err)
	}
	t.newPath = p
	fmt.Fprintln(w, "Downloaded and verified the tray app too.")
	return t, nil
}

func (t *trayUpdate) stop() {
	if t.install {
		install.StopTray()
	}
}

func (t *trayUpdate) discard() {
	if t.newPath != "" {
		os.Remove(t.newPath)
		t.newPath = ""
	}
}

func (t *trayUpdate) replace() error {
	if t.newPath == "" {
		return nil
	}
	p := t.newPath
	t.newPath = ""
	return update.Replace(install.TrayPath(), p, "windows")
}

// start brings the tray app (and with it the service) back. It reports
// whether it did.
func (t *trayUpdate) start(w io.Writer) bool {
	if !t.install {
		return false
	}
	if err := install.StartTray(); err != nil {
		fmt.Fprintf(w, "Could not start the tray app: %v (start it from the Start menu)\n", err)
		return false
	}
	return true
}
