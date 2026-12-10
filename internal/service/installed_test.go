package service

import (
	"errors"
	"reflect"
	"testing"
)

// The Setup page shows whether start at login is set up; looking must
// change nothing.
func TestInstalled(t *testing.T) {
	f := &fakeRun{}
	a := &Autostart{GOOS: "linux", Exe: "/usr/local/bin/rdl", ConfigDir: t.TempDir(), Run: f.run, LookPath: found}
	if sup, inst := a.Installed(); !sup || inst {
		t.Fatalf("before install: %v %v", sup, inst)
	}
	if _, err := a.Install(); err != nil {
		t.Fatal(err)
	}
	if _, inst := a.Installed(); !inst {
		t.Fatal("unit written but not reported installed")
	}

	f = &fakeRun{}
	w := &Autostart{GOOS: "windows", Run: f.run}
	if sup, inst := w.Installed(); !sup || !inst {
		t.Fatalf("windows: %v %v", sup, inst)
	}
	if want := [][]string{{"schtasks", "/Query", "/TN", "rdl"}}; !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	w.Run = func(string, ...string) ([]byte, error) { return nil, errors.New("not found") }
	if _, inst := w.Installed(); inst {
		t.Fatal("missing task reported installed")
	}
	if sup, _ := (&Autostart{GOOS: "plan9"}).Installed(); sup {
		t.Fatal("unknown OS reported supported")
	}
}
