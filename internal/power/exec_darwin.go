//go:build darwin

package power

import (
	"errors"
	"fmt"
)

// System returns the executor for macOS: `pmset sleepnow` for sleep and
// `shutdown -h now` for shut down (needs root, so usually it fails with a
// clear error). Hibernate isn't offered. Best effort, untested.
func System() Executor { return &darwinExec{run: runArgv} }

type darwinExec struct{ run func(argv []string) error }

func (d *darwinExec) argv(a Action) ([]string, error) {
	switch a {
	case Sleep:
		return []string{"/usr/bin/pmset", "sleepnow"}, nil
	case Shutdown:
		return []string{"/sbin/shutdown", "-h", "now"}, nil
	case Hibernate:
		return nil, errors.New("hibernate is not supported on macOS; use sleep (macOS hibernates by itself when it needs to)")
	}
	return nil, fmt.Errorf("unknown power action %q", a)
}

func (d *darwinExec) Check(a Action) error { _, err := d.argv(a); return err }

func (d *darwinExec) Run(a Action) error {
	argv, err := d.argv(a)
	if err != nil {
		return err
	}
	if err := d.run(argv); err != nil {
		if a == Shutdown {
			return fmt.Errorf("shutdown failed: %v (on macOS it needs root; use sleep instead)", err)
		}
		return err
	}
	return nil
}
