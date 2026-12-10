package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// capReason keeps a destination reason short and on one line.
func capReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for len(s) > 200 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// moveError explains a failed rename: another drive (EXDEV on Unix,
// ERROR_NOT_SAME_DEVICE on Windows), a file that vanished (for example
// moved by a concurrent `rdl move`), or anything else.
func moveError(err error) error {
	var en syscall.Errno
	if errors.As(err, &en) && (en == syscall.EXDEV || (runtime.GOOS == "windows" && en == errNotSameDevice)) {
		return fmt.Errorf("rdl can't move files to another drive yet; copy it yourself: %w", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the file is no longer there (moved or deleted); clear it from the list: %w", err)
	}
	return fmt.Errorf("could not move the file (in use?): %w", err)
}

// errNotSameDevice is Windows' ERROR_NOT_SAME_DEVICE.
const errNotSameDevice = syscall.Errno(17)

// ErrSameFolder is returned by Move when the file is already there.
var ErrSameFolder = errors.New("the file is already in that folder")

// Move moves a finished file into dir (any folder the path policy allows)
// and updates the job. It never overwrites: a taken name gets " (1)".
// Git repositories are refused for now. Moves run one at a time.
func (m *Manager) Move(id, dir, reason string) (JobView, error) {
	m.moveMu.Lock()
	defer m.moveMu.Unlock()
	m.mu.Lock()
	jr, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return JobView{}, ErrNotFound
	}
	j := *jr.job
	m.mu.Unlock()
	if j.State != state.StateDone || j.FinalPath == "" {
		return JobView{}, fmt.Errorf("job %s is %s; only finished downloads can be moved", id, j.State)
	}
	if j.Kind == "git" {
		return JobView{}, errors.New("moving Git repositories is not supported yet; move the folder yourself")
	}
	if j.Kind == "torrent" {
		return JobView{}, errors.New("torrent files belong to your torrent client; move them there (it keeps seeding from the new place)")
	}
	dest, err := m.o.Paths.ResolveDir(dir)
	if err != nil {
		return JobView{}, err
	}
	src := j.FinalPath
	if err := m.o.Paths.CheckFinalPath(src); err != nil {
		return JobView{}, err
	}
	fi, err := os.Lstat(src)
	if err != nil {
		return JobView{}, errors.New("the file is no longer there (moved or deleted); clear it from the list")
	}
	if !fi.Mode().IsRegular() {
		return JobView{}, fmt.Errorf("%s is not a plain file", src)
	}
	if real, err := policy.RealPath(filepath.Dir(src)); err == nil && policy.IsWithin(real, dest) && policy.IsWithin(dest, real) {
		return JobView{}, ErrSameFolder
	}
	target, err := policy.ReserveUniqueName(dest, filepath.Base(src))
	if err != nil {
		return JobView{}, err
	}
	if err := m.o.Paths.CheckFinalPath(target); err != nil {
		os.Remove(target)
		return JobView{}, err
	}
	if err := os.Rename(src, target); err != nil {
		os.Remove(target)
		return JobView{}, moveError(err)
	}
	m.mu.Lock()
	old := *jr.job
	jr.job.Dir = dest
	jr.job.Name = filepath.Base(target)
	jr.job.FinalPath = target
	jr.job.DestReason = capReason(reason)
	jr.job.UpdatedAt = time.Now().UTC()
	err = m.o.Journal.Save(jr.job)
	if err != nil {
		// Keep file and journal in step: put the file back and forget the move.
		if rerr := os.Rename(target, src); rerr == nil {
			*jr.job = old
		}
	}
	m.notifyLocked()
	v := m.viewLocked(jr)
	cp := *jr.job
	m.mu.Unlock()
	if err != nil {
		return v, fmt.Errorf("could not save the move: %w", err)
	}
	m.audit("move", "", "", &cp, "moved from "+src)
	m.emit(Event{Type: EvState, Job: v})
	return v, nil
}
