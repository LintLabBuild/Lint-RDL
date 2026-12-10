package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// UnitName is the systemd user unit; TaskName the Windows scheduled task.
const (
	UnitName = "rdl.service"
	TaskName = "rdl"
)

// Autostart registers `rdl serve` to start when the user logs in: a
// systemd user unit on Linux, a Task Scheduler entry on Windows. Run and
// LookPath are injectable so tests never touch the real system.
type Autostart struct {
	GOOS      string
	Exe       string            // absolute path of rdl
	ConfigDir string            // user config dir (~/.config); the unit goes in ConfigDir/systemd/user
	Env       map[string]string // RDL_* variables to keep (custom config/state folders)
	Run       func(name string, args ...string) ([]byte, error)
	LookPath  func(string) (string, error)
}

// DefaultAutostart describes this machine.
func DefaultAutostart(goos string) (*Autostart, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		if h, err := os.UserHomeDir(); err == nil {
			cfg = filepath.Join(h, ".config")
		}
	}
	env := map[string]string{}
	for _, k := range []string{"RDL_CONFIG", "RDL_CONFIG_DIR", "RDL_STATE_DIR"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	return &Autostart{GOOS: goos, Exe: exe, ConfigDir: cfg, Env: env,
		Run: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
		LookPath: exec.LookPath,
	}, nil
}

// UnitPath is where the systemd user unit is written.
func (a *Autostart) UnitPath() string {
	return filepath.Join(a.ConfigDir, "systemd", "user", UnitName)
}

// systemdQuote quotes one word for ExecStart= / Environment=.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", " ")
	return `"` + r.Replace(s) + `"`
}

// Unit is the systemd user unit text.
func (a *Autostart) Unit() string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=rdl download manager (background service)\nAfter=network-online.target\n\n[Service]\n")
	keys := make([]string, 0, len(a.Env))
	for k := range a.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("Environment=" + systemdQuote(k+"="+a.Env[k]) + "\n")
	}
	// systemd expands $VAR in ExecStart= (not in Environment=): a literal
	// "$" in the path is written "$$".
	b.WriteString("ExecStart=" + strings.ReplaceAll(systemdQuote(a.Exe), "$", "$$") + " serve\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

// TaskArgs are the schtasks arguments that create the logon task.
func (a *Autostart) TaskArgs() []string {
	return []string{"/Create", "/SC", "ONLOGON", "/TN", TaskName, "/TR", `"` + a.Exe + `" serve`, "/F"}
}

// Installed reports whether start at login is supported here and set up:
// the systemd user unit exists (Linux), or the "rdl" scheduled task does
// (Windows). It only looks; it changes nothing.
func (a *Autostart) Installed() (supported, installed bool) {
	switch a.GOOS {
	case "linux":
		_, err := os.Stat(a.UnitPath())
		return true, err == nil
	case "windows":
		_, err := a.Run("schtasks", "/Query", "/TN", TaskName)
		return true, err == nil
	}
	return false, false
}

// Install registers the service and returns what to tell the user.
func (a *Autostart) Install() (string, error) {
	switch a.GOOS {
	case "linux":
		p := a.UnitPath()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(a.Unit()), 0o644); err != nil {
			return "", err
		}
		if _, err := a.LookPath("systemctl"); err != nil {
			return fmt.Sprintf("Wrote %s, but systemctl was not found.\nStart `rdl serve` at login with your init system, or run it by hand.", p), nil
		}
		if out, err := a.Run("systemctl", "--user", "daemon-reload"); err != nil {
			return "", fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := a.Run("systemctl", "--user", "enable", "--now", UnitName); err != nil {
			return "", fmt.Errorf("systemctl --user enable --now %s: %v: %s", UnitName, err, strings.TrimSpace(string(out)))
		}
		return fmt.Sprintf("Installed %s and started it.\nIt starts when you log in. Logs: `journalctl --user -u rdl` or rdl-service.log in the state folder.\nTo keep it running while logged out: `loginctl enable-linger $USER`.", p), nil
	case "windows":
		if out, err := a.Run("schtasks", a.TaskArgs()...); err != nil {
			return "", fmt.Errorf("schtasks /Create: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return "Registered the Task Scheduler entry \"rdl\": `rdl serve` starts when you log in.\nStart it now with `rdl serve` (or log out and in).", nil
	}
	return "", errors.New("start at login is supported on Linux (systemd) and Windows (Task Scheduler); run `rdl serve` from your own startup tool")
}

// Uninstall removes the registration.
func (a *Autostart) Uninstall() (string, error) {
	switch a.GOOS {
	case "linux":
		p := a.UnitPath()
		if _, err := a.LookPath("systemctl"); err == nil {
			a.Run("systemctl", "--user", "disable", "--now", UnitName) // may not be enabled
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if _, err := a.LookPath("systemctl"); err == nil {
			a.Run("systemctl", "--user", "daemon-reload")
		}
		return "Removed " + p + " (the service no longer starts at login).", nil
	case "windows":
		if out, err := a.Run("schtasks", "/Delete", "/TN", TaskName, "/F"); err != nil {
			return "", fmt.Errorf("schtasks /Delete: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return "Removed the Task Scheduler entry \"rdl\".", nil
	}
	return "", errors.New("start at login is supported on Linux and Windows only")
}
