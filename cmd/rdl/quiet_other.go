//go:build !windows

package main

import "syscall"

func quietAttr() *syscall.SysProcAttr { return nil }
