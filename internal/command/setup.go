package command

import (
	"context"
	"errors"
	"strings"
)

// The "setup" command (task 10) reads and changes the feature setup
// (web password, Telegram, torrents, save folders, network). Its first
// argument is the action: "setup status", "setup telegram-token"...
//
// Only the owner may run it, and every action except the ones in
// SetupRemoteActions only "at the PC" (see AtPC). The check is here, in
// the dispatcher, so it holds for every interface and every request,
// whatever a client's page shows or hides.

// SetupRunner runs setup actions (internal/setup; nil outside the
// background service).
type SetupRunner interface {
	RunSetup(ctx context.Context, c Command, atPC bool) Result
}

// SetupRemoteActions may also run away from the PC (through a tunnel,
// Telegram...). Everything else is at the PC only: an action that is not
// listed here is refused remotely by default.
var SetupRemoteActions = map[string]bool{"status": true}

// ErrNotAtPC: a setup change was asked for away from the PC.
var ErrNotAtPC = errors.New("this setting can only be changed at the PC")

// ErrNoSetup: setup actions run in the background service.
var ErrNoSetup = errors.New("setup runs in the background service; start it with `rdl serve`")

type atPCKey struct{}

// WithAtPC marks a web request's context as coming from this PC's own
// browser (decided per request by internal/webui). Only code in this
// process can set it.
func WithAtPC(ctx context.Context, at bool) context.Context {
	return context.WithValue(ctx, atPCKey{}, at)
}

// AtPC reports whether the command comes from the owner sitting at this
// PC: the command line (directly or over the local socket), or a web
// request that internal/webui marked as local. Telegram, MCP, the browser
// extension and web requests through a tunnel are not at the PC.
func AtPC(ctx context.Context, id Identity) bool {
	if id.Role != RoleOwner {
		return false
	}
	switch id.Via {
	case "cli":
		return true
	case "web":
		at, _ := ctx.Value(atPCKey{}).(bool)
		return at
	}
	return false
}

// SetupAction is the action of a setup command ("status" when none).
func SetupAction(c Command) string {
	if len(c.Args) == 0 {
		return "status"
	}
	return strings.ToLower(strings.TrimSpace(c.Args[0]))
}

func (d *Dispatcher) runSetup(ctx context.Context, c Command) Result {
	action := SetupAction(c)
	at := AtPC(ctx, c.Identity)
	if !SetupRemoteActions[action] && !at {
		return fail(ErrNotAtPC)
	}
	if d.Setup == nil {
		return fail(ErrNoSetup)
	}
	return d.Setup.RunSetup(ctx, c, at)
}
