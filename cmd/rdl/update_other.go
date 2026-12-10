//go:build !windows

package main

import (
	"context"
	"io"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

// trayUpdate is the Windows tray app part of an update: nothing elsewhere.
type trayUpdate struct{}

func fetchTray(context.Context, *update.Release, string, io.Writer) (*trayUpdate, error) {
	return &trayUpdate{}, nil
}

func (t *trayUpdate) stop()                {}
func (t *trayUpdate) discard()             {}
func (t *trayUpdate) replace() error       { return nil }
func (t *trayUpdate) start(io.Writer) bool { return false }
