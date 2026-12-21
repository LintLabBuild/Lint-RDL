package main

import (
	"testing"

	"github.com/wailsapp/wails/v2/pkg/options"
)

// A second launch must hand over to the open window, not add another one.
func TestOneWindow(t *testing.T) {
	app := &App{}
	o := appOptions(app)
	l := o.SingleInstanceLock
	if l == nil || l.UniqueId == "" || l.OnSecondInstanceLaunch == nil {
		t.Fatal("single-instance lock is not set up")
	}
	if o.OnStartup == nil {
		t.Fatal("the window context is never stored, so it cannot be raised")
	}
	// A second launch while the first is still starting must not crash.
	l.OnSecondInstanceLaunch(options.SecondInstanceData{})
}
