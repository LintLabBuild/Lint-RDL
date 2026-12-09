//go:build !windows

package main

import (
	"os"
	"os/exec"
)

// noEcho turns terminal echo off (stty) and returns the undo.
func noEcho(f *os.File) func() {
	off := exec.Command("stty", "-echo")
	off.Stdin = f
	if off.Run() != nil {
		return func() {}
	}
	return func() {
		on := exec.Command("stty", "echo")
		on.Stdin = f
		on.Run()
	}
}
