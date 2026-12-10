package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/inspect"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// isInteractive reports whether both stdin and stdout are terminals.
func isInteractive() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		st, err := f.Stat()
		if err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

var stdinReader = bufio.NewReader(os.Stdin)

func ask(w io.Writer, prompt string) string {
	fmt.Fprint(w, prompt)
	line, _ := stdinReader.ReadString('\n')
	return strings.TrimSpace(line)
}

// printProbe shows what a link is before anything is downloaded.
func printProbe(w io.Writer, r *engine.ProbeResult, maxEntries int) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "URL\t%s\n", r.URL)
	if r.Kind == "torrent" && r.Torrent != nil {
		t := r.Torrent
		fmt.Fprintf(tw, "Type\t%s\n", r.Type.Description)
		fmt.Fprintf(tw, "Name\t%s\n", t.Name)
		fmt.Fprintf(tw, "Info-hash\t%s\n", t.InfoHash)
		if r.Size >= 0 {
			fmt.Fprintf(tw, "Size\t%s\n", policy.HumanBytes(r.Size))
		}
		if t.PieceLength > 0 {
			fmt.Fprintf(tw, "Pieces\t%s each\n", policy.HumanBytes(t.PieceLength))
		}
		fmt.Fprintf(tw, "Trackers\t%d\n", len(t.Trackers))
		client := t.Client
		if client == "" {
			client = "none (torrents are off)"
		}
		fmt.Fprintf(tw, "Client\t%s\n", client)
	} else if r.Kind == "git" && r.Git != nil {
		g := r.Git
		fmt.Fprintf(tw, "Type\tGit repository %s/%s on %s\n", g.Repo.Owner, g.Repo.Name, g.Repo.Host)
		if g.Repo.Ref != "" {
			fmt.Fprintf(tw, "Branch/tag\t%s\n", g.Repo.Ref)
		}
		if g.Info != nil {
			if g.Info.Description != "" {
				fmt.Fprintf(tw, "About\t%s\n", g.Info.Description)
			}
			if g.Info.License != "" {
				fmt.Fprintf(tw, "License\t%s\n", g.Info.License)
			}
			if g.Info.Archived {
				fmt.Fprintf(tw, "Note\tthis repository is archived (read-only)\n")
			}
		}
		installed := "yes"
		if !g.GitInstalled {
			installed = "NO"
		}
		fmt.Fprintf(tw, "Git installed\t%s\n", installed)
	} else {
		if r.FinalURL != "" && r.FinalURL != r.URL {
			fu := r.FinalURL
			if len(fu) > 100 {
				fu = fu[:100] + "..."
			}
			extra := fmt.Sprintf("%d redirects", r.Redirects)
			if r.Signed {
				extra += ", signed"
				if r.ExpiresIn > 0 {
					extra += ", expires in ~" + r.ExpiresIn.Round(time.Minute).String()
				}
			}
			fmt.Fprintf(tw, "Final URL\t%s (%s)\n", fu, extra)
		}
		if r.Type != nil {
			fmt.Fprintf(tw, "Type\t%s\n", r.Type.Description)
		}
		if r.Kind != "folder" {
			fmt.Fprintf(tw, "Size\t%s\n", policy.HumanBytes(r.Size))
			fmt.Fprintf(tw, "Resumable\t%s\n", r.Resumable)
			ver := []string{}
			if r.ETag != "" {
				ver = append(ver, "ETag "+r.ETag)
			}
			if r.LastModified != "" {
				ver = append(ver, "Last-Modified "+r.LastModified)
			}
			if len(ver) == 0 {
				ver = []string{"none"}
			}
			fmt.Fprintf(tw, "Version\t%s\n", strings.Join(ver, "  "))
			if r.SHA256 != "" {
				fmt.Fprintf(tw, "Checksum\tSHA-256 %s\n", r.SHA256)
			} else {
				fmt.Fprintf(tw, "Checksum\tunknown (pass --sha256 to verify)\n")
			}
			fmt.Fprintf(tw, "Filename\t%s (from %s)\n", r.Filename, r.FilenameSource)
			if r.Encoding != "" {
				fmt.Fprintf(tw, "Encoding\t%s\n", r.Encoding)
			}
		}
	}
	if r.Contents != nil {
		fmt.Fprintf(tw, "Contents\t%s\n", r.Contents.Summary)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(tw, "Note\t%s\n", n)
	}
	for _, x := range r.Warnings {
		fmt.Fprintf(tw, "Warning\t%s\n", x)
	}
	fmt.Fprintf(tw, "Verdict\t%s\n", r.Verdict)
	tw.Flush()
	if r.Contents != nil && maxEntries > 0 {
		printEntries(w, r.Contents, maxEntries)
	}
}

