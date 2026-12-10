package main

import "syscall"

// createNoWindow keeps a console program (schtasks, reg) started by the
// background service from opening a console window: the service runs
// without one when the browser extension started it, so every Setup page
// load would flash windows.
const createNoWindow = 0x08000000

func quietAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
