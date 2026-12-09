package main

import (
	"os"
	"syscall"
)

var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// noEcho turns console echo off and returns the undo.
func noEcho(f *os.File) func() {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) != nil {
		return func() {}
	}
	const enableEchoInput = 0x0004
	if r, _, _ := setConsoleMode.Call(uintptr(h), uintptr(mode&^enableEchoInput)); r == 0 {
		return func() {}
	}
	return func() { setConsoleMode.Call(uintptr(h), uintptr(mode)) }
}
