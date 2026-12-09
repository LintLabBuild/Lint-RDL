//go:build windows

package power

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var (
	// Loaded by full path from System32 (never from the current or the
	// program's folder: no DLL planting).
	powrprof                  = syscall.NewLazyDLL(filepath.Join(systemRoot(), "System32", "powrprof.dll"))
	procSetSuspendState       = powrprof.NewProc("SetSuspendState")
	procIsPwrHibernateAllowed = powrprof.NewProc("IsPwrHibernateAllowed")
)

// System returns the Windows executor: SetSuspendState for sleep and
// hibernate (hibernate only if IsPwrHibernateAllowed), and
// %SystemRoot%\System32\shutdown.exe /s /t 0 for shut down (fixed
// arguments, no shell).
func System() Executor {
	return &winExec{
		shutdownExe:      filepath.Join(systemRoot(), "System32", "shutdown.exe"),
		run:              runArgv,
		suspend:          setSuspendState,
		hibernateAllowed: isPwrHibernateAllowed,
	}
}

func systemRoot() string {
	root := os.Getenv("SystemRoot")
	if root == "" || !filepath.IsAbs(root) {
		root = `C:\Windows`
	}
	return root
}

type winExec struct {
	shutdownExe      string
	run              func(argv []string) error
	suspend          func(hibernate bool) error
	hibernateAllowed func() bool
}

// shutdownArgv is the exact shut down command line.
func (w *winExec) shutdownArgv() []string {
	return []string{w.shutdownExe, "/s", "/t", "0", "/c", "rdl: downloads finished"}
}

func (w *winExec) Check(a Action) error {
	switch a {
	case Sleep, Shutdown:
		return nil
	case Hibernate:
		if !w.hibernateAllowed() {
			return errors.New("hibernate is turned off on this PC (turn it on with `powercfg /hibernate on` as administrator, or use sleep)")
		}
		return nil
	}
	return fmt.Errorf("unknown power action %q", a)
}

func (w *winExec) Run(a Action) error {
	if err := w.Check(a); err != nil {
		return err
	}
	switch a {
	case Sleep:
		return w.suspend(false)
	case Hibernate:
		return w.suspend(true)
	}
	if err := w.run(w.shutdownArgv()); err != nil {
		return fmt.Errorf("shutdown.exe failed: %v", err)
	}
	return nil
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// setSuspendState calls SetSuspendState(hibernate, force=FALSE,
// wakeupEventsDisabled=FALSE).
func setSuspendState(hibernate bool) error {
	if err := procSetSuspendState.Find(); err != nil {
		return err
	}
	r, _, err := procSetSuspendState.Call(boolArg(hibernate), 0, 0)
	if r == 0 {
		return fmt.Errorf("suspend failed (SetSuspendState): %v", err)
	}
	return nil
}

func isPwrHibernateAllowed() bool {
	if procIsPwrHibernateAllowed.Find() != nil {
		return false
	}
	r, _, _ := procIsPwrHibernateAllowed.Call()
	return r != 0
}
