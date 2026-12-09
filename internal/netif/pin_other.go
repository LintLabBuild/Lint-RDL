//go:build !linux && !windows && !darwin

package netif

import "errors"

func pinSocket(uintptr, string, Iface) error {
	return errors.New("pinning connections to a network adapter is not supported on this OS")
}
