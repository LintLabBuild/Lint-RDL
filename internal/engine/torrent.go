package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/inspect"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
)

// Torrents: rdl has no BitTorrent engine. A torrent job hands the magnet
// link or .torrent file to the user's own client (Options.Torrent) with
// the chosen save folder, then only asks the client for progress. The
// client checks every piece hash, talks to peers and trackers, and seeds
// under its own settings; rdl never reads the downloaded files.

// ErrTorrentOff is returned for torrents when no client is configured.
var ErrTorrentOff = fmt.Errorf("%w: torrents are off; the owner turns them on at the PC with `rdl torrent setup` (rdl hands them to your own torrent client, see docs/TORRENTS.md)", policy.ErrBlocked)

// TorrentEnabled reports whether a torrent client is configured.
func (m *Manager) TorrentEnabled() bool { return m.o.Torrent != nil }

// TorrentClientName is the configured client's name ("" if none).
func (m *Manager) TorrentClientName() string {
	if m.o.Torrent == nil {
		return ""
	}
	return m.o.Torrent.Name()
}

// IsTorrent reports whether a request is a torrent: a magnet link, a
// .torrent file read at the PC, a link marked as a torrent, or (with a
// client configured) a link ending in .torrent. Without a client, a
// .torrent link is an ordinary small file.
func (m *Manager) IsTorrent(rawURL, as string, hasData bool) bool {
	if hasData || as == "torrent" || torrent.IsMagnet(rawURL) {
		return true
	}
	return m.o.Torrent != nil && hasTorrentExt(rawURL)
}

func hasTorrentExt(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(path.Ext(u.Path), ".torrent")
}

