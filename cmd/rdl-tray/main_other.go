//go:build !windows

// Command rdl-tray is the Windows tray app for rdl.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "rdl-tray is the Windows tray app. On Linux use `rdl serve --install`.")
	os.Exit(1)
}
