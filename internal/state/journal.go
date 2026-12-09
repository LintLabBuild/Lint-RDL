// Package state persists jobs (the journal), the audit log and the
// single-instance lock.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// JobState is the life-cycle state of a job.
type JobState string

// Job states.
const (
	StateQueued      JobState = "queued"
	StateRunning     JobState = "running"
	StateRetrying    JobState = "retrying"     // waiting before the next attempt
	StatePaused      JobState = "paused"       // paused by a user
	StatePausedDisk  JobState = "paused-disk"  // waiting for free space
	StatePausedNoDir JobState = "paused-nodir" // save folder vanished
	StateVerifying   JobState = "verifying"
	StateDone        JobState = "done"
	StateFailed      JobState = "failed"
	StateCancelled   JobState = "cancelled"
)

// Terminal reports whether no more work will happen without user action.
func (s JobState) Terminal() bool {
	return s == StateDone || s == StateFailed || s == StateCancelled
}

// Job is everything rdl must remember to resume a download after a crash.
type Job struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind,omitempty"`      // "" = file over HTTP, "git" = repository clone, "torrent" = handed to the user's torrent client
	URL       string    `json:"url"`                 // original URL, re-requested on every attempt
	FinalURL  string    `json:"final_url,omitempty"` // last URL after redirects (informational)
	Dir       string    `json:"dir"`                 // real, checked save folder
	Name      string    `json:"name"`                // cleaned file name (may still change if taken)
	NameFixed bool      `json:"name_fixed,omitempty"`
	PartPath  string    `json:"part_path"`
	Owner     string    `json:"owner,omitempty"` // identity that added the job
	Via       string    `json:"via,omitempty"`   // interface (cli, web, telegram, mcp)
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	ExpectedSize   int64  `json:"expected_size"` // -1 unknown
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	ETag           string `json:"etag,omitempty"`
	LastModified   string `json:"last_modified,omitempty"`
	Resumable      bool   `json:"resumable"`
	// ResumeMode decides what happens when the server can't resume:
	// "" (manager default), auto, ratchet, missing-only, restart.
	ResumeMode string `json:"resume_mode,omitempty"`
	// RangeBroken: the server answers range requests wrongly, so rdl stops
	// asking for ranges (and relies on the ratchet).
	RangeBroken bool `json:"range_broken,omitempty"`
	// VerifyPrefix: the link was replaced (relink) and the saved part has
	// not yet been checked against the new server.
	VerifyPrefix bool `json:"verify_prefix,omitempty"`

	Written   int64  `json:"written"`              // bytes durably on disk (fsync'd)
	HashState []byte `json:"hash_state,omitempty"` // sha256 state at Written

	// Segments is the number of parallel connections asked for this job
	// (0 = config default). See Seg.
	Segments int `json:"segments,omitempty"`
	// SegOff: this server can't be downloaded in segments (no working
	// ranges, no strong validator, unknown size); use one connection.
	SegOff bool `json:"seg_off,omitempty"`
	// Seg is the state of a segmented download. While it is set, Written
	// is still the in-order durable prefix [0, Written) (so any code, or
	// an older rdl, that ignores Seg stays correct), and HashState is
	// unused (Seg has its own hash state for the in-order prefix).
	Seg *SegState `json:"seg,omitempty"`

	State    JobState `json:"state"`
	Error    string   `json:"error,omitempty"`
	Notice   string   `json:"notice,omitempty"` // e.g. "file changed on server, restarted"
	Attempts int      `json:"attempts"`

	GitURL    string `json:"git_url,omitempty"`
	GitRef    string `json:"git_ref,omitempty"`
	GitFull   bool   `json:"git_full,omitempty"`
	Commit    string `json:"commit,omitempty"`
	FileCount int    `json:"file_count,omitempty"`

	// Torrent jobs (Kind "torrent"): the v1 info-hash rdl re-attaches by
	// after a restart, the .torrent file (absent for magnets; kept so a
	// retry can hand it over again), whether the client has it, and
	// whether rdl paused it there.
	InfoHash      string `json:"info_hash,omitempty"`
	TorrentFile   []byte `json:"torrent_file,omitempty"`
	TorrentAdded  bool   `json:"torrent_added,omitempty"`
	TorrentPaused bool   `json:"torrent_paused,omitempty"`
	TorrentClient string `json:"torrent_client,omitempty"`

	FinalPath string `json:"final_path,omitempty"`
	// DestReason says why the job went to Dir when a suggestion was used
	// (shown by `rdl why`), or that it was moved there later.
	DestReason string    `json:"dest_reason,omitempty"`
	SHA256     string    `json:"sha256,omitempty"` // computed hash of the finished file
	Verified   bool      `json:"verified,omitempty"`
	DoneAt     time.Time `json:"done_at,omitempty"`
}

