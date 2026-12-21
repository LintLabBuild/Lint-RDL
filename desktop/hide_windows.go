package main

import (
	"os/exec"
	"syscall"
)

const detachedProcess = 0x00000008

// hide runs the service without a console window, detached from this one.
func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: detachedProcess | 0x08000000}
}

// allowForeground lets a window that is already open raise itself: Windows
// gives that right to the program the user just started, not to the old one.
func allowForeground() {
	const anyProcess = ^uintptr(0) // ASFW_ANY
	syscall.NewLazyDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(anyProcess)
}