func printEntries(w io.Writer, c *inspect.Contents, max int) {
	n := 0
	for _, e := range c.Entries {
		if n >= max {
			break
		}
		size := ""
		if e.Size >= 0 && !e.Dir {
			size = "  " + policy.HumanBytes(e.Size)
		}
		name := e.Name
		if e.Dir && !strings.HasSuffix(name, "/") {
			name += "/"
		}
		fmt.Fprintf(w, "    %s%s\n", name, size)
		n++
	}
	total := c.Files + c.Folders
	if c.Kind == "safetensors" {
		total = len(c.Entries)
	}
	if more := total - n; more > 0 || c.Truncated {
		fmt.Fprintf(w, "    ... and %d more (rdl probe --json shows up to %d)\n", max0(more), inspect.MaxEntries)
	}
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// pickFolder offers up to 5 suggested folders (learned from earlier
// choices, plus the save folders and the default), each with its reason.
// Enter takes the first. A parent folder opens its subfolders. It returns
// the chosen folder ("" = default, nothing asked) and, when a suggestion
// was used, why (stored on the job for `rdl why`).
func pickFolder(a *app, w io.Writer, plan []planned) (dir, reason string, err error) {
	u, name, kind := "", "", ""
	if len(plan) > 0 {
		u = plan[0].url
		if r := plan[0].probed; r != nil && plan[0].tdata != nil && r.Torrent != nil {
			// A .torrent file on this computer is learned like its magnet link.
			u = (&torrent.Magnet{InfoHash: r.Torrent.InfoHash, Name: r.Torrent.Name}).String()
		}
		if r := plan[0].probed; r != nil {
			name = r.Filename
			if r.Type != nil {
				kind = r.Type.Kind
			}
		}
	}
	var sg []places.Suggestion
	if u != "" {
		args := []string{u}
		if name != "" {
			args = append(args, name)
		}
		r := a.dispatch(context.Background(), "suggest", args, map[string]string{"kind": kind})
		sg, _ = r.Data.([]places.Suggestion)
	}
	if sg == nil {
		// No link to rank for: the save folders and the default.
		sg = places.Open(filepath.Join(config.StateDir(), places.FileName)).Suggest(a.paths, places.Features{})
	}
	if len(sg) == 0 || (len(sg) == 1 && !sg[0].IsParent) {
		return "", "", nil
	}
	fmt.Fprintln(w, "\nSave to:")
	width := 0
	for _, s := range sg {
		if n := len([]rune(s.Label)); n > width {
			width = n
		}
	}
	for i, s := range sg {
		fmt.Fprintf(w, "  %d) %s%s  %s\n", i+1, s.Label, strings.Repeat(" ", width-len([]rune(s.Label))), s.Reason)
	}
	fmt.Fprintln(w, "  o) Other folder (type a path)")
	for {
		ans := ask(w, "Choose a number, or type a folder path [1]: ")
		if strings.EqualFold(ans, "o") {
			ans = ask(w, "Folder (inside a save folder, or @Label/sub): ")
			if ans == "" {
				continue
			}
		}
		pick := -1
		if ans == "" {
			pick = 0
		} else if n, err := strconv.Atoi(ans); err == nil {
			if n < 1 || n > len(sg) {
				fmt.Fprintln(w, "No such number.")
				continue
			}
			pick = n - 1
		}
		if pick < 0 {
			d, err := a.paths.ResolveDir(ans)
			if err != nil {
				fmt.Fprintln(w, "Can't use that folder:", err)
				fmt.Fprintln(w, "To save somewhere new (another drive, say), add it once: `rdl roots add <folder>`, or open the web UI at this PC: Setup → Save folders → Browse….")
				continue
			}
			return d, "", nil
		}
		s := sg[pick]
		why := fmt.Sprintf("suggested %q: %s", s.Label, s.Reason)
		if !s.IsParent {
			return s.Path, why, nil
		}
		d, ok := pickChild(a, w, s.Path)
		if !ok {
			continue // back to the suggestions
		}
		if d != s.Path {
			why += "; you picked " + filepath.Base(d) + " inside"
		}
		return d, why, nil
	}
}

// pickChild lists the subfolders of a parent, newest first, plus "New
// folder". It returns false to go back.
func pickChild(a *app, w io.Writer, parent string) (string, bool) {
	kids, err := places.Children(a.paths, parent)
	if err != nil {
		fmt.Fprintln(w, "Can't open that folder:", err)
		return "", false
	}
	const show = 15
	if len(kids) > show {
		kids = kids[:show]
	}
	fmt.Fprintf(w, "\nInside %s (newest first):\n", filepath.Base(parent))
	for i, k := range kids {
		fmt.Fprintf(w, "  %d) %s\n", i+1, k)
	}
	fmt.Fprintln(w, "  n) New folder")
	fmt.Fprintf(w, "  .) %s itself\n", filepath.Base(parent))
	fmt.Fprintln(w, "  b) Back")
	def := "1"
	if len(kids) == 0 {
		def = "n"
	}
	for {
		ans := strings.ToLower(ask(w, "Choose ["+def+"]: "))
		if ans == "" {
			ans = def
		}
		switch ans {
		case "b":
			return "", false
		case ".":
			return parent, true
		case "n":
			name := ask(w, "New folder name: ")
			if name == "" {
				continue
			}
			d, err := a.paths.Mkdir(parent, name)
			if err != nil {
				fmt.Fprintln(w, "Can't create it:", err)
				continue
			}
			return d, true
		}
		n, err := strconv.Atoi(ans)
		if err != nil || n < 1 || n > len(kids) {
			fmt.Fprintln(w, "No such choice.")
			continue
		}
		d, err := a.paths.ResolveDir(filepath.Join(parent, kids[n-1]))
		if err != nil {
			fmt.Fprintln(w, "Can't use that folder:", err)
			continue
		}
		return d, true
	}
}

func confirm(w io.Writer, prompt string) bool {
	ans := strings.ToLower(ask(w, prompt+" [Y/n]: "))
	return ans == "" || ans == "y" || ans == "yes"
}

type planned struct {
	url    string
	sha    string
	size   int64
	probed *engine.ProbeResult
	tdata  []byte // a .torrent file on this computer
}

// planDownloads probes every link first and expands web folders when
// --all is given. It prints what each link is unless quiet.
func planDownloads(ctx context.Context, a *app, urls []string, all, quiet bool, w io.Writer) ([]planned, error) {
	var out []planned
	for _, u := range urls {
		if path, data, ok, err := localTorrent(u); ok || err != nil {
			if err != nil {
				return nil, err
			}
			r, err := probeLocalTorrent(a.cfg, path, data)
			if err != nil {
				return nil, err
			}
			if !quiet {
				printProbe(w, r, 15)
				fmt.Fprintln(w)
			}
			out = append(out, planned{url: path, probed: r, tdata: data})
			continue
		}
		r, err := a.probe(ctx, u)
		if err != nil {
			if errors.Is(err, policy.ErrBlocked) {
				return nil, fmt.Errorf("%s: %w", u, err)
			}
			if !quiet {
				fmt.Fprintf(w, "%s: could not inspect (%v); trying anyway\n", u, err)
			}
			out = append(out, planned{url: u})
			continue
		}
		if !quiet {
			printProbe(w, r, 15)
			fmt.Fprintln(w)
		}
		if r.Kind == "folder" {
			if !all {
				return nil, fmt.Errorf("%s is a web folder; add --all to download its %d files (subfolders are not included)", u, r.Contents.Files)
			}
			for _, e := range r.Contents.Entries {
				if !e.Dir {
					out = append(out, planned{url: e.URL})
				}
			}
			continue
		}
		p := planned{url: u, probed: r}
		if r.SHA256 != "" {
			p.sha = r.SHA256
		}
		if r.Kind == "file" && r.Size > 0 && r.Encoding == "" {
			p.size = r.Size
		}
		out = append(out, p)
	}
	return out, nil
}
