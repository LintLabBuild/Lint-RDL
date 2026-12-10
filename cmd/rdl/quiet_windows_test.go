package main

import "testing"

// The Setup page's status runs schtasks and reg from the background
// service; those must not open console windows.
func TestQuietCommandNoWindow(t *testing.T) {
	c := quietCommand("schtasks", "/Query")
	if c.SysProcAttr == nil || c.SysProcAttr.CreationFlags&createNoWindow == 0 || !c.SysProcAttr.HideWindow {
		t.Fatalf("SysProcAttr = %+v, want CREATE_NO_WINDOW", c.SysProcAttr)
	}
}
