//go:build !windows

package api

import (
	"fmt"
	"os"
	"syscall"
)

// privateDir makes sure dir belongs to this user and only this user can
// enter it, so nobody else can reach the socket, even in the moment
// between creating it and its chmod. A state folder that is open to others
// (made by hand, or by another tool) is tightened to 0700; one that belongs
// to another account is refused.
func privateDir(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("state folder %s is not a folder", dir)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return fmt.Errorf("state folder %s belongs to another user (uid %d); refusing to put the rdl socket there", dir, sys.Uid)
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("make the state folder user-only: %w", err)
		}
	}
	return nil
}
