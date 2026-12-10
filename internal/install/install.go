// Package install puts rdl on a Windows PC like a normal program: files in
// %LOCALAPPDATA%\Programs\rdl, that folder on the user's PATH, a Start menu
// shortcut, an "Apps" entry to uninstall it, and the tray app at login.
// Everything is per-user; nothing needs administrator rights.
package install

import "strings"

// AppName is the folder, shortcut and registry name.
const AppName = "rdl"

// PathAdd returns path with dir added at the end (unless it is already in
// it, compared without case and a trailing backslash) and whether it changed.
func PathAdd(path, dir string) (string, bool) {
	for _, p := range strings.Split(path, ";") {
		if samePath(p, dir) {
			return path, false
		}
	}
	if path == "" {
		return dir, true
	}
	return strings.TrimRight(path, ";") + ";" + dir, true
}

// PathRemove returns path without dir and whether it changed.
func PathRemove(path, dir string) (string, bool) {
	var keep []string
	changed := false
	for _, p := range strings.Split(path, ";") {
		if samePath(p, dir) {
			changed = true
			continue
		}
		keep = append(keep, p)
	}
	return strings.Join(keep, ";"), changed
}

func samePath(a, b string) bool {
	a = strings.TrimRight(strings.TrimSpace(a), `\/`)
	b = strings.TrimRight(strings.TrimSpace(b), `\/`)
	return a != "" && strings.EqualFold(a, b)
}
