package reveal

import "os/exec"

// Show opens the folder holding path in Finder, with path selected.
func Show(path string) error {
	cmd := exec.Command("/usr/bin/open", "-R", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