// fetchTorrent downloads a .torrent file through the policy-checked
// client (public addresses only), at most torrent.MaxTorrentSize bytes.
func (m *Manager) fetchTorrent(ctx context.Context, u *url.URL) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := newReq(ctx, http.MethodGet, u.String(), m.o.UserAgent)
	if err != nil {
		return nil, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch the .torrent file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("could not fetch the .torrent file: server answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, torrent.MaxTorrentSize+1))
	if err != nil {
		return nil, fmt.Errorf("could not fetch the .torrent file: %w", err)
	}
	if len(b) > torrent.MaxTorrentSize {
		return nil, fmt.Errorf("the .torrent file is larger than %d MB", torrent.MaxTorrentSize>>20)
	}
	return b, nil
}

// addTorrent queues a torrent job. The .torrent file is fetched (or the
// magnet link read) now, so a bad link fails at once and duplicates are
// found by info-hash.
func (m *Manager) addTorrent(r AddRequest) (*state.Job, error) {
	if m.o.Torrent == nil {
		return nil, ErrTorrentOff
	}
	var (
		data   []byte
		hash   string
		name   string
		size   int64 = -1
		files  int
		jobURL string
	)
	switch {
	case len(r.TorrentData) > 0:
		data = r.TorrentData
	case torrent.IsMagnet(r.URL):
		mg, err := torrent.ParseMagnet(r.URL)
		if err != nil {
			return nil, err
		}
		hash, name, jobURL = mg.InfoHash, mg.Name, mg.String()
	default:
		u, err := m.o.URLPolicy.CheckRawURL(r.URL)
		if err != nil {
			return nil, err
		}
		if data, err = m.fetchTorrent(m.ctx, u); err != nil {
			return nil, err
		}
		jobURL = u.String()
	}
	if data != nil {
		meta, err := torrent.ParseTorrent(data)
		if err != nil {
			return nil, err
		}
		hash, name, size, files = meta.InfoHash, meta.Name, meta.TotalSize, len(meta.Files)
		if jobURL == "" {
			jobURL = (&torrent.Magnet{InfoHash: hash, Name: name}).String()
		}
	}
	dir, err := m.o.Paths.ResolveDir(r.Dir)
	if err != nil {
		return nil, err
	}
	id := newID()
	fixed := false
	if strings.TrimSpace(r.Name) != "" {
		name, fixed = r.Name, true
	}
	name = policy.SanitizeFilename(name, "torrent-"+hash[:8])
	now := time.Now().UTC()
	job := &state.Job{
		ID: id, Kind: "torrent", URL: jobURL, Dir: dir, Name: name, NameFixed: fixed,
		Owner: r.Owner, Via: r.Via, CreatedAt: now, UpdatedAt: now, DestReason: capReason(r.DestReason),
		ExpectedSize: size, State: state.StateQueued, Resumable: true, FileCount: files,
		InfoHash: hash, TorrentFile: data, TorrentClient: m.o.Torrent.Name(),
	}
	return m.queue(job, r)
}

// torrentErr sorts client errors: wrong credentials and unusable
// torrents need the user; anything else (client not running, timeouts)
// is retried with the normal back-off.
func torrentErr(name string, err error) error {
	switch {
	case errors.Is(err, torrent.ErrAuth), errors.Is(err, torrent.ErrEndpoint), errors.Is(err, torrent.ErrBencode),
		errors.Is(err, torrent.ErrMagnet), errors.Is(err, torrent.ErrV2Only):
		return permErr("%v", err)
	}
	return retryErr("%s: %v", name, err)
}

// attemptTorrent hands the torrent to the client (unless it already has
// it: after a restart rdl re-attaches by info-hash) and follows its
// progress until the client reports it complete.
func (m *Manager) attemptTorrent(ctx context.Context, jr *jobRun) error {
	tc := m.o.Torrent
	if tc == nil {
		return permErr("%v", ErrTorrentOff)
	}
	j := m.snapshot(jr)
	if !torrent.ValidHash(j.InfoHash) {
		return permErr("torrent job without a valid info-hash")
	}
	name := tc.Name()
	if !j.TorrentAdded {
		if _, err := os.Stat(j.Dir); err != nil {
			return &attemptError{kind: kindNoDir, err: fmt.Errorf("save folder is gone (drive unplugged?): %s", j.Dir)}
		}
		if real, err := m.o.Paths.ResolveDir(j.Dir); err != nil {
			return &attemptError{kind: kindPermanent, err: err}
		} else if !strings.EqualFold(real, j.Dir) {
			return permErr("save folder %s now points to %s; refusing", j.Dir, real)
		}
		_, err := tc.Status(ctx, j.InfoHash)
		switch {
		case errors.Is(err, torrent.ErrNotFound):
			src := torrent.Source{Torrent: j.TorrentFile}
			if len(src.Torrent) == 0 {
				src.Magnet = j.URL
			}
			if _, err := tc.Add(ctx, src, j.Dir); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return torrentErr(name, err)
			}
			m.audit("download", "", "", &j, "handed to "+name)
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return torrentErr(name, err)
		}
		j = m.snapshot(jr)
		j.TorrentAdded = true
		if err := m.commit(jr, &j); err != nil {
			return err
		}
	}
	if j.TorrentPaused {
		if err := tc.Resume(ctx, j.InfoHash); err != nil && !errors.Is(err, torrent.ErrNotFound) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return torrentErr(name, err)
		}
		j = m.snapshot(jr)
		j.TorrentPaused = false
		m.commit(jr, &j)
	}

	// Keep the PC awake only while bytes move; a stalled torrent (no
	// seeds, paused client, checking) lets it sleep after two quiet polls.
	held, quiet, lastDone := false, 0, int64(-1)
	defer func() {
		if held {
			m.awake.Release()
		}
	}()
	for {
		p, err := tc.Status(ctx, j.InfoHash)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, torrent.ErrNotFound) {
			return permErr("%s no longer has this torrent (removed there?); rdl deleted nothing. Retry hands it over again", name)
		}
		if err != nil {
			return torrentErr(name, err)
		}
		j = m.snapshot(jr)
		changed := false
		if p.Name != "" && !j.NameFixed && p.State != torrent.StateMetadata && !strings.HasPrefix(p.Name, "[METADATA]") {
			if n := policy.SanitizeFilename(p.Name, j.Name); n != j.Name {
				j.Name, changed = n, true
			}
		}
		if p.Total > 0 && p.Total != j.ExpectedSize {
			j.ExpectedSize, changed = p.Total, true
		}
		if p.Files > 0 && p.Files != j.FileCount {
			j.FileCount, changed = p.Files, true
		}
		if changed {
			m.commit(jr, &j)
		}
		m.mu.Lock()
		jr.written.Store(p.Done)
		jr.speed = float64(p.Speed)
		jr.peers = p.Peers
		jr.tstate = p.State
		v := m.viewLocked(jr)
		m.mu.Unlock()
		m.emit(Event{Type: EvProgress, Job: v})
		if moving := p.Speed > 0 || (lastDone >= 0 && p.Done > lastDone); moving && !p.Complete {
			quiet = 0
			if !held {
				m.awake.Acquire()
				held = true
			}
		} else if quiet++; quiet >= 2 && held {
			m.awake.Release()
			held = false
		}
		lastDone = p.Done
		if p.State == torrent.StateError {
			msg := p.Error
			if msg == "" {
				msg = name + " reports an error"
			}
			return retryErr("%s", msg)
		}
		if p.Complete {
			return m.finishTorrent(ctx, jr, p)
		}
		t := time.NewTimer(m.o.TorrentPoll)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

