//go:build !dev && !production && !bindings

// Without Wails' build tags the program compiles but only shows an error
// box, so refuse to compile it at all.

package main

var _ = buildWithTagsDesktopProduction
