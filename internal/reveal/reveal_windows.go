package reveal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Show opens the folder holding path, with path selected.
func Show(path string) error {
	root := os.Getenv("SystemRoot")
	if root == "" || strings.ContainsRune(path, '"') {
		return errors.New("cannot open the folder")
	}
	exe := filepath.Join(root, "explorer.exe")
	cmd := exec.Command(exe)
	// Explorer parses its own command line: only the path may be quoted.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Explorer exits with 1 even when it worked.
	go cmd.Wait()
	return nil
}
