package telegram

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// TokenFile is the bot token's file name in the config folder.
const TokenFile = "telegram-token"

// dpapiPrefix marks a token protected with Windows DPAPI.
const dpapiPrefix = "dpapi:"

var tokenRe = regexp.MustCompile(`^[0-9]{5,}:[A-Za-z0-9_-]{30,}$`)

// ValidToken reports whether s looks like a bot token from @BotFather.
func ValidToken(s string) bool { return tokenRe.MatchString(s) }

// TokenPath is the token file in dir (the config folder).
func TokenPath(dir string) string { return filepath.Join(dir, TokenFile) }

// SaveToken stores the token in a user-only (0600) file in dir. On
// Windows it is also encrypted for the current user with DPAPI
// (CryptProtectData), so a copy of the file is useless elsewhere.
func SaveToken(dir, token string) error {
	token = strings.TrimSpace(token)
	if !ValidToken(token) {
		return errors.New("that doesn't look like a bot token (it looks like 123456789:AA...; get one from @BotFather)")
	}
	data := []byte(token)
	if prot, err := protect(data); err != nil {
		return fmt.Errorf("protect the token: %w", err)
	} else if prot != nil {
		data = []byte(dpapiPrefix + base64.StdEncoding.EncodeToString(prot))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return state.WriteFileAtomic(TokenPath(dir), append(data, '\n'), 0o600)
}

// LoadToken reads the token; ok=false if none is stored.
func LoadToken(dir string) (token string, ok bool, err error) {
	b, err := os.ReadFile(TokenPath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	s := strings.TrimSpace(string(b))
	if rest, found := strings.CutPrefix(s, dpapiPrefix); found {
		enc, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return "", false, errors.New("the stored bot token is damaged; run `rdl telegram setup` again")
		}
		plain, err := unprotect(enc)
		if err != nil {
			return "", false, fmt.Errorf("the stored bot token can't be decrypted (%v); run `rdl telegram setup` again", err)
		}
		s = string(plain)
	}
	if !ValidToken(s) {
		return "", false, errors.New("the stored bot token is damaged; run `rdl telegram setup` again")
	}
	return s, true, nil
}

// DeleteToken removes the stored token (no error if there is none).
func DeleteToken(dir string) error {
	err := os.Remove(TokenPath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
