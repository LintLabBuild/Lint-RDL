//go:build !windows

package winsec

import "errors"

var errDPAPI = errors.New("this was encrypted with Windows DPAPI and can only be read on that Windows account")

// protect is a no-op outside Windows: secret files are 0600 in the
// user-only config folder.
func protect([]byte) ([]byte, error) { return nil, nil }

func unprotect([]byte) ([]byte, error) { return nil, errDPAPI }
