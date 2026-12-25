package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lintlabbuild/lint-rdl/extension"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/nativehost"
	"github.com/lintlabbuild/lint-rdl/internal/service"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// startService is replaced in tests so they never start a real service.
var startService = func() error {
	exe, err := rdlPath()
	if err != nil {
		return err
	}
	return nativehost.StartDetached(exe, "serve")
}

// regRunner runs reg.exe (Windows); replaced in tests.
var regRunner = quietRun

// rdlPath is the absolute path of this rdl executable.
func rdlPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return filepath.Abs(exe)
}

// extensionDir is where rdl keeps the extension for "Load unpacked".
func extensionDir() string { return filepath.Join(config.StateDir(), "extension") }

// syncExtension brings that folder up to this rdl's extension. It runs when
// the service starts and when the extension asks.
func syncExtension() (build, dir string, err error) {
	chrome, _, err := extension.Embedded()
	if err != nil {
		return "", "", err
	}
	dir = extensionDir()
	if err := chrome.Sync(dir); err != nil {
		return "", "", fmt.Errorf("could not write the extension to %s: %w", dir, err)
	}
	return chrome.Build, dir, nil
}

// cmdNativeHost serves the browser extension on stdin/stdout. stdout
// carries only protocol frames: logs go to native-host.log in the state
// folder, every line through RedactText.
func cmdNativeHost(browser string, stdout io.Writer) error {
	sd := config.StateDir()
	var logw io.Writer = io.Discard
	if err := os.MkdirAll(sd, 0o700); err == nil {
		lf := &service.RotatingFile{Path: filepath.Join(sd, "native-host.log")}
		defer lf.Close()
		logw = lf
	}
	logger := log.New(logw, fmt.Sprintf("rdl native-host[%d]: ", os.Getpid()), log.LstdFlags)
	conn := &nativehost.Connector{Find: nativehost.ClientFinder(sd), Start: startService}
	defer conn.Close()
	h := &nativehost.Host{
		Connect:   conn.Connect,
		Browser:   browser,
		Extension: syncExtension,
		Logf:      func(f string, a ...any) { logger.Print(state.RedactText(fmt.Sprintf(f, a...))) },
	}
	ctx, cancel := signalContext()
	defer cancel()
	return h.Serve(ctx, stdin, stdout)
}

// browserInstaller registers this rdl with the browsers (dir: a custom
// NativeMessagingHosts folder, or "").
func browserInstaller(dir string) (nativehost.Installer, error) {
	exe, err := rdlPath()
	if err != nil {
		return nativehost.Installer{}, err
	}
	home, _ := os.UserHomeDir()
	return nativehost.Installer{GOOS: runtime.GOOS, Home: home, ConfigDir: config.ConfigDir(), Exe: exe, Dir: dir, Run: regRunner}, nil
}

func cmdBrowser(args []string, w io.Writer) error {
	fs := newFlags("browser")
	dir := fs.String("dir", "", "")
	extID := fs.String("extension-id", "", "")
	pos, err := parseInterspersed(fs, args)
	usageErr := errors.New("usage: rdl browser install|uninstall|status [--dir <NativeMessagingHosts folder>] [--extension-id <id>]")
	if err != nil || len(pos) != 1 {
		return usageErr
	}
	in, err := browserInstaller(*dir)
	if err != nil {
		return err
	}
	if *extID != "" {
		in.ExtraIDs = []string{*extID}
	}
	var lines []string
	switch pos[0] {
	case "install":
		lines, err = in.Install()
		if err == nil {
			lines = append([]string{"Registered rdl with your browsers (extension ID " + nativehost.ChromeExtensionID + ", Firefox " + nativehost.FirefoxID + "):"}, lines...)
			if _, extDir, serr := syncExtension(); serr != nil {
				lines = append(lines, serr.Error())
			} else {
				lines = append(lines, "Restart the browser if it was open. Then, on the browser's extensions page, turn on Developer mode, click \"Load unpacked\" and pick:",
					"  "+extDir, "Chrome, Edge and Brave then update the extension together with rdl (docs/BROWSER.md).")
			}
		}
	case "uninstall":
		lines, err = in.Uninstall()
	case "status":
		lines = append(in.Status(), "extension folder (Load unpacked): "+extensionDir())
	default:
		return usageErr
	}
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
	return err
}
