//go:build linux

package power

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxExecutorCommands(t *testing.T) {
	var got [][]string
	st := filepath.Join(t.TempDir(), "state")
	os.WriteFile(st, []byte("freeze mem disk\n"), 0o600)
	l := &linuxExec{systemctl: "/usr/bin/systemctl", sysState: st, run: func(argv []string) error { got = append(got, argv); return nil }}
	for _, a := range []Action{Sleep, Hibernate, Shutdown} {
		if err := l.Run(a); err != nil {
			t.Fatal(err)
		}
	}
	want := "/usr/bin/systemctl suspend|/usr/bin/systemctl hibernate|/usr/bin/systemctl poweroff"
	var lines []string
	for _, g := range got {
		lines = append(lines, strings.Join(g, " "))
	}
	if strings.Join(lines, "|") != want {
		t.Fatalf("got %q", lines)
	}
	// No hibernate in the kernel: refused before running anything.
	os.WriteFile(st, []byte("freeze mem\n"), 0o600)
	if err := l.Run(Hibernate); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatal(err)
	}
	// polkit refusal: the error says how to fix it.
	l.run = func([]string) error { return errors.New("Interactive authentication required.") }
	if err := l.Run(Shutdown); err == nil || !strings.Contains(err.Error(), "polkit") || !strings.Contains(err.Error(), "power-off") {
		t.Fatal(err)
	}
	// No systemd.
	l.systemctl, l.lookErr = "", errors.New("not found")
	if err := l.Check(Sleep); err == nil {
		t.Fatal("no systemctl accepted")
	}
}
