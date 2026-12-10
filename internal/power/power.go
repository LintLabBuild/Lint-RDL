// Package power keeps the PC awake while downloads run, and runs the
// power actions (sleep, hibernate, shut down) when the queue is done or
// on request, always after a countdown that can be cancelled.
package power

import "sync"

// Awake holds a keep-awake request while count > 0.
type Awake struct {
	mu    sync.Mutex
	count int
	rel   func()
}

// Acquire increments the hold count; the first holder starts keep-awake.
func (a *Awake) Acquire() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.count++
	if a.count == 1 {
		a.rel = keepAwake()
	}
}

// Release decrements the hold count; the last holder lets the PC sleep.
func (a *Awake) Release() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.count == 0 {
		return
	}
	a.count--
	if a.count == 0 && a.rel != nil {
		a.rel()
		a.rel = nil
	}
}

// ReleaseAll drops every hold at once, so the PC may sleep right now (a
// power action is about to run). Later Releases of the dropped holds are
// harmless; a new Acquire starts keep-awake again.
func (a *Awake) ReleaseAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.count = 0
	if a.rel != nil {
		a.rel()
		a.rel = nil
	}
}

// Held reports whether a keep-awake request is active.
func (a *Awake) Held() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.count > 0
}
