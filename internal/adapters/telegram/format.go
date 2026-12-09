package telegram

import (
	"fmt"
	"html"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// Messages use Telegram's HTML parse mode. Every piece of text that comes
// from a user, a server or the disk goes through esc (or code), so a file
// called "<b>x</b>&.zip" is shown as text, never as markup.

// maxField caps one field (a name, a path, an error) in runes.
const maxField = 300

// esc escapes s for Telegram HTML after removing control characters and
// capping its length.
func esc(s string) string { return html.EscapeString(clip(s, maxField)) }

// code shows s in monospace.
func code(s string) string { return "<code>" + esc(s) + "</code>" }

// bold shows s in bold.
func bold(s string) string { return "<b>" + esc(s) + "</b>" }

// maxMessage caps a whole message in runes (Telegram allows 4096
// characters after entity parsing; escaped HTML is never shorter than
// what is shown, so this keeps every message under the limit).
const maxMessage = 3500

// escLines escapes a multi-line answer (from the dispatcher), keeping
// its line breaks; capped so the message stays under Telegram's limit.
func escLines(s string) string { return html.EscapeString(clipLines(s, 3000, true)) }

// joinCapped joins finished HTML lines with line breaks until the message
// would get longer than max runes, then says how many were left out.
func joinCapped(lines []string, max int) string {
	n := 0
	for i, l := range lines {
		n += len([]rune(l)) + 1
		if n > max-40 {
			return strings.Join(lines[:i], "\n") + "\n" + esc(fmt.Sprintf("… and %d more", len(lines)-i))
		}
	}
	return strings.Join(lines, "\n")
}

// clip removes control and format characters (bidi overrides, zero-width)
// and caps s at n runes, all on one line.
func clip(s string, n int) string { return clipLines(s, n, false) }

func clipLines(s string, n int, keepNL bool) string {
	var b strings.Builder
	i := 0
	for _, r := range s {
		if r == '\t' || (r == '\n' && !keepNL) {
			r = ' '
		}
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			continue
		}
		if i == n {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		i++
	}
	return b.String()
}

// label is plain text for a button (no markup there), capped.
func label(s string, n int) string { return clip(s, n) }

func size(n int64) string {
	if n < 0 {
		return "size unknown"
	}
	return policy.HumanBytes(n)
}

// formatProbe is the first answer to a link.
func formatProbe(p *engine.ProbeResult) string {
	var b strings.Builder
	name := p.Filename
	if name == "" {
		name = p.URL
	}
	b.WriteString("🔗 " + bold(name) + "\n")
	var facts []string
	switch {
	case p.Kind == "git":
		facts = append(facts, "Git repository")
	case p.Kind == "folder":
		facts = append(facts, "web folder listing")
	case p.Type != nil && p.Type.Description != "":
		facts = append(facts, p.Type.Description)
	}
	if p.Kind != "git" {
		facts = append(facts, size(p.Size))
	}
	if p.CanResume {
		facts = append(facts, "resumable")
	} else if p.Kind == "" || p.Kind == "file" {
		facts = append(facts, "not resumable")
	}
	if len(facts) > 0 {
		b.WriteString(esc(strings.Join(facts, " · ")) + "\n")
	}
	if p.Contents != nil && p.Contents.Summary != "" {
		b.WriteString("📦 " + esc(p.Contents.Summary) + "\n")
	}
	for i, w := range p.Warnings {
		if i == 3 {
			b.WriteString(esc(fmt.Sprintf("⚠️ and %d more warnings", len(p.Warnings)-3)) + "\n")
			break
		}
		b.WriteString("⚠️ " + esc(w) + "\n")
	}
	if p.SHA256 != "" {
		b.WriteString("SHA-256 known: " + code(short(p.SHA256)) + "\n")
	}
	return strings.TrimSpace(b.String())
}

func short(hash string) string {
	if len(hash) > 16 {
		return hash[:16] + "…"
	}
	return hash
}

// pct is "45%" or "" when the size is unknown.
func pct(v engine.JobView) string {
	p := v.Progress()
	if p < 0 {
		return ""
	}
	return fmt.Sprintf("%d%%", int(p*100))
}

// formatJob is the job's progress message (edited as it changes).
func formatJob(v engine.JobView) string {
	name := v.Name
	if name == "" {
		name = v.URL
	}
	where := v.FinalPath
	if where == "" {
		where = v.Dir
	}
	switch v.State {
	case state.StateDone:
		s := "✅ " + bold(name) + " done"
		if v.ExpectedSize > 0 {
			s += esc(" · " + size(v.ExpectedSize))
		}
		switch {
		case v.Kind == "torrent":
			s += "\n" + esc("Downloaded and checked by "+v.TorrentClient+"; seeding is up to it")
		case v.Kind == "git":
			s += "\nGit commit " + code(short(v.Commit))
		case v.Verified:
			s += "\nSHA-256 OK (matches) " + code(short(v.SHA256))
		case v.SHA256 != "":
			s += "\nSHA-256 " + code(short(v.SHA256))
		}
		return s + "\nSaved to " + code(where)
	case state.StateFailed:
		return "❌ " + bold(name) + " failed\n" + esc(v.Error) + "\n" + esc("/retry "+v.ID)
	case state.StateCancelled:
		return "✖️ " + bold(name) + " cancelled"
	case state.StatePausedDisk:
		return "⏸ " + bold(name) + " paused: not enough free disk space\n" + esc("Free some space; it continues by itself.")
	case state.StatePausedNoDir:
		return "⏸ " + bold(name) + " paused: the save folder is gone"
	case state.StatePaused:
		return "⏸ " + bold(name) + " paused · " + esc(strings.TrimSpace(pct(v)+" "+"/resume "+v.ID))
	}
	icon := "⬇️"
	var facts []string
	if p := pct(v); p != "" {
		facts = append(facts, p)
	}
	if v.ExpectedSize > 0 {
		facts = append(facts, policy.HumanBytes(v.Downloaded)+" of "+policy.HumanBytes(v.ExpectedSize))
	} else if v.Downloaded > 0 {
		facts = append(facts, policy.HumanBytes(v.Downloaded))
	}
	if v.Speed > 0 && v.State == state.StateRunning {
		facts = append(facts, policy.HumanBytes(int64(v.Speed))+"/s")
	}
	if v.Kind == "torrent" && v.State == state.StateRunning {
		facts = append(facts, fmt.Sprintf("%d peers", v.Peers))
		if v.TorrentState != "" && v.TorrentState != "downloading" {
			facts = append(facts, v.TorrentState)
		}
	}
	if v.ETA > 0 && v.State == state.StateRunning {
		facts = append(facts, "ETA "+(time.Duration(v.ETA)*time.Second).Round(time.Second).String())
	}
	switch v.State {
	case state.StateQueued:
		icon = "🕓"
		facts = append([]string{"queued"}, facts...)
	case state.StateRetrying:
		icon = "🔁"
		facts = append([]string{"retrying"}, facts...)
	case state.StateVerifying:
		facts = append([]string{"verifying"}, facts...)
	}
	s := icon + " " + bold(name)
	if len(facts) > 0 {
		s += "\n" + esc(strings.Join(facts, " · "))
	}
	return s + "\nTo " + code(where) + " · id " + code(v.ID)
}

// formatList is /list: newest first, at most 15.
func formatList(views []engine.JobView) string {
	if len(views) == 0 {
		return "No downloads yet. Send me a link."
	}
	start := 0
	if len(views) > 15 {
		start = len(views) - 15
	}
	var lines []string
	for i := len(views) - 1; i >= start; i-- {
		v := views[i]
		line := code(v.ID) + " " + esc(string(v.State))
		if p := pct(v); p != "" && v.State != state.StateDone {
			line += " " + esc(p)
		}
		lines = append(lines, line+" · "+esc(clip(v.Name, 60)))
	}
	if start > 0 {
		lines = append(lines, esc(fmt.Sprintf("… and %d older", start)))
	}
	return strings.Join(lines, "\n")
}

// formatResult shows any other command's answer.
func formatResult(r command.Result) string {
	msg := strings.TrimSpace(r.Message)
	if msg == "" {
		msg = "done"
	}
	if !r.OK {
		return "❌ " + escLines(msg)
	}
	return escLines(msg)
}

// folderLabel shortens a path to its last element for buttons.
func folderLabel(p string) string {
	if b := filepath.Base(p); b != "" && b != "." && b != string(filepath.Separator) {
		return b
	}
	return p
}

const helpText = `<b>rdl</b>: send me a link and your PC downloads it.

/add &lt;link&gt; (or just send the link)
/list · /status &lt;id&gt; · /why &lt;id&gt;
/pause · /resume · /cancel · /retry &lt;id&gt;
/folders · /ls [folder] · /disk
/whendone sleep|hibernate|shutdown|nothing · /cancelpower (owner)
/whoami · /help`
