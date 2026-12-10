// Package setup is the feature setup shared by the command line (`rdl
// telegram setup`, `rdl torrent setup`, `rdl roots add`...) and the web
// UI's Setup page (the "setup" command, task 10). The CLI asks its
// questions in the terminal; the Runner takes the same answers from a
// command. Both end up in the same functions here, so a secret is stored
// the same way whichever way it came in.
package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// ---- save folders, blocked folders, private addresses ----

// EditList adds or removes one entry of roots, deny or allow-private and
// saves the config. It returns the value as stored (an absolute folder,
// or a normalized address) and whether anything changed (false: it was
// already listed).
func EditList(cfg *config.Config, which, op, val string) (string, bool, error) {
	var list *[]string
	switch which {
	case "roots":
		list = &cfg.Roots
	case "deny":
		list = &cfg.Deny
	case "allow-private":
		list = &cfg.AllowPrivate
	default:
		return "", false, fmt.Errorf("unknown list %q", which)
	}
	if op != "add" && op != "remove" {
		return "", false, fmt.Errorf("usage: rdl %s [list|add|remove] <value>", which)
	}
	if which != "allow-private" {
		abs, err := filepath.Abs(val)
		if err != nil {
			return "", false, err
		}
		val = abs
		if which == "roots" && op == "add" {
			if st, err := os.Stat(val); err != nil || !st.IsDir() {
				return "", false, fmt.Errorf("%s is not an existing folder", val)
			}
			for _, f := range cfg.PathPolicy().Forbidden {
				if policy.IsWithin(f, val) || policy.IsWithin(val, f) {
					return "", false, fmt.Errorf("%s overlaps the protected folder %s", val, f)
				}
			}
		}
	} else if op == "add" {
		p, err := policy.ParseAllowPrivate(val)
		if err != nil {
			return "", false, err
		}
		val = p.String()
		if p.Addr().Is4() && p.Bits() == 32 || p.Addr().Is6() && p.Bits() == 128 {
			val = p.Addr().String()
		}
	}
	idx := -1
	for i, r := range *list {
		if strings.EqualFold(r, val) {
			idx = i
		}
	}
	if op == "add" {
		if idx >= 0 {
			return val, false, nil
		}
		*list = append(*list, val)
	} else {
		if idx < 0 {
			return "", false, fmt.Errorf("%s is not listed", val)
		}
		*list = append((*list)[:idx], (*list)[idx+1:]...)
	}
	return val, true, cfg.Save()
}

// ---- Telegram ----

// TokenResult is what SetTelegramToken did.
type TokenResult struct {
	Bot      string // @username Telegram reported ("" if it couldn't be asked)
	CheckErr error  // Telegram could not be reached; the token was saved anyway
	Enabled  bool   // telegram.enabled was turned on now
}

// TelegramMe asks Telegram which bot a token belongs to.
type TelegramMe func(ctx context.Context, token string) (username string, err error)

// SetTelegramToken checks a bot token, stores it (0600, DPAPI on Windows,
// never in config.yaml) and turns the bot on. A token Telegram rejects is
// not saved.
func SetTelegramToken(ctx context.Context, cfg *config.Config, configDir, tok string, me TelegramMe) (TokenResult, error) {
	var res TokenResult
	tok = strings.TrimSpace(tok)
	if !telegram.ValidToken(tok) {
		return res, errors.New("that doesn't look like a bot token (it looks like 123456789:AA...); nothing saved")
	}
	if me != nil {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		name, err := me(cctx, tok)
		cancel()
		var ae *telegram.APIError
		switch {
		case errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404):
			return res, errors.New("telegram rejected this token; nothing saved")
		case err != nil:
			res.CheckErr = err
		default:
			res.Bot = name
		}
	}
	if err := telegram.SaveToken(configDir, tok); err != nil {
		return res, err
	}
	if !cfg.Telegram.Enabled {
		cfg.Telegram.Enabled = true
		if err := cfg.Save(); err != nil {
			return res, err
		}
		res.Enabled = true
	}
	return res, nil
}

// DisableTelegram turns the bot off and deletes its token. Paired users
// are kept.
func DisableTelegram(cfg *config.Config, configDir string) error {
	cfg.Telegram.Enabled = false
	if err := cfg.Save(); err != nil {
		return err
	}
	return telegram.DeleteToken(configDir)
}

// ---- torrents ----

// Torrent is a torrent client's settings as typed in.
type Torrent struct {
	Client string // qbittorrent | transmission | aria2
	URL    string // "" = the client's usual local address
	User   string
	Secret string // password or aria2 RPC secret; never in config.yaml
}

// Normalize lower-cases the client name, fills in the default address and
// checks the address is allowed.
func (t *Torrent) Normalize(cfg *config.Config) error {
	t.Client = strings.ToLower(strings.TrimSpace(t.Client))
	if torrent.DefaultURL(t.Client) == "" {
		return fmt.Errorf("unknown client %q (use qbittorrent, transmission or aria2)", t.Client)
	}
	t.URL = strings.TrimSpace(t.URL)
	if t.URL == "" {
		t.URL = torrent.DefaultURL(t.Client)
	}
	if t.Client == torrent.KindAria2 {
		t.User = ""
	}
	_, err := torrent.CheckEndpoint(t.URL, cfg.Torrent.AllowRemoteClient)
	return err
}

// Connect checks that the client answers with these settings and returns
// its display name. Nothing is saved.
func (t *Torrent) Connect(ctx context.Context, cfg *config.Config) (string, error) {
	if err := t.Normalize(cfg); err != nil {
		return "", err
	}
	c, err := torrent.New(torrent.Config{Kind: t.Client, URL: t.URL, User: t.User, Secret: t.Secret, AllowRemote: cfg.Torrent.AllowRemoteClient})
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		if errors.Is(err, torrent.ErrAuth) {
			return "", fmt.Errorf("%s refused the user name or password; nothing saved", c.Name())
		}
		return "", fmt.Errorf("could not reach %s at %s (%v); nothing saved. Is it running with its Web UI / RPC on?", c.Name(), t.URL, err)
	}
	return c.Name(), nil
}

// Save stores the settings (the secret in its own 0600 file) once Connect
// succeeded. It reports whether a secret was stored.
func (t *Torrent) Save(cfg *config.Config, configDir string) (bool, error) {
	if t.Secret != "" {
		if err := torrent.SaveSecret(configDir, t.Secret); err != nil {
			return false, err
		}
	} else if err := torrent.DeleteSecret(configDir); err != nil {
		return false, err
	}
	cfg.Torrent.Client, cfg.Torrent.User, cfg.Torrent.URL = t.Client, t.User, t.URL
	if t.URL == torrent.DefaultURL(t.Client) {
		cfg.Torrent.URL = ""
	}
	return t.Secret != "", cfg.Save()
}

// DisableTorrent turns torrents off and deletes the stored password.
func DisableTorrent(cfg *config.Config, configDir string) error {
	cfg.Torrent.Client = torrent.KindNone
	if err := cfg.Save(); err != nil {
		return err
	}
	return torrent.DeleteSecret(configDir)
}

// ---- AI agents (MCP) ----

// MCPConfig is the MCP client config for this rdl and the Claude Code
// command that adds it.
func MCPConfig(exe string) (snippet, claudeAdd string) {
	cfg := map[string]any{"mcpServers": map[string]any{"rdl": map[string]any{"command": exe, "args": []string{"mcp"}}}}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return string(b), fmt.Sprintf("claude mcp add rdl -- %q mcp", exe)
}
