package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
)

// telegramAPIBase is the Bot API host (tests point it at a fake server).
var telegramAPIBase = telegram.DefaultAPIBase

// telegramPollTimeout is the long-poll wait (tests shorten it).
var telegramPollTimeout = telegram.DefaultPollTimeout

const telegramUsage = "usage: rdl telegram setup | status | disable"

func cmdTelegram(args []string, w io.Writer) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 {
		return errors.New(telegramUsage)
	}
	cd := config.ConfigDir()
	switch sub {
	case "setup":
		fmt.Fprintln(w, "Create a bot with @BotFather in Telegram (/newbot) and paste its token here.")
		tok, err := readSecret(w, "Bot token (hidden): ")
		if err != nil {
			return err
		}
		tok = strings.TrimSpace(tok)
		if !telegram.ValidToken(tok) {
			return errors.New("that doesn't look like a bot token (it looks like 123456789:AA...); nothing saved")
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		me, err := newTelegramAPI(cfg, tok).GetMe(ctx)
		var ae *telegram.APIError
		switch {
		case errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404):
			return errors.New("telegram rejected this token; nothing saved")
		case err != nil:
			fmt.Fprintf(w, "Could not reach Telegram to check the token (%v); saving it anyway.\n", err)
		default:
			fmt.Fprintf(w, "Token OK: this is @%s.\n", me.Username)
		}
		if err := telegram.SaveToken(cd, tok); err != nil {
			return err
		}
		fmt.Fprintf(w, "Saved in %s (only your account can read it; never in config.yaml).\n", telegram.TokenPath(cd))
		if !cfg.Telegram.Enabled {
			cfg.Telegram.Enabled = true
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintln(w, "telegram.enabled = true")
		}
		fmt.Fprintln(w, "Next: (re)start `rdl serve`, then run `rdl pair telegram` and send the code to your bot.")
		noteRestart(w)
		return nil
	case "status":
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		tokState := "not set (`rdl telegram setup`)"
		if _, ok, err := telegram.LoadToken(cd); err != nil {
			tokState = err.Error()
		} else if ok {
			tokState = "set"
		}
		us, err := telegram.OpenStore(config.StateDir()).List()
		paired := strconv.Itoa(len(us)) + " (`rdl pair list`)"
		if err != nil {
			paired = err.Error()
		}
		fmt.Fprintf(w, "Telegram bot\n  enabled           %v\n  token             %s\n  paired users      %s\n  allow_groups      %v\n  notify_owner_all  %v\n",
			cfg.Telegram.Enabled, tokState, paired, cfg.Telegram.AllowGroups, cfg.Telegram.NotifyOwnerAll)
		return nil
	case "disable":
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		cfg.Telegram.Enabled = false
		if err := cfg.Save(); err != nil {
			return err
		}
		if err := telegram.DeleteToken(cd); err != nil {
			return err
		}
		fmt.Fprintln(w, "Telegram bot disabled and its token deleted. Paired users are kept (`rdl unpair telegram all` removes them).")
		noteRestart(w)
		return nil
	}
	return errors.New(telegramUsage)
}

func newTelegramAPI(cfg *config.Config, token string) *telegram.API {
	var proxy *url.URL
	if cfg.Proxy != "" {
		proxy, _ = url.Parse(cfg.Proxy)
	}
	return &telegram.API{Base: telegramAPIBase, Token: token, HC: telegram.NewHTTPClient(proxy, telegramPollTimeout)}
}

// cmdPair: `rdl pair telegram [--owner]` and `rdl pair list`.
func cmdPair(args []string, w io.Writer) error {
	usage := errors.New("usage: rdl pair telegram [--owner] | rdl pair list")
	if len(args) == 1 && args[0] == "list" {
		us, err := telegram.OpenStore(config.StateDir()).List()
		if err != nil {
			return err
		}
		if len(us) == 0 {
			fmt.Fprintln(w, "Nobody is paired. `rdl pair telegram` makes a code.")
			return nil
		}
		for _, u := range us {
			fmt.Fprintf(w, "telegram  %-12d  %-5s  %-20s  paired %s\n", u.ID, u.Role, printable(u.Name), u.Paired.Local().Format("2006-01-02 15:04"))
		}
		return nil
	}
	if len(args) == 0 || args[0] != "telegram" {
		return usage
	}
	fs := newFlags("pair telegram")
	owner := fs.Bool("owner", false, "")
	if pos, err := parseInterspersed(fs, args[1:]); err != nil || len(pos) > 0 {
		return usage
	}
	role := command.RoleUser
	if *owner {
		role = command.RoleOwner
	}
	cl, err := client.Find(config.StateDir())
	if err != nil {
		return errors.New("the rdl service is not running; start it with `rdl serve` (the Telegram bot runs inside it)")
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pr, err := cl.Pair(ctx, "telegram", role)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Send this to your bot in Telegram:\n\n    /pair %s\n\nIt works once, until %s (5 minutes), and pairs that Telegram account as %s.\n",
		pr.Code, pr.Expires.Local().Format("15:04:05"), role)
	return nil
}

// cmdUnpair: `rdl unpair telegram <id|all>`.
func cmdUnpair(args []string, w io.Writer) error {
	if len(args) != 2 || args[0] != "telegram" {
		return errors.New("usage: rdl unpair telegram <user id|all>")
	}
	st := telegram.OpenStore(config.StateDir())
	var n int
	var err error
	if args[1] == "all" {
		n, err = st.Remove(0, true)
	} else {
		id, perr := strconv.ParseInt(args[1], 10, 64)
		if perr != nil {
			return errors.New("usage: rdl unpair telegram <user id|all> (ids: `rdl pair list`)")
		}
		n, err = st.Remove(id, false)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("no such paired user (`rdl pair list`)")
	}
	fmt.Fprintf(w, "Unpaired %d Telegram user(s). It works at once, also while the service runs.\n", n)
	return nil
}

// printable drops control characters from names Telegram users chose.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || (r >= 0x200b && r <= 0x200f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
}

// startTelegram returns the bot when telegram.enabled is set and a token
// is stored. A missing token is logged, not fatal: downloads matter more.
func startTelegram(a *app, srv *api.Server, logf func(string, ...any)) *telegram.Bot {
	if !a.cfg.Telegram.Enabled {
		return nil
	}
	tok, ok, err := telegram.LoadToken(config.ConfigDir())
	if err != nil || !ok {
		if err == nil {
			err = errors.New("no bot token; run `rdl telegram setup`")
		}
		logf("telegram bot not started: %v", err)
		return nil
	}
	bot := telegram.New(telegram.Config{
		API:            newTelegramAPI(a.cfg, tok),
		Runner:         a.disp,
		Store:          telegram.OpenStore(config.StateDir()),
		Audit:          a.audit,
		AllowGroups:    a.cfg.Telegram.AllowGroups,
		NotifyOwnerAll: a.cfg.Telegram.NotifyOwnerAll,
		PollTimeout:    telegramPollTimeout,
		Logf:           logf,
	})
	srv.Pair = func(via string, role command.Role) (string, time.Time, error) { return bot.NewPairCode(role) }
	return bot
}
