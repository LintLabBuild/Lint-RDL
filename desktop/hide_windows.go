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
