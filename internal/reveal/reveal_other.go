//go:build !windows && !darwin

package reveal

import (
	"errors"
	"os/exec"
	"path/filepath"
)

// Show opens the folder holding path (never path itself).
func Show(path string) error {
	exe, err := exec.LookPath("xdg-open")
	if err != nil || !filepath.IsAbs(exe) {
		return errors.New("cannot open the folder: xdg-open is not installed")
	}
	cmd := exec.Command(exe, filepath.Dir(path))
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
