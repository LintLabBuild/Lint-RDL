//go:build !windows

package nativehost

import "syscall"

// detachAttr puts the started service in its own session, so it keeps
// running when the browser ends the host.
func detachAttr(bool) *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
