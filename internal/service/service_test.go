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
	if _, err := (&Autostart{GOOS: "plan9"}).Install(); err == nil {
		t.Fatal("an unknown OS should say it's not supported")
	}
}

func TestLaunchdAgent(t *testing.T) {
	home := t.TempDir()
	f := &fakeRun{}
	a := &Autostart{GOOS: "darwin", Exe: "/Applications/R&D/rdl", Home: home, UID: 501, LogPath: "/tmp/rdl.log",
		Env: map[string]string{"RDL_STATE_DIR": "/data/<x>"}, Run: f.run, LookPath: found}
	if sup, inst := a.Installed(); !sup || inst {
		t.Fatalf("before install: %v %v", sup, inst)
	}
	if _, err := a.Install(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", "com.lintlab.rdl.plist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<string>com.lintlab.rdl</string>", "<string>/Applications/R&amp;D/rdl</string><string>serve</string>",
		"<key>RunAtLoad</key><true/>", "<key>RDL_STATE_DIR</key><string>/data/&lt;x&gt;</string>", "/tmp/rdl.log"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("plist lacks %q:\n%s", want, b)
		}
	}
	wantCalls := [][]string{{"launchctl", "bootout", "gui/501/com.lintlab.rdl"}, {"launchctl", "bootstrap", "gui/501", a.PlistPath()}}
	if !reflect.DeepEqual(f.calls, wantCalls) {
		t.Fatalf("calls %q", f.calls)
	}
	if sup, inst := a.Installed(); !sup || !inst {
		t.Fatalf("after install: %v %v", sup, inst)
	}
	f.calls = nil
	if _, err := a.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.calls, [][]string{{"launchctl", "bootout", "gui/501/com.lintlab.rdl"}}) {
		t.Fatalf("calls %q", f.calls)
	}
	if _, err := os.Stat(a.PlistPath()); !os.IsNotExist(err) {
		t.Fatal("plist still there")
	}
	if _, err := a.Uninstall(); err != nil {
		t.Fatalf("second uninstall: %v", err)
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

func TestSchtasksUninstallWhenAbsent(t *testing.T) {
	a := &Autostart{GOOS: "windows", Exe: `C:\rdl.exe`, LookPath: found,
		Run: func(string, ...string) ([]byte, error) {
			return []byte("ERROR: The system cannot find the file specified."), errors.New("exit status 1")
		}}
	msg, err := a.Uninstall()
	if err != nil || !strings.Contains(msg, "nothing to remove") {
		t.Fatalf("%q %v", msg, err)
	}
}
