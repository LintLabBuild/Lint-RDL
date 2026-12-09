//go:build !windows && !linux && !darwin

package power

import "errors"

func keepAwake() func() { return func() {} }

// System returns an executor that refuses: no power actions on this OS.
func System() Executor { return noExec{} }

type noExec struct{}

func (noExec) Check(Action) error   { return errors.New("power actions are not supported on this OS") }
func (n noExec) Run(a Action) error { return n.Check(a) }
