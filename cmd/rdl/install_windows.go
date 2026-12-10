package main

import (
	"io"

	"github.com/lintlabbuild/lint-rdl/internal/install"
)

func installRun(noLaunch bool, w io.Writer) error {
	return install.Install(install.Options{NoLaunch: noLaunch, Version: version}, w)
}

func uninstallRun(w io.Writer) error { return install.Uninstall(w) }
