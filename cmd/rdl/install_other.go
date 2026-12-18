//go:build !windows

package main

import (
	"errors"
	"io"
)

var errInstallWindows = errors.New("rdl install is for Windows. On Linux use `rdl serve --install` (systemd user unit); on macOS start `rdl serve` from a launchd agent")

func installRun(installOpts, io.Writer) error { return errInstallWindows }

func uninstallRun(io.Writer) error { return errInstallWindows }
