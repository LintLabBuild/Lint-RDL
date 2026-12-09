//go:build !windows

package telegram

import "errors"

var errDPAPI = errors.New("the token was encrypted with Windows DPAPI and can only be read on that Windows account")

// protect is a no-op outside Windows: the token file is 0600 in the
// user-only config folder.
func protect([]byte) ([]byte, error) { return nil, nil }

func unprotect([]byte) ([]byte, error) { return nil, errDPAPI }
