package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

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
var regRunner = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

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
		Connect: conn.Connect,
		Browser: browser,
		Logf:    func(f string, a ...any) { logger.Print(state.RedactText(fmt.Sprintf(f, a...))) },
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
			lines = append(lines, "Restart the browser if it was open. Then load the extension (docs/BROWSER.md).")
		}
	case "uninstall":
		lines, err = in.Uninstall()
	case "status":
		lines = in.Status()
	default:
		return usageErr
	}
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
	return err
}
