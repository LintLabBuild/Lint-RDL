package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/service"
	"github.com/lintlabbuild/lint-rdl/internal/setup"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/webui"
)

// stdin is what `rdl mcp` reads (a variable so tests can feed it).
var stdin io.Reader = os.Stdin

// newAutostart is replaced in tests so they never run systemctl/schtasks.
var newAutostart = func() (*service.Autostart, error) {
	as, err := service.DefaultAutostart(runtime.GOOS)
	if err == nil {
		as.Run = quietRun
		as.LogPath = filepath.Join(config.StateDir(), "rdl-service.log")
	}
	return as, err
}

func cmdServe(args []string, w, ew io.Writer) error {
	fs := newFlags("serve")
	stop := fs.Bool("stop", false, "")
	install := fs.Bool("install", false, "")
	uninstall := fs.Bool("uninstall", false, "")
	pos, err := parseInterspersed(fs, args)
	usageErr := errors.New("usage: rdl serve [status | --stop | --install | --uninstall]")
	if err != nil || len(pos) > 1 || (len(pos) == 1 && pos[0] != "status") {
		return usageErr
	}
	sd := config.StateDir()
	switch {
	case len(pos) == 1:
		cl, err := client.Find(sd)
		if err != nil {
			fmt.Fprintln(w, "rdl service: not running")
			return exitError{code: 3}
		}
		defer cl.Close()
		h, err := cl.Health(context.Background())
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "rdl service: running\n  pid      %d\n  version  %s\n  since    %s\n  jobs     %d\n  socket   %s\n",
			h.PID, h.Version, h.Started.Local().Format("2006-01-02 15:04:05"), h.Jobs, filepath.Join(sd, api.SocketName))
		return nil
	case *stop:
		cl, err := client.Find(sd)
		if err != nil {
			fmt.Fprintln(w, "rdl service: not running")
			return nil
		}
		defer cl.Close()
		if err := cl.Stop(context.Background()); err != nil {
			return err
		}
		// Wait until it no longer answers and has let go of the
		// single-instance lock (its engine is closed, jobs are saved), so
		// a command run right after this one can work locally.
		for i := 0; i < 300; i++ {
			c, err := client.Find(sd)
			if err != nil {
				if l, err := state.AcquireLock(sd); err == nil {
					l.Release()
					fmt.Fprintln(w, "rdl service: stopped. Unfinished downloads resume when it starts again.")
					return nil
				}
			} else {
				c.Close()
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("the service did not stop within 30 s")
	case *install || *uninstall:
		as, err := newAutostart()
		if err != nil {
			return err
		}
		var msg string
		if *install {
			msg, err = as.Install()
		} else {
			msg, err = as.Uninstall()
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(w, msg)
		return nil
	}
	// An extension loaded from rdl's folder follows this version of rdl.
	if _, _, err := syncExtension(); err != nil {
		fmt.Fprintln(ew, "rdl:", err)
	}
	ctx, cancel := signalContext()
	defer cancel()
	return serveForeground(ctx, ew)
}

// serveForeground runs the engine and the local API until ctx ends or an
// owner calls POST /v1/stop. Jobs stay in the journal and resume on the
// next start.
func serveForeground(ctx context.Context, ew io.Writer) error {
	sd := config.StateDir()
	if cl, err := client.Find(sd); err == nil {
		cl.Close()
		return errors.New("the rdl service is already running (`rdl serve status`)")
	}
	a, err := openApp(true)
	if err != nil {
		return err
	}
	defer a.close()
	if len(a.paths.RootList()) == 0 {
		return errNoRoots
	}
	lf := &service.RotatingFile{Path: filepath.Join(sd, service.LogName)}
	defer lf.Close()
	logger := log.New(io.MultiWriter(ew, lf), "rdl serve: ", log.LstdFlags)
	// Everything logged goes through RedactText: signed links lose their
	// secrets. The token is never logged.
	logf := func(format string, args ...any) { logger.Print(state.RedactText(fmt.Sprintf(format, args...))) }

	l, tok, err := api.Listen(sd)
	if err != nil {
		return err
	}
	defer api.Cleanup(sd)

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// Clients see what remote users would see; the owner sees everything.
	a.disp.ShowFiles = a.cfg.BrowseShowFiles
	a.disp.Limits = command.Limits{CommandsPerMinute: 300, AgentCanPower: a.cfg.Power.AgentCanPower}
	srv := &api.Server{
		D:       a.disp,
		Auth:    []api.Authenticator{api.TokenAuth{Token: tok, Owner: a.me}},
		Version: version,
		Started: time.Now(),
		Stop:    stop,
		Logf:    logf,
	}
	web, err := startWeb(a, srv, logf)
	if err != nil {
		return err
	}
	bot := startTelegram(a, srv, logf)
	a.disp.Setup = newSetupRunner(a, srv)
	publish := func(ev engine.Event) {
		srv.Publish(ev)
		if web != nil {
			web.api.Publish(ev)
		}
		if bot != nil {
			bot.Publish(ev)
		}
	}
	a.disp.Power = newPowerController(a, publish, logf)
	a.onEvent = func(ev engine.Event) {
		publish(ev)
		if ev.Type != engine.EvProgress && ev.Type != engine.EvNotice {
			a.disp.QueueChanged()
		}
		switch ev.Type {
		case engine.EvDone:
			logf("done %s %s", ev.Job.ID, ev.Job.Name)
		case engine.EvFailed:
			logf("failed %s %s: %s", ev.Job.ID, ev.Job.Name, ev.Message)
		case engine.EvQueued:
			logf("queued %s %s (by %s)", ev.Job.ID, ev.Job.Name, ev.Job.Owner)
		}
	}
	a.m.Start()

	// Request contexts derive from base, so stopping cancels running
	// waits and event streams at once.
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, BaseContext: func(net.Listener) context.Context { return base }}
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(l) }()
	logf("running (pid %d, version %s); socket %s", os.Getpid(), version, filepath.Join(sd, api.SocketName))
	var ws *http.Server
	if web != nil {
		ws = &http.Server{Handler: web.h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
			MaxHeaderBytes: 64 << 10, BaseContext: func(net.Listener) context.Context { return base }}
		go func() {
			if err := ws.Serve(web.l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("web UI: %w", err)
			}
		}()
		logf("web UI on http://%s (open it: `rdl web open`, or `rdl web link`)", web.l.Addr())
	}

	botDone := make(chan struct{})
	if bot != nil {
		go func() {
			defer close(botDone)
			bot.Run(base)
		}()
		logf("telegram bot running (long polling; no port is opened)")
	} else {
		close(botDone)
	}

	rescan := time.NewTicker(3 * time.Second)
	defer rescan.Stop()
	var serr error
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case serr = <-errc:
			break loop
		case <-rescan.C:
			a.m.Rescan()
		}
	}
	logf("stopping; unfinished downloads resume on the next start")
	cancelBase()
	<-botDone
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	hs.Shutdown(sctx)
	if ws != nil {
		ws.Shutdown(sctx)
	}
	// Stop the engine (jobs saved in the journal) before the socket and
	// token go away; the lock is released last (a.close).
	a.m.Close()
	if serr != nil && !errors.Is(serr, http.ErrServerClosed) {
		return serr
	}
	return nil
}

