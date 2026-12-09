package nativehost

import (
	"path/filepath"
	"strings"
)

// LaunchedByBrowser reports whether rdl's arguments are the ones a browser
// passes when it starts a native messaging host directly from the manifest
// (the manifest "path" is rdl itself, without arguments):
//   - Chrome, Edge, Brave: the caller's origin, "chrome-extension://<id>/",
//     and on Windows also "--parent-window=<n>";
//   - Firefox: the manifest's path and the extension ID.
//
// It returns the browser name to use by default.
func LaunchedByBrowser(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	if strings.HasPrefix(args[0], "chrome-extension://") {
		return "chrome", true
	}
	if len(args) >= 2 && args[1] == FirefoxID && strings.EqualFold(filepath.Ext(args[0]), ".json") {
		return "firefox", true
	}
	return "", false
}