// SegState is a segmented download: Parts split [0, Size) into ranges;
// each part has its own durable progress.
type SegState struct {
	Size  int64     `json:"size"`
	Parts []SegPart `json:"parts"`
	// Hashed: the SHA-256 covers bytes [0, Hashed), which are durable and
	// in order; HashState is the hash state there.
	Hashed    int64  `json:"hashed"`
	HashState []byte `json:"hash_state,omitempty"`
	// Conns is how many connections the job may use now (lowered when the
	// server answers 429/503).
	Conns int `json:"conns"`
}

// SegPart is one range [Start, End). Done bytes from Start are durable.
type SegPart struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Done  int64 `json:"done"`
}

// DoneBytes is the sum of the durable bytes of all parts.
func (s *SegState) DoneBytes() int64 {
	var t int64
	for _, p := range s.Parts {
		t += p.Done
	}
	return t
}

// Complete reports whether the part is fully on disk.
func (p SegPart) Complete() bool { return p.Done >= p.End-p.Start }

// Prefix returns the end of the in-order durable prefix [0, x).
func (s *SegState) Prefix() int64 {
	var cur int64
	for _, p := range s.Parts { // parts are sorted by Start
		if p.Start != cur {
			break
		}
		cur = p.Start + p.Done
		if !p.Complete() {
			break
		}
	}
	return cur
}

// Valid reports whether the parts are sorted and exactly cover [0, Size).
func (s *SegState) Valid() bool {
	if s == nil || s.Size <= 0 || len(s.Parts) == 0 {
		return false
	}
	var cur int64
	for _, p := range s.Parts {
		if p.Start != cur || p.End <= p.Start || p.Done < 0 || p.Done > p.End-p.Start {
			return false
		}
		cur = p.End
	}
	return cur == s.Size && s.Hashed >= 0 && s.Hashed <= s.Prefix()
}

var idRe = regexp.MustCompile(`^[a-z0-9]{4,32}$`)

// ValidID reports whether id is a well-formed job id.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Journal stores one JSON file per job, written atomically
// (temp file + fsync + rename), so a crash never leaves a torn entry.
type Journal struct {
	dir string
	mu  sync.Mutex
}

// OpenJournal opens (and creates) a journal folder.
func OpenJournal(dir string) (*Journal, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Journal{dir: dir}, nil
}

// Dir returns the journal folder.
func (j *Journal) Dir() string { return j.dir }

func (j *Journal) path(id string) string { return filepath.Join(j.dir, id+".json") }

// Save writes job atomically.
func (j *Journal) Save(job *Job) error {
	if !ValidID(job.ID) {
		return fmt.Errorf("invalid job id %q", job.ID)
	}
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return WriteFileAtomic(j.path(job.ID), data, 0o600)
}

// Load reads one job.
func (j *Journal) Load(id string) (*Job, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("invalid job id %q", id)
	}
	data, err := os.ReadFile(j.path(id))
	if err != nil {
		return nil, err
	}
	var job Job
	if err := json.Unmarshal(data, &job); err != nil {
		return nil, fmt.Errorf("journal entry %s is corrupt: %w", id, err)
	}
	return &job, nil
}

// Delete removes a job's entry.
func (j *Journal) Delete(id string) error {
	if !ValidID(id) {
		return fmt.Errorf("invalid job id %q", id)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	err := os.Remove(j.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// All returns every job, oldest first. Corrupt entries are skipped and
// reported in the second return value.
func (j *Journal) All() ([]*Job, []error) {
	des, err := os.ReadDir(j.dir)
	if err != nil {
		return nil, []error{err}
	}
	var jobs []*Job
	var errs []error
	for _, de := range des {
		name := de.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		job, err := j.Load(strings.TrimSuffix(name, ".json"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(a, b int) bool {
		if jobs[a].CreatedAt.Equal(jobs[b].CreatedAt) {
			return jobs[a].ID < jobs[b].ID
		}
		return jobs[a].CreatedAt.Before(jobs[b].CreatedAt)
	})
	return jobs, errs
}

// WriteFileAtomic writes data to a temp file in the same folder, fsyncs it
// and renames it over path.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	syncDir(dir)
	return nil
}
