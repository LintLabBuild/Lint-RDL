//go:build linux

package power

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// System returns the executor for this OS: systemctl suspend, hibernate
// or poweroff (systemd-logind decides; polkit may ask for a password).
func System() Executor {
	p, err := findSystemctl(fileExists)
	return &linuxExec{systemctl: p, lookErr: err, run: runArgv, sysState: "/sys/power/state"}
}

// systemctlPaths are tried before PATH, so a writable folder early in
// PATH can't plant its own systemctl.
var systemctlPaths = []string{"/usr/bin/systemctl", "/bin/systemctl"}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// findSystemctl returns the absolute path of systemctl: a standard place
// first, else a PATH lookup that must give an absolute path.
func findSystemctl(exists func(string) bool) (string, error) {
	for _, p := range systemctlPaths {
		if exists(p) {
			return p, nil
		}
	}
	p, err := exec.LookPath("systemctl")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("systemctl found at a relative path %q", p)
	}
	return p, nil
}

type linuxExec struct {
	systemctl string
	lookErr   error
	run       func(argv []string) error
	sysState  string // kernel sleep states (has "disk" if hibernate works)
}

func (l *linuxExec) argv(a Action) ([]string, error) {
	verb := map[Action]string{Sleep: "suspend", Hibernate: "hibernate", Shutdown: "poweroff"}[a]
	if verb == "" {
		return nil, fmt.Errorf("unknown power action %q", a)
	}
	return []string{l.systemctl, verb}, nil
}

func (l *linuxExec) Check(a Action) error {
	if l.lookErr != nil || l.systemctl == "" {
		return errors.New("power actions need systemd (systemctl not found)")
	}
	if _, err := l.argv(a); err != nil {
		return err
	}
	if a == Hibernate {
		if b, err := os.ReadFile(l.sysState); err == nil && !strings.Contains(string(b), "disk") {
			return errors.New("hibernate is not available on this PC (the kernel offers no \"disk\" sleep state; it needs a swap area as large as RAM and a resume= setting)")
		}
	}
	return nil
}

func (l *linuxExec) Run(a Action) error {
	if err := l.Check(a); err != nil {
		return err
	}
	argv, _ := l.argv(a)
	if err := l.run(argv); err != nil {
		return fmt.Errorf("%s %s failed: %v (if it asks for authentication, allow it for your user with a polkit rule for org.freedesktop.login1.%s, or run rdl serve in your desktop session)",
			argv[0], argv[1], err, map[string]string{"suspend": "suspend", "hibernate": "hibernate", "poweroff": "power-off"}[argv[1]])
	}
	return nil
}
