package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// installOpts are the choices of `rdl install`.
type installOpts struct {
	NoLaunch, NoPath, NoStartMenu, NoAutostart bool
	Dir                                        string
}

const installUsage = "usage: rdl install [--dir <folder>] [--root <download folder>] [--no-path] [--no-startmenu] [--no-autostart] [--no-launch] | rdl uninstall"

// cmdInstall installs rdl for this Windows user: copies it to
// %LOCALAPPDATA%\Programs\rdl, adds it to PATH and the Start menu, starts
// the tray app at login and turns the web page on (this PC only).
func cmdInstall(args []string, w io.Writer) error {
	fs := newFlags("install")
	noLaunch := fs.Bool("no-launch", false, "")
	dir := fs.String("dir", "", "")
	root := fs.String("root", "", "")
	noPath := fs.Bool("no-path", false, "")
	noMenu := fs.Bool("no-startmenu", false, "")
	noAuto := fs.Bool("no-autostart", false, "")
	if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
		return errors.New(installUsage)
	}
	opts := installOpts{NoLaunch: *noLaunch, Dir: *dir, NoPath: *noPath, NoStartMenu: *noMenu, NoAutostart: *noAuto}
	if runtime.GOOS != "windows" {
		return installRun(opts, w) // says what to do instead
	}
	if err := ensureConfig(*root); err != nil {
		return err
	}
	// A running service uses the old files and the old settings.
	cmdServe([]string{"--stop"}, io.Discard, io.Discard)
	return installRun(opts, w)
}

func cmdUninstall(args []string, w io.Writer) error {
	if len(args) > 0 {
		return errors.New(installUsage)
	}
	return uninstallRun(w)
}

// ensureConfig makes sure there is a save folder and that the web page is
// on (it only listens on this PC unless the user changes web.bind).
func ensureConfig(root string) error {
	var args []string
	if root != "" {
		args = []string{root}
	}
	if err := cmdSetup(args, io.Discard); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	changed := false
	if root != "" {
		// The folder chosen in the installer becomes the default save folder.
		abs, _ := filepath.Abs(root)
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return err
		}
		if len(cfg.Roots) == 0 || cfg.Roots[0] != abs {
			rest := []string{abs}
			for _, r := range cfg.Roots {
				if r != abs {
					rest = append(rest, r)
				}
			}
			cfg.Roots, changed = rest, true
		}
	}
	if !cfg.Web.Enabled {
		cfg.Web.Enabled, changed = true, true
	}
	if !changed {
		return nil
	}
	return cfg.Save()
}
