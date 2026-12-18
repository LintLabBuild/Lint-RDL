package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// SumsName is the checksum file of a release, SigName its signature.
const (
	SumsName = "SHA256SUMS.txt"
	SigName  = "SHA256SUMS.txt.sig"
)

// sigContext is signed together with the file, so a signature made for
// anything else with the same key never passes as a checksum signature.
const sigContext = "rdl SHA256SUMS v1\n"

// ParsePublicKey reads a base64 ed25519 public key.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("not a base64 ed25519 public key (32 bytes)")
	}
	return ed25519.PublicKey(b), nil
}

// ParsePrivateKey reads a base64 ed25519 private key seed (32 bytes).
func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, errors.New("not a base64 ed25519 private key (32-byte seed)")
	}
	return ed25519.NewKeyFromSeed(b), nil
}

// SignSums returns the base64 signature of a checksum file's bytes.
func SignSums(priv ed25519.PrivateKey, sums []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(sigContext), sums...))) + "\n"
}

// VerifySums checks a signature made by SignSums.
func VerifySums(pub ed25519.PublicKey, sums, sig []byte) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("the signature file is damaged")
	}
	if !ed25519.Verify(pub, append([]byte(sigContext), sums...), raw) {
		return errors.New("the signature does not match")
	}
	return nil
}

// Signed reports whether this build checks release signatures.
func Signed() bool { return strings.TrimSpace(SigningPublicKey) != "" }

// FileSum is the SHA-256 of a file, in hex.
func FileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReplaceChecked is Replace, but first hashes newPath again and refuses if
// it changed since it was downloaded and checked (want is FileSum of it
// then). newPath is consumed either way.
func ReplaceChecked(exe, newPath, want, goos string) error {
	got, err := FileSum(newPath)
	if err == nil && got != want {
		err = fmt.Errorf("the downloaded file changed after it was checked")
	}
	if err != nil {
		os.Remove(newPath)
		return err
	}
	return Replace(exe, newPath, goos)
}
