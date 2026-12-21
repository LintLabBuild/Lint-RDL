package command

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/lintlabbuild/lint-rdl/internal/reveal"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// runReveal opens the folder of a finished download on this PC's screen.
// The path comes from the job record only, and the file is never opened.
// Only someone at the PC may ask: the command line, the browser extension
// or the PC's own web page; never an agent or a chat bot.
func (d *Dispatcher) runReveal(ctx context.Context, c Command) Result {
	id := c.Identity
	local := id.Via == "browser" || id.Via == "cli" || AtPC(ctx, id)
	if id.Role == RoleAgent || !local {
		return fail(errors.New("a folder can only be opened from the PC"))
	}
	j, err := d.job(c, "reveal <id>")
	if err != nil {
		return fail(err)
	}
	if j.State != state.StateDone || j.FinalPath == "" {
		return fail(fmt.Errorf("job %s is %s; only finished downloads have a file to show", j.ID, j.State))
	}
	if err := d.Paths.CheckFinalPath(j.FinalPath); err != nil {
		return fail(err)
	}
	if _, err := os.Lstat(j.FinalPath); err != nil {
		return fail(errors.New("the file is no longer there (moved or deleted)"))
	}
	show := d.Reveal
	if show == nil {
		show = reveal.Show
	}
	if err := show(j.FinalPath); err != nil {
		return fail(err)
	}
	return Result{OK: true, Message: "opened the folder of " + j.Name}
}
