package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/webui"
)

// openURL opens a link in the default browser: the system opener gets the
// URL and nothing else. Tests replace it.
var openURL = func(u string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		c = exec.Command("open", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// passwordInput is where `rdl web password` reads from (tests replace it).
var passwordInput io.Reader = os.Stdin

const webUsage = "usage: rdl web [status] | link [--host name] | open [--host name] | password [--clear]"

func cmdWeb(args []string, w io.Writer) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "status":
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		pw := "not set (only this PC can connect, with `rdl web open`)"
		if webui.NewPasswords(config.ConfigDir()).IsSet() {
			pw = "set"
		}
		fmt.Fprintf(w, "web UI\n  enabled   %v\n  bind      %s\n  hosts     %s\n  password  %s\n",
			cfg.Web.Enabled, cfg.Web.Bind, strings.Join(cfg.Web.Hosts, ", "), pw)
		if !cfg.Web.Enabled {
			fmt.Fprintln(w, "Turn it on: `rdl config set web.enabled true`, then restart `rdl serve`.")
		}
		return nil
	case "link", "open":
		fs := newFlags("web " + sub)
		host := fs.String("host", "", "")
		if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
			return errors.New(webUsage)
		}
		cl, err := client.Find(config.StateDir())
		if err != nil {
			return errors.New("the rdl service is not running; start it with `rdl serve` (web.enabled must be true)")
		}
		defer cl.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		u, err := cl.WebLink(ctx, *host)
		if err != nil {
			return err
		}
		if sub == "open" {
			if err := openURL(u); err != nil {
				return fmt.Errorf("could not open the browser (%v); open this link yourself:\n%s", err, u)
			}
			fmt.Fprintln(w, "Opened rdl in your browser. The link works once, for 5 minutes.")
			return nil
		}
		fmt.Fprintln(w, u)
		fmt.Fprintln(w, "Open it in a browser. It works once, for 5 minutes. Don't share it.")
		return nil
	case "password":
		fs := newFlags("web password")
		clearPw := fs.Bool("clear", false, "")
		if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
			return errors.New(webUsage)
		}
		pw := webui.NewPasswords(config.ConfigDir())
		if *clearPw {
			if err := pw.Clear(); err != nil {
				return err
			}
			fmt.Fprintln(w, "Remote access password removed. Only this PC can connect now (`rdl web link`); tunnels and non-local binds are refused.")
			return nil
		}
		first, err := readSecret(w, "New remote access password (at least 10 characters): ")
		if err != nil {
			return err
		}
		again, err := readSecret(w, "Again: ")
		if err != nil {
			return err
		}
		if first != again {
			return errors.New("the two passwords differ; nothing changed")
		}
		if err := pw.Set(first); err != nil {
			return err
		}
		fmt.Fprintf(w, "Remote access password saved (salted PBKDF2-SHA256 hash in %s). It works at once; open connections stay.\n", pw.Path)
		return nil
	}
	return errors.New(webUsage)
}

var secretReader *bufio.Reader

// readSecret reads one line without echo when it comes from a terminal.
func readSecret(w io.Writer, prompt string) (string, error) {
	fmt.Fprint(w, prompt)
	if secretReader == nil {
		secretReader = bufio.NewReader(passwordInput)
	}
	restore := func() {}
	if f, ok := passwordInput.(*os.File); ok && isTerminal(f) {
		restore = noEcho(f)
	}
	line, err := secretReader.ReadString('\n')
	restore()
	if f, ok := passwordInput.(*os.File); ok && isTerminal(f) {
		fmt.Fprintln(w)
	}
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("no password given")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
