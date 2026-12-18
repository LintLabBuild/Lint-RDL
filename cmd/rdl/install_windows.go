package main

import (
	"io"

	"github.com/lintlabbuild/lint-rdl/internal/install"
)

func installRun(o installOpts, w io.Writer) error {
	return install.Install(install.Options{NoLaunch: o.NoLaunch, Version: version, Dir: o.Dir,
		NoPath: o.NoPath, NoStartMenu: o.NoStartMenu, NoAutostart: o.NoAutostart}, w)
}

func uninstallRun(w io.Writer) error { return install.Uninstall(w) }
