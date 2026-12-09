package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/gitdl"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// app bundles everything a CLI command needs.
type app struct {
	cfg     *config.Config
	paths   *policy.PathPolicy
	urls    *policy.URLPolicy
	disk    *policy.DiskGuard
	journal *state.Journal
	audit   *state.Audit
	m       *engine.Manager
	lock    *state.Lock
	disp    *command.Dispatcher
	me      command.Identity
	onEvent func(engine.Event)
	// cl is set when a background service runs: commands go there and
	// m, journal, audit and disp stay nil.
	cl *client.Client
}

func loadConfig() (*config.Config, error) {
	path := os.Getenv("RDL_CONFIG")
	if path == "" {
		path = config.DefaultPath()
	}
	return config.Load(path)
}

// openApp loads config, journal and the engine. If needLock is true the
// single-instance lock is taken (commands that run downloads or change
// jobs); otherwise the journal is only read and written for new jobs.
func openApp(needLock bool) (*app, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg}
	a.paths = cfg.PathPolicy()
	if a.urls, err = cfg.URLPolicy(); err != nil {
		return nil, err
	}
	a.disk = &policy.DiskGuard{MinFree: uint64(cfg.DiskMinFreeGB * (1 << 30))}
	sd := config.StateDir()
	a.me = ownerIdentity()
	if needLock {
		if a.lock, err = state.AcquireLock(sd); err != nil {
			return nil, fmt.Errorf("%w\nStop the other rdl (Ctrl+C in its window) first, or run `rdl serve` so every rdl command controls one background service", err)
		}
	}
	if a.journal, err = state.OpenJournal(filepath.Join(sd, "jobs")); err != nil {
		return nil, err
	}
	if a.audit, err = state.OpenAudit(filepath.Join(sd, "audit.log"), 0); err != nil {
		return nil, err
	}
	speed, _ := cfg.SpeedLimitBytes()
	opts := engine.Options{
		URLPolicy: a.urls, Paths: a.paths, Disk: a.disk, Journal: a.journal, Audit: a.audit,
		MaxParallel:     cfg.MaxParallelJobs,
		ChunkSize:       int64(cfg.ChunkMB) << 20,
		StallTimeout:    cfg.StallTimeout(),
		LowSpeedBytes:   cfg.LowSpeedBytes,
		LowSpeedWindow:  time.Duration(cfg.LowSpeedSeconds) * time.Second,
		SpeedLimit:      speed,
		RetryAfterCap:   time.Duration(cfg.RetryAfterCapSec) * time.Second,
		BlockExtensions: cfg.BlockExtensions,
		GitPath:         gitdl.LookPath(),
		GitHosts:        cfg.GitHosts,
		GitFullHistory:  cfg.GitFullHistory,
		ResumeMode:      cfg.ResumeMode,
		SegmentsPerFile: cfg.SegmentsPerFile,
		SegmentHosts:    cfg.SegmentHosts,
		MaxConnsPerHost: cfg.MaxConnsPerHost,
		MPTCP:           cfg.MPTCP,
		Adapters:        adaptersFor(cfg),
		Warn:            func(msg string) { fmt.Fprintln(os.Stderr, "rdl:", msg) },
		OnEvent: func(ev engine.Event) {
			if a.onEvent != nil {
				a.onEvent(ev)
			}
		},
	}
	if tc, err := torrentClientFor(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "rdl: torrent client:", err)
	} else if tc != nil {
		opts.Torrent = tc
	}
	if a.m, err = engine.New(opts); err != nil {
		return nil, err
	}
	a.disp = &command.Dispatcher{M: a.m, Paths: a.paths, URLs: a.urls, Disk: a.disk, Audit: a.audit, ShowFiles: true, TorrentRemote: cfg.Torrent.Remote,
		Places: places.Open(filepath.Join(sd, places.FileName))}
	return a, nil
}

// ownerIdentity is the person at the PC.
func ownerIdentity() command.Identity {
	name := "owner"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return command.Identity{ID: "cli:" + name, Via: "cli", Role: command.RoleOwner}
}

// openAny connects to the background service if one runs, and otherwise
// opens the engine in this process like openApp.
func openAny(needLock bool) (*app, error) {
	cl, err := client.Find(config.StateDir())
	if errors.Is(err, client.ErrNotRunning) {
		return openApp(needLock)
	}
	if err != nil {
		return nil, err
	}
	cfg, err := loadConfig()
	if err != nil {
		cl.Close()
		return nil, err
	}
	a := &app{cfg: cfg, cl: cl, me: ownerIdentity()}
	a.paths = cfg.PathPolicy()
	if a.urls, err = cfg.URLPolicy(); err != nil {
		cl.Close()
		return nil, err
	}
	return a, nil
}

// remote reports whether commands go to the background service.
func (a *app) remote() bool { return a.cl != nil }

// dispatch runs a shared command as the owner, in the service or here.
func (a *app) dispatch(ctx context.Context, name string, args []string, flags map[string]string) command.Result {
	for k, v := range flags {
		if v == "" {
			delete(flags, k)
		}
	}
	c := command.Command{Name: name, Args: args, Flags: flags, Identity: a.me}
	if a.cl != nil {
		return a.cl.Dispatch(ctx, c)
	}
	return a.disp.Dispatch(ctx, c)
}

// resultErr turns a failed Result into an error that still matches the
// engine's and policy's sentinel errors (the service sends only text).
func resultErr(r command.Result) error {
	if r.OK {
		return nil
	}
	for _, e := range []error{policy.ErrBlocked, engine.ErrDuplicate} {
		if strings.Contains(r.Message, e.Error()) {
			return textErr{r.Message, e}
		}
	}
	return errors.New(r.Message)
}

type textErr struct {
	msg  string
	base error
}

func (e textErr) Error() string { return e.msg }
func (e textErr) Unwrap() error { return e.base }

// probe inspects a link (in the service when it runs).
func (a *app) probe(ctx context.Context, u string) (*engine.ProbeResult, error) {
	if a.cl == nil {
		return a.m.Probe(ctx, u)
	}
	r := a.dispatch(ctx, "probe", []string{u}, nil)
	if err := resultErr(r); err != nil {
		return nil, err
	}
	p, _ := r.Data.(*engine.ProbeResult)
	if p == nil {
		return nil, errors.New("probe: empty answer")
	}
	return p, nil
}

func (a *app) close() {
	if a.m != nil {
		a.m.Close()
	}
	if a.cl != nil {
		a.cl.Close()
	}
	a.lock.Release()
}

var errNoRoots = errors.New("no save folders configured; run `rdl setup` or `rdl roots add <folder>`")
