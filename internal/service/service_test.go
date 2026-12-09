package service

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeRun struct{ calls [][]string }

func (f *fakeRun) run(name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil, nil
}

func found(string) (string, error)   { return "/usr/bin/systemctl", nil }
func missing(string) (string, error) { return "", errors.New("not found") }

func TestSystemdUnit(t *testing.T) {
	cfg := t.TempDir()
	f := &fakeRun{}
	a := &Autostart{GOOS: "linux", Exe: "/opt/my apps/$HOME/rdl", ConfigDir: cfg, Env: map[string]string{"RDL_STATE_DIR": "/data/rdl 50% $x"}, Run: f.run, LookPath: found}
	msg, err := a.Install()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cfg, "systemd", "user", "rdl.service")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	unit := string(b)
	for _, want := range []string{
		// "$" would be expanded by systemd in ExecStart= (not in Environment=).
		"ExecStart=\"/opt/my apps/$$HOME/rdl\" serve\n",
		"Restart=on-failure\n",
		"WantedBy=default.target\n",
		"Environment=\"RDL_STATE_DIR=/data/rdl 50%% $x\"\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	want := [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", "rdl.service"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls %v", f.calls)
	}
	if !strings.Contains(msg, p) {
		t.Errorf("message %q", msg)
	}
	f.calls = nil
	if _, err := a.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("unit not removed")
	}
	want = [][]string{{"systemctl", "--user", "disable", "--now", "rdl.service"}, {"systemctl", "--user", "daemon-reload"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("uninstall calls %v", f.calls)
	}
}

func TestSystemctlMissing(t *testing.T) {
	cfg := t.TempDir()
	f := &fakeRun{}
	a := &Autostart{GOOS: "linux", Exe: "/usr/local/bin/rdl", ConfigDir: cfg, Run: f.run, LookPath: missing}
	msg, err := a.Install()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 || !strings.Contains(msg, a.UnitPath()) || !strings.Contains(msg, "systemctl was not found") {
		t.Fatalf("calls %v, message %q", f.calls, msg)
	}
}

func TestSchtasksArgs(t *testing.T) {
	f := &fakeRun{}
	a := &Autostart{GOOS: "windows", Exe: `C:\Program Files\rdl\rdl.exe`, Run: f.run, LookPath: found}
	if _, err := a.Install(); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"schtasks", "/Create", "/SC", "ONLOGON", "/TN", "rdl", "/TR", `"C:\Program Files\rdl\rdl.exe" serve`, "/F"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	f.calls = nil
	if _, err := a.Uninstall(); err != nil {
		t.Fatal(err)
	}
	want = [][]string{{"schtasks", "/Delete", "/TN", "rdl", "/F"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	if _, err := (&Autostart{GOOS: "darwin"}).Install(); err == nil {
		t.Fatal("macOS install should say it's not supported")
	}
}

func TestRotatingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), LogName)
	r := &RotatingFile{Path: p, MaxSize: 100, Keep: 3}
	line := []byte(strings.Repeat("x", 39) + "\n")
	for i := 0; i < 20; i++ {
		if _, err := r.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	r.Close()
	for _, n := range []string{p, p + ".1", p + ".2", p + ".3"} {
		st, err := os.Stat(n)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > 100 {
			t.Errorf("%s is %d bytes", n, st.Size())
		}
	}
	if _, err := os.Stat(p + ".4"); !os.IsNotExist(err) {
		t.Fatal("kept more than 3 old logs")
	}
}