func (m *Manager) finishTorrent(ctx context.Context, jr *jobRun, p *torrent.Progress) error {
	j := m.snapshot(jr)
	final := filepath.Join(j.Dir, j.Name)
	if err := m.o.Paths.CheckFinalPath(final); err != nil {
		final = j.Dir // only shown to the user; the client wrote the files
	}
	if files, err := m.o.Torrent.Files(ctx, j.InfoHash); err == nil && len(files) > 0 {
		j.FileCount = len(files)
	}
	j.FinalPath = final
	j.ExpectedSize, j.Written = p.Total, p.Total
	j.DoneAt = time.Now().UTC()
	j.Error = ""
	j.Notice = m.o.Torrent.Name() + " checked every piece; seeding follows its own settings"
	m.commit(jr, &j)
	m.mu.Lock()
	jr.speed = 0
	m.mu.Unlock()
	m.setState(jr, state.StateDone, "")
	m.audit("download", "", "", &j, "done torrent "+j.InfoHash+" (pieces checked by "+m.o.Torrent.Name()+")")
	return nil
}

// pauseInClient pauses a torrent in the client when rdl pauses its job.
func (m *Manager) pauseInClient(jr *jobRun) {
	j := m.snapshot(jr)
	if j.Kind != "torrent" || !j.TorrentAdded || m.o.Torrent == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.o.Torrent.Pause(ctx, j.InfoHash); err != nil {
		m.mu.Lock()
		jr.job.Notice = "could not pause it in " + m.o.Torrent.Name() + ": " + shortErr(err)
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	jr.job.TorrentPaused = true
	jr.job.Notice = ""
	m.mu.Unlock()
}

// removeFromClient takes a cancelled torrent out of the client (data is
// kept unless the user asked to delete it).
func (m *Manager) removeFromClient(jr *jobRun) {
	m.mu.Lock()
	j := *jr.job
	del := jr.deleteData
	m.mu.Unlock()
	if j.Kind != "torrent" || !j.TorrentAdded || m.o.Torrent == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	note := "removed from " + m.o.Torrent.Name() + "; downloaded data kept"
	if del {
		note = "removed from " + m.o.Torrent.Name() + " with its downloaded data"
	}
	if err := m.o.Torrent.Remove(ctx, j.InfoHash, del); err != nil && !errors.Is(err, torrent.ErrNotFound) {
		note = "could not remove it from " + m.o.Torrent.Name() + " (" + shortErr(err) + "); remove it there"
	}
	m.mu.Lock()
	jr.job.TorrentAdded = false
	jr.job.Notice = note
	m.mu.Unlock()
}

// ---- probe ----

// TorrentProbe describes a magnet link or .torrent file.
type TorrentProbe struct {
	InfoHash    string   `json:"info_hash"`
	Name        string   `json:"name"`
	Magnet      bool     `json:"magnet,omitempty"`
	Trackers    []string `json:"trackers,omitempty"`
	PieceLength int64    `json:"piece_length,omitempty"`
	Private     bool     `json:"private,omitempty"`
	Hybrid      bool     `json:"hybrid,omitempty"`
	// Client is the configured client's name ("" = torrents are off).
	Client string `json:"client,omitempty"`
}

// maxTorrentEntries caps the file list a probe returns.
const maxTorrentEntries = 1000

// ProbeTorrent describes a parsed .torrent file or magnet link (exactly
// one is non-nil). client is the configured client's name, or "".
func ProbeTorrent(meta *torrent.Meta, mg *torrent.Magnet, link, client string) *ProbeResult {
	res := &ProbeResult{URL: link, Kind: "torrent", Size: -1, Resumable: "client resumes it",
		Type: &inspect.Type{Kind: "torrent", Description: "BitTorrent"}}
	tp := &TorrentProbe{Client: client}
	if mg != nil {
		tp.InfoHash, tp.Name, tp.Trackers, tp.Magnet = mg.InfoHash, mg.Name, mg.Trackers, true
		res.Type.Description = "BitTorrent magnet link"
		res.Notes = append(res.Notes, "the file list appears once your torrent client has the metadata from peers")
	} else {
		tp.InfoHash, tp.Name, tp.Trackers = meta.InfoHash, meta.Name, meta.Trackers
		tp.PieceLength, tp.Private, tp.Hybrid = meta.PieceLength, meta.Private, meta.Hybrid
		res.Type.Description = "BitTorrent .torrent file"
		res.Size = meta.TotalSize
		c := &inspect.Contents{Kind: "torrent", Files: len(meta.Files), TotalSize: meta.TotalSize}
		for i, f := range meta.Files {
			if i == maxTorrentEntries {
				c.Truncated = true
				break
			}
			c.Entries = append(c.Entries, inspect.Entry{Name: f.Path, Size: f.Size})
		}
		c.Summary = fmt.Sprintf("torrent with %d files, %s", len(meta.Files), policy.HumanBytes(meta.TotalSize))
		if len(meta.Files) == 1 {
			c.Summary = "torrent with 1 file, " + policy.HumanBytes(meta.TotalSize)
		}
		res.Contents = c
		if meta.Private {
			res.Notes = append(res.Notes, "private torrent: only its own trackers are used")
		}
		if meta.Hybrid {
			res.Notes = append(res.Notes, "hybrid v1+v2 torrent: rdl follows it by its v1 info-hash")
		}
	}
	res.Torrent = tp
	res.Filename = policy.SanitizeFilename(tp.Name, "torrent-"+tp.InfoHash[:8])
	res.FilenameSource = "torrent name"
	if client == "" {
		res.Verdict = "Torrents are off. The owner can turn them on at the PC with `rdl torrent setup`: rdl then hands them to your own torrent client (qBittorrent, Transmission or aria2)."
		if mg == nil && link != "" && !strings.HasPrefix(link, "magnet:") {
			res.Verdict += " Until then this .torrent file is saved as an ordinary file."
		}
	} else {
		res.Verdict = "Will be handed to " + client + ", which downloads it, checks every piece and seeds under its own settings; rdl shows the progress. You are responsible for what you download."
	}
	return res
}

// probeTorrentLink fetches and describes a .torrent link (after the HTTP
// probe found one).
func (m *Manager) probeTorrentLink(ctx context.Context, res *ProbeResult) *ProbeResult {
	u, err := m.o.URLPolicy.CheckRawURL(res.URL)
	if err != nil {
		return res
	}
	data, err := m.fetchTorrent(ctx, u)
	if err != nil {
		res.Notes = append(res.Notes, shortErr(err))
		return res
	}
	meta, err := torrent.ParseTorrent(data)
	if err != nil {
		res.Notes = append(res.Notes, "looks like a .torrent file but can't be read: "+shortErr(err))
		return res
	}
	tr := ProbeTorrent(meta, nil, res.URL, m.TorrentClientName())
	tr.FinalURL, tr.Redirects, tr.Status, tr.ContentType = res.FinalURL, res.Redirects, res.Status, res.ContentType
	tr.Notes = append(res.Notes, tr.Notes...)
	return tr
}

// looksLikeTorrent: the HTTP probe found a .torrent file.
func looksLikeTorrent(res *ProbeResult) bool {
	if res == nil || res.Status >= 400 {
		return false
	}
	if strings.Contains(strings.ToLower(res.ContentType), "application/x-bittorrent") {
		return true
	}
	if res.Type != nil && strings.Contains(res.Type.Description, "BitTorrent") {
		return true
	}
	return strings.EqualFold(path.Ext(res.Filename), ".torrent")
}
