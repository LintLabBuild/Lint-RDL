package command

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
)

// Learn records that the user saved a download in folder, so later
// suggestions can offer it. Only explicit choices are passed here (a
// folder given with --to, picked in a picker, or a move). Agents don't
// teach the ranker: their folder is a guess, not the user's choice, and a
// prompt-injected agent could otherwise steer future suggestions.
func (d *Dispatcher) Learn(id Identity, rawURL, name, kind, folder string) {
	d.learn(id, rawURL, name, kind, "", folder)
}

// learn records a choice; from is the folder a moved file came from.
func (d *Dispatcher) learn(id Identity, rawURL, name, kind, from, folder string) {
	if d.Places == nil || id.Role == RoleAgent {
		return
	}
	f, ok := places.FeaturesOf(rawURL, name, kind)
	if !ok {
		return
	}
	real, err := d.Paths.ResolveDir(folder)
	if err != nil {
		return
	}
	d.Places.Correct(f, from, real)
}

// Suggest ranks folders for a link (name and kind are optional).
func (d *Dispatcher) Suggest(rawURL, name, kind string) ([]places.Suggestion, error) {
	f, ok := places.FeaturesOf(rawURL, name, kind)
	if !ok {
		return nil, errors.New("suggest needs an http(s) or magnet link")
	}
	st := d.Places
	if st == nil {
		st = places.Open("") // no history: save folders and default only
	}
	return st.Suggest(d.Paths, f), nil
}

func (d *Dispatcher) runPlaces(name string, c Command) Result {
	switch name {
	case "suggest":
		if err := needArgs(c, 1, "suggest <url> [name]"); err != nil {
			return fail(err)
		}
		fileName := ""
		if len(c.Args) > 1 {
			fileName = c.Args[1]
		}
		sg, err := d.Suggest(c.Args[0], fileName, c.Flag("kind"))
		if err != nil {
			return fail(err)
		}
		var lines []string
		for i, s := range sg {
			lines = append(lines, fmt.Sprintf("%d) %s  (%s)\n   %s", i+1, s.Label, s.Reason, s.Path))
		}
		return Result{OK: true, Message: strings.Join(lines, "\n"), Data: sg}

	case "move":
		j, err := d.job(c, "move <id> <folder>")
		if err != nil {
			return fail(err)
		}
		if len(c.Args) < 2 {
			return fail(errors.New("usage: move <id> <folder>"))
		}
		reason := "moved here with `rdl move` on " + time.Now().Format("2006-01-02")
		v, err := d.M.Move(j.ID, c.Args[1], reason)
		if err != nil {
			return fail(err)
		}
		d.learn(c.Identity, v.URL, j.Name, "", j.Dir, v.Dir)
		return Result{OK: true, Message: fmt.Sprintf("moved %s to %s", v.ID, v.FinalPath), Data: v}

	case "children":
		// A parent folder's subfolders, newest first (the pickers open a
		// "Parent ▸" entry with this).
		if err := needArgs(c, 1, "children <folder>"); err != nil {
			return fail(err)
		}
		kids, err := places.Children(d.Paths, c.Args[0])
		if err != nil {
			return fail(err)
		}
		if kids == nil {
			kids = []string{}
		}
		return Result{OK: true, Message: strings.Join(kids, "\n"), Data: kids}

	case "why":
		j, err := d.job(c, "why <id>")
		if err != nil {
			return fail(err)
		}
		where := j.Dir
		if j.FinalPath != "" {
			where = j.FinalPath
		}
		msg := where + "\n  no suggestion was used (folder given directly, or the default folder)"
		if j.DestReason != "" {
			msg = where + "\n  " + j.DestReason
		}
		return Result{OK: true, Message: msg, Data: map[string]string{"path": where, "reason": j.DestReason}}

	case "parent":
		if d.Places == nil {
			return fail(errors.New("parent folders are not available here"))
		}
		sub := "list"
		if len(c.Args) > 0 {
			sub = c.Args[0]
		}
		switch sub {
		case "list":
			ps := d.Places.Parents()
			return Result{OK: true, Message: strings.Join(ps, "\n"), Data: ps}
		case "add", "remove":
			if len(c.Args) != 2 {
				return fail(fmt.Errorf("usage: parent %s <folder>", sub))
			}
		default:
			return fail(errors.New("usage: parent add|remove|list <folder>"))
		}
		real, err := d.Paths.ResolveDir(c.Args[1])
		if sub == "add" {
			if err != nil {
				return fail(err)
			}
			// Everything learned lives in the default folder: as a parent
			// it would swallow every suggestion into one entry.
			if def, derr := d.Paths.ResolveDir(""); derr == nil && policy.IsWithin(real, def) {
				return fail(errors.New("the default save folder can't be a parent (every suggestion would collapse into it); mark a folder inside it"))
			}
			added, err := d.Places.AddParent(real)
			if err != nil {
				return fail(err)
			}
			if !added {
				return Result{OK: true, Message: "already a parent: " + real, Data: real}
			}
			return Result{OK: true, Message: "parent added: " + real + " (its subfolders now show as one entry)", Data: real}
		}
		if err != nil {
			// The folder may be gone; unmark it by its path.
			if real, err = filepath.Abs(c.Args[1]); err != nil {
				return fail(err)
			}
		}
		removed, err := d.Places.RemoveParent(real)
		if err != nil {
			return fail(err)
		}
		if !removed {
			return fail(fmt.Errorf("%s is not a parent folder", real))
		}
		return Result{OK: true, Message: "parent removed: " + real, Data: real}
	}
	return fail(fmt.Errorf("unknown command %q", name))
}
