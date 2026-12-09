// Package service holds the parts of the background service that are not
// the API: its log file and start-at-login registration.
package service

import (
	"fmt"
	"os"
	"sync"
)

// LogName is the service log in the state folder.
const LogName = "rdl-service.log"

// RotatingFile is an append-only log file that rotates at MaxSize,
// keeping Keep old files (name.1 is the newest).
type RotatingFile struct {
	Path    string
	MaxSize int64 // default 10 MB
	Keep    int   // default 3

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Write appends p, rotating first if the file would grow past MaxSize.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	max := r.MaxSize
	if max <= 0 {
		max = 10 << 20
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	if r.size > 0 && r.size+int64(len(p)) > max {
		r.rotate()
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *RotatingFile) open() error {
	f, err := os.OpenFile(r.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

func (r *RotatingFile) rotate() {
	keep := r.Keep
	if keep <= 0 {
		keep = 3
	}
	r.f.Close()
	r.f = nil
	os.Remove(fmt.Sprintf("%s.%d", r.Path, keep))
	for i := keep - 1; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.%d", r.Path, i), fmt.Sprintf("%s.%d", r.Path, i+1))
	}
	os.Rename(r.Path, r.Path+".1")
}

// Close closes the file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
