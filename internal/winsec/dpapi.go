package winsec

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// dpapiPrefix marks a secret protected with Windows DPAPI.
const dpapiPrefix = "dpapi:"

// ErrDamaged: a stored secret has the DPAPI marker but is not valid.
var ErrDamaged = errors.New("the stored secret is damaged")

// Seal returns the text to store for secret. On Windows it is encrypted
// for the current user with DPAPI (CryptProtectData), so a copy of the
// file is useless elsewhere; elsewhere it is returned unchanged (the
// file is 0600 in the user-only config folder). A plain secret that
// itself starts with the DPAPI marker is refused, since it could not be
// told apart when read back.
func Seal(secret string) (string, error) {
	prot, err := protect([]byte(secret))
	if err != nil {
		return "", fmt.Errorf("protect the secret: %w", err)
	}
	if prot != nil {
		return dpapiPrefix + base64.StdEncoding.EncodeToString(prot), nil
	}
	if strings.HasPrefix(secret, dpapiPrefix) {
		return "", errors.New(`the secret can't start with "dpapi:"`)
	}
	return secret, nil
}

// Open reverses Seal. Text without the DPAPI marker is plain and is
// returned as it is (files written before encryption was added).
func Open(stored string) (string, error) {
	rest, found := strings.CutPrefix(stored, dpapiPrefix)
	if !found {
		return stored, nil
	}
	enc, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return "", ErrDamaged
	}
	plain, err := unprotect(enc)
	if err != nil {
		return "", fmt.Errorf("the stored secret can't be decrypted (%v)", err)
	}
	return string(plain), nil
}
