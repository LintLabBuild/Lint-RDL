package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

const torrentUsage = "usage: rdl torrent setup [--client qbittorrent|transmission|aria2] [--url URL] [--user name] | status | disable"

// torrentClientFor builds the configured client (nil if torrents are off).
func torrentClientFor(cfg *config.Config) (torrent.Client, error) {
	if !cfg.TorrentEnabled() {
		return nil, nil
	}
	secret, err := torrent.LoadSecret(config.ConfigDir())
	if err != nil {
		return nil, err
	}
	return torrent.New(torrent.Config{Kind: cfg.Torrent.Client, URL: cfg.TorrentURL(), User: cfg.Torrent.User,
		Secret: secret, AllowRemote: cfg.Torrent.AllowRemoteClient})
}

// readLine reads one visible line (prompts other than passwords).
func readLine(w io.Writer, prompt string) (string, error) {
	fmt.Fprint(w, prompt)
	if secretReader == nil {
		secretReader = bufio.NewReader(passwordInput)
	}
	line, err := secretReader.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("no answer given")
	}
	return strings.TrimSpace(line), nil
}

func cmdTorrent(args []string, w io.Writer) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	cd := config.ConfigDir()
	switch sub {
	case "setup":
		fs := newFlags("torrent setup")
		kind := fs.String("client", "", "")
		u := fs.String("url", "", "")
		user := fs.String("user", "", "")
		if pos, err := parseInterspersed(fs, args); err != nil || len(pos) > 0 {
			return errors.New(torrentUsage)
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		fmt.Fprintln(w, "rdl hands torrents to the torrent client you already run, through its own Web/RPC API.")
		fmt.Fprintln(w, "rdl is not built for piracy: you are responsible for what you download. See docs/TORRENTS.md.")
		if *kind == "" {
			if *kind, err = readLine(w, "Client (qbittorrent, transmission, aria2): "); err != nil {
				return err
			}
		}
		*kind = strings.ToLower(strings.TrimSpace(*kind))
		if torrent.DefaultURL(*kind) == "" {
			return fmt.Errorf("unknown client %q (use qbittorrent, transmission or aria2)", *kind)
		}
		if *u == "" {
			def := torrent.DefaultURL(*kind)
			if *u, err = readLine(w, "Address ["+def+"]: "); err != nil {
				return err
			}
			if *u == "" {
				*u = def
			}
		}
		if _, err := torrent.CheckEndpoint(*u, cfg.Torrent.AllowRemoteClient); err != nil {
			return err
		}
		if *kind != torrent.KindAria2 && *user == "" {
			if *user, err = readLine(w, "User name (empty if none): "); err != nil {
				return err
			}
		}
		prompt := "Password (hidden; empty if none): "
		if *kind == torrent.KindAria2 {
			prompt = "RPC secret (--rpc-secret; hidden; empty if none): "
		}
		secret, err := readSecret(w, prompt)
		if err != nil {
			secret = ""
		}
		c, err := torrent.New(torrent.Config{Kind: *kind, URL: *u, User: *user, Secret: secret, AllowRemote: cfg.Torrent.AllowRemoteClient})
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.Check(ctx); err != nil {
			if errors.Is(err, torrent.ErrAuth) {
				return fmt.Errorf("%s refused the user name or password; nothing saved", c.Name())
			}
			return fmt.Errorf("could not reach %s at %s (%v); nothing saved. Is it running with its Web UI / RPC on?", c.Name(), *u, err)
		}
		fmt.Fprintf(w, "Connected to %s.\n", c.Name())
		if secret != "" {
			if err := torrent.SaveSecret(cd, secret); err != nil {
				return err
			}
			fmt.Fprintf(w, "Password saved in %s (only your account can read it; never in config.yaml).\n", torrent.SecretPath(cd))
		} else if err := torrent.DeleteSecret(cd); err != nil {
			return err
		}
		cfg.Torrent.Client, cfg.Torrent.User = *kind, *user
		cfg.Torrent.URL = *u
		if *u == torrent.DefaultURL(*kind) {
			cfg.Torrent.URL = ""
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(w, "torrent.client = %s. Magnet links and .torrent files now go to %s (`rdl get <magnet>`).\n", *kind, c.Name())
		fmt.Fprintln(w, "Only you, at this PC, can add torrents; set torrent.remote: true to allow Telegram, web, MCP and browser users too.")
		noteRestart(w)
		return nil

	case "status":
		if len(args) > 0 {
			return errors.New(torrentUsage)
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		if !cfg.TorrentEnabled() {
			fmt.Fprintln(w, "Torrents are off (torrent.client: none). Turn them on with `rdl torrent setup`.")
			return nil
		}
		sec := "not set"
		if s, err := torrent.LoadSecret(cd); err != nil {
			sec = err.Error()
		} else if s != "" {
			sec = "set (" + torrent.SecretPath(cd) + ")"
		}
		conn := "OK"
		c, err := torrentClientFor(cfg)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err = c.Check(ctx)
			cancel()
		}
		if err != nil {
			conn = err.Error()
		}
		fmt.Fprintf(w, "Torrent client\n  client               %s\n  address              %s\n  user                 %s\n  password             %s\n  connection           %s\n  remote add           %v\n  allow_remote_client  %v\n",
			torrent.DisplayName(cfg.Torrent.Client), cfg.TorrentURL(), cfg.Torrent.User, sec, conn, cfg.Torrent.Remote, cfg.Torrent.AllowRemoteClient)
		return nil

	case "disable":
		if len(args) > 0 {
			return errors.New(torrentUsage)
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		cfg.Torrent.Client = torrent.KindNone
		if err := cfg.Save(); err != nil {
			return err
		}
		if err := torrent.DeleteSecret(cd); err != nil {
			return err
		}
		fmt.Fprintln(w, "Torrents are off and the stored password is deleted. Torrents already in your client stay there.")
		noteRestart(w)
		return nil
	}
	return errors.New(torrentUsage)
}

// localTorrent reports whether arg is a .torrent file on this computer
// (given by the owner at the PC) and reads it.
func localTorrent(arg string) (path string, data []byte, ok bool, err error) {
	if torrent.IsMagnet(arg) || strings.Contains(arg, "://") || !strings.EqualFold(filepath.Ext(arg), ".torrent") {
		return "", nil, false, nil
	}
	st, serr := os.Stat(arg)
	if serr != nil || !st.Mode().IsRegular() {
		return "", nil, false, nil
	}
	if st.Size() > torrent.MaxTorrentSize {
		return "", nil, true, fmt.Errorf("%s is larger than %d MB", arg, torrent.MaxTorrentSize>>20)
	}
	f, err := os.Open(arg)
	if err != nil {
		return "", nil, true, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, torrent.MaxTorrentSize+1))
	if err != nil {
		return "", nil, true, err
	}
	abs, _ := filepath.Abs(arg)
	return abs, data, true, nil
}

// probeLocalTorrent describes a .torrent file on this computer.
func probeLocalTorrent(cfg *config.Config, path string, data []byte) (*engine.ProbeResult, error) {
	meta, err := torrent.ParseTorrent(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	client := ""
	if cfg.TorrentEnabled() {
		client = torrent.DisplayName(cfg.Torrent.Client)
	}
	r := engine.ProbeTorrent(meta, nil, path, client)
	if client == "" {
		r.Verdict = "Torrents are off. The owner can turn them on with `rdl torrent setup`: rdl then hands them to your own torrent client."
	}
	return r, nil
}

// torrentFlags adds the .torrent file's bytes when arg is a local file.
func torrentFlags(arg string, flags map[string]string) error {
	_, data, ok, err := localTorrent(arg)
	if err != nil || !ok {
		return err
	}
	if _, err := torrent.ParseTorrent(data); err != nil {
		return fmt.Errorf("%s: %w", arg, err)
	}
	flags["torrent-data"] = base64.StdEncoding.EncodeToString(data)
	return nil
}
