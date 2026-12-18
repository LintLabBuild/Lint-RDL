//go:build !windows

package install

import (
	"errors"
	"io"
)

// Options are the choices of Install.
type Options struct {
	NoLaunch                         bool // do not start the tray app afterwards
	Version                          string
	Dir, SrcDir                      string
	NoPath, NoStartMenu, NoAutostart bool
}

var errWindowsOnly = errors.New("rdl install is for Windows. On Linux use `rdl serve --install` (systemd); on macOS start `rdl serve` from a launchd agent")

// DefaultDir is "" off Windows.
func DefaultDir() string { return "" }

// Dir is where rdl is installed ("" off Windows).
func Dir() string { return "" }

// Installed is always false off Windows.
func Installed() bool { return false }

// Install is Windows only.
func Install(Options, io.Writer) error { return errWindowsOnly }

// Uninstall is Windows only.
func Uninstall(io.Writer) error { return errWindowsOnly }

// SetAutostart is Windows only.
func SetAutostart(bool) error { return errWindowsOnly }

// Autostart is always false off Windows.
func Autostart() bool { return false }

// TrayPath is "" off Windows.
func TrayPath() string { return "" }

// StopTray is a no-op off Windows.
func StopTray() bool { return false }

// StartTray is Windows only.
func StartTray() error { return errWindowsOnly }