// webUI is the optional TCP listener of the web UI.
type webUI struct {
	l   net.Listener
	h   *webui.Handler
	api *api.Server
}

// startWeb opens the web UI listener when web.enabled is set. A bind that
// other devices can reach is refused without a password.
func startWeb(a *app, local *api.Server, logf func(string, ...any)) (*webUI, error) {
	cfg := a.cfg.Web
	if !cfg.Enabled {
		return nil, nil
	}
	pw := webui.NewPasswords(config.ConfigDir())
	if err := webui.CheckStart(cfg.Bind, pw.IsSet()); err != nil {
		return nil, err
	}
	sessions := &api.Sessions{Path: filepath.Join(config.StateDir(), "web-sessions.json")}
	sessions.Load()
	wapi := &api.Server{
		D:       a.disp,
		Auth:    []api.Authenticator{api.SessionAuth{Store: sessions, Owner: api.WebOwner}},
		Version: version,
		Started: local.Started,
		NoStop:  true,
		Logf:    func(f string, x ...any) { logf("web: "+f, x...) },
	}
	h := &webui.Handler{Bind: cfg.Bind, Hosts: cfg.Hosts, API: wapi, Sessions: sessions, Passwords: pw,
		Logf: func(f string, x ...any) { logf("web: "+f, x...) }}
	l, err := net.Listen("tcp", cfg.Bind)
	if err != nil {
		return nil, fmt.Errorf("web UI: %w (change web.bind, or turn it off with `rdl config set web.enabled false`)", err)
	}
	if host, _, _ := net.SplitHostPort(cfg.Bind); net.ParseIP(host) != nil && net.ParseIP(host).IsUnspecified() {
		logf("WARNING: the web UI listens on every network (%s); anyone who can reach this PC sees the connect page", cfg.Bind)
	}
	local.WebLink = h.LoginLink
	return &webUI{l: l, h: h, api: wapi}, nil
}

// newSetupRunner serves the "setup" command (the web UI's Setup page).
// The dispatcher lets only the owner at the PC change anything.
func newSetupRunner(a *app, srv *api.Server) *setup.Runner {
	exe, _ := rdlPath()
	return &setup.Runner{
		Load:         loadConfig,
		ConfigDir:    config.ConfigDir(),
		StateDir:     config.StateDir(),
		Running:      a.cfg,
		ApplyFolders: a.paths.SetFolders,
		TelegramMe:   telegramUsername,
		Pair: func() func(command.Role) (string, time.Time, error) {
			if srv.Pair == nil {
				return nil
			}
			return func(role command.Role) (string, time.Time, error) { return srv.Pair("telegram", role) }
		},
		Exe: exe,
		Autostart: func() (bool, bool) {
			as, err := newAutostart()
			if err != nil {
				return false, false
			}
			return as.Installed()
		},
		AutostartSet: func(on bool) (string, error) {
			as, err := newAutostart()
			if err != nil {
				return "", err
			}
			if on {
				return as.Install()
			}
			return as.Uninstall()
		},
		Browser: func() []string {
			in, err := browserInstaller("")
			if err != nil {
				return nil
			}
			return in.Status()
		},
		BrowserSet: func(on bool) ([]string, error) {
			in, err := browserInstaller("")
			if err != nil {
				return nil, err
			}
			if on {
				return in.Install()
			}
			return in.Uninstall()
		},
	}
}

// quietCommand is exec.Command without a console window on Windows (the
// service may have no console, and each status check would flash one).
func quietCommand(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = quietAttr()
	return c
}

func quietRun(name string, args ...string) ([]byte, error) {
	return quietCommand(name, args...).CombinedOutput()
}

// noteRestart tells the user that a running service still uses the old
// config.
func noteRestart(w io.Writer) {
	if cl, err := client.Find(config.StateDir()); err == nil {
		cl.Close()
		fmt.Fprintln(w, "Note: the rdl service is running with the old settings. Restart it to apply: `rdl serve --stop`, then `rdl serve` (or `systemctl --user restart rdl`).")
	}
}
