package main

import (
	"errors"
	"io"
	"runtime"
)

const installUsage = "usage: rdl install [--no-launch] | rdl uninstall"

// cmdInstall installs rdl for this Windows user: copies it to
// %LOCALAPPDATA%\Programs\rdl, adds it to PATH and the Start menu, starts
// the tray app at login and turns the web page on (this PC only).
func cmdInstall(args []string, w io.Writer) error {
	fs := newFlags("install")
	noLaunch := fs.Bool("no-launch", false, "")
	if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
		return errors.New(installUsage)
	}
	if runtime.GOOS != "windows" {
		return installRun(*noLaunch, w) // says what to do instead
	}
	if err := ensureConfig(); err != nil {
		return err
	}
	// A running service uses the old files and the old settings.
	cmdServe([]string{"--stop"}, io.Discard, io.Discard)
	return installRun(*noLaunch, w)
}

func cmdUninstall(args []string, w io.Writer) error {
	if len(args) > 0 {
		return errors.New(installUsage)
	}
	return uninstallRun(w)
}

// ensureConfig makes sure there is a save folder and that the web page is
// on (it only listens on this PC unless the user changes web.bind).
func ensureConfig() error {
	if err := cmdSetup(nil, io.Discard); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.Web.Enabled {
		return nil
	}
	cfg.Web.Enabled = true
	return cfg.Save()
}
