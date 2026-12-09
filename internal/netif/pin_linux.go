package netif

import (
	"errors"
	"syscall"
)

// pinSocket uses SO_BINDTODEVICE. Without CAP_NET_RAW the kernel answers
// EPERM; the caller then relies on the source-address bind.
func pinSocket(fd uintptr, _ string, it Iface) error {
	err := syscall.BindToDevice(int(fd), it.Name)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		return errNeedCap
	}
	return err
}
