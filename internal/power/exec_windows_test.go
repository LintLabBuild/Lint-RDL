//go:build windows

package power

import (
	"errors"
	"strings"
	"testing"
)

// The Windows executor builds the exact command and DLL calls; nothing is
// run (the PC must not sleep in CI).
func TestWindowsExecutor(t *testing.T) {
	sys := System().(*winExec)
	if !strings.HasSuffix(strings.ToLower(sys.shutdownExe), `\system32\shutdown.exe`) || !strings.Contains(sys.shutdownExe, `:\`) {
		t.Fatalf("shutdown.exe path: %s", sys.shutdownExe)
	}
	// The DLL functions exist (found, not called).
	if err := procSetSuspendState.Find(); err != nil {
		t.Fatal(err)
	}
	if err := procIsPwrHibernateAllowed.Find(); err != nil {
		t.Fatal(err)
	}
	_ = isPwrHibernateAllowed() // read-only query, safe to call

	var argv []string
	var suspends []bool
	allowed := true
	w := &winExec{shutdownExe: `C:\Windows\System32\shutdown.exe`,
		run:              func(a []string) error { argv = a; return nil },
		suspend:          func(h bool) error { suspends = append(suspends, h); return nil },
		hibernateAllowed: func() bool { return allowed }}
	if err := w.Run(Shutdown); err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, "|") != `C:\Windows\System32\shutdown.exe|/s|/t|0|/c|rdl: downloads finished` {
		t.Fatalf("argv %q", argv)
	}
	w.Run(Sleep)
	w.Run(Hibernate)
	if len(suspends) != 2 || suspends[0] || !suspends[1] {
		t.Fatalf("SetSuspendState calls %v", suspends)
	}
	allowed = false
	if err := w.Run(Hibernate); err == nil || !strings.Contains(err.Error(), "powercfg /hibernate on") {
		t.Fatal(err)
	}
	if len(suspends) != 2 {
		t.Fatal("hibernated although not allowed")
	}
	w.run = func([]string) error { return errors.New("access denied") }
	if err := w.Run(Shutdown); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatal(err)
	}
}
