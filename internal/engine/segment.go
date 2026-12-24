package engine

// Parallel segments: one file downloaded over several connections (and
// optionally several network adapters).
//
// Safety rules (they decide the design):
//   - Segments are used only when the server proved it answers ranges (a
//     real 206 with a matching Content-Range), the size is known and a
//     strong ETag or Last-Modified exists. Every segment request carries
//     If-Range, so a changed file answers 200 instead of a wrong piece.
//   - Any sign that the file changed stops every segment and restarts from
//     0: data from two versions is never mixed.
//   - Each segment's progress is durable on its own (fsync, then journal).
//     After a crash, a segment continues after its last checkpoint; bytes
//     past it are downloaded again.
//   - The SHA-256 covers the in-order durable prefix; the rest is hashed
//     from disk at the end. The final hash check is the single-stream one.

import (
	"context"
	"crypto/sha256"
	"encoding"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/netif"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// segMaxFails: a connection (and its network adapter) that fails this many
// times in a row without progress is dropped for this attempt; its ranges
// move to the other connections.
const segMaxFails = 3

// MaxSegments is the largest segment count per job.
const MaxSegments = 16

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// segmentsFor returns how many connections a job asks for: the job's own
// --segments, else the per-host config, else segments_per_file.
func (m *Manager) segmentsFor(j *state.Job) int {
	if j.Segments > 0 {
		return min(j.Segments, MaxSegments)
	}
	host := hostOf(j.URL)
	best, bestLen := 0, -1
	for h, n := range m.o.SegmentHosts {
		h = strings.ToLower(h)
		if (host == h || strings.HasSuffix(host, "."+h)) && len(h) > bestLen {
			best, bestLen = n, len(h)
		}
	}
	if bestLen >= 0 {
		return min(max(best, 1), MaxSegments)
	}
	return min(max(m.o.SegmentsPerFile, 1), MaxSegments)
}

// hostSlot takes one of the host's connection slots
// (max_connections_per_host, shared by all jobs).
// jr (may be nil) is told while the caller waits for a slot.
func (m *Manager) hostSlot(ctx context.Context, jr *jobRun, host string) (func(), error) {
	m.hostMu.Lock()
	ch := m.hosts[host]
	if ch == nil {
		ch = make(chan struct{}, m.o.MaxConnsPerHost)
		m.hosts[host] = ch
	}
	m.hostMu.Unlock()
	take := func() (func(), error) {
		var once sync.Once
		return func() { once.Do(func() { <-ch }) }, nil
	}
	select {
	case ch <- struct{}{}:
		return take()
	default:
	}
	if jr != nil {
		jr.hostWait.Add(1)
		defer jr.hostWait.Add(-1)
	}
	select {
	case ch <- struct{}{}:
		return take()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// netPath is one way out: a client, pinned to a network adapter or not.
type netPath struct {
	name   string // adapter label; "" = the OS's normal route
	client *http.Client
}

// netPaths returns the clients to use: one per chosen network adapter,
// or the normal client. http1 gives each request its own TCP connection.
func (m *Manager) netPaths(http1 bool) ([]netPath, error) {
	if m.o.Client != nil {
		return []netPath{{client: m.o.Client}}, nil
	}
	var ifs []netif.Iface
	if m.o.Adapters != nil {
		var err error
		if ifs, err = m.o.Adapters(); err != nil {
			return nil, err
		}
	}
	if len(ifs) == 0 {
		if !http1 {
			return []netPath{{client: m.client}}, nil
		}
		return []netPath{{client: m.cachedClient("h1", policy.ClientOptions{HTTP1: true, MPTCP: m.o.MPTCP})}}, nil
	}
	out := make([]netPath, 0, len(ifs))
	for _, it := range ifs {
		key := fmt.Sprintf("%s|%d|%s|%v", it.Name, it.Index, it.SourceAddr(), http1)
		out = append(out, netPath{name: it.String(), client: m.cachedClient(key, policy.ClientOptions{
			Pin: netif.Control(it, m.warn), LocalAddr: netif.LocalAddr(it), HTTP1: http1, MPTCP: m.o.MPTCP,
		})})
	}
	return out, nil
}

func (m *Manager) cachedClient(key string, o policy.ClientOptions) *http.Client {
	m.hostMu.Lock()
	defer m.hostMu.Unlock()
	if c, ok := m.clients[key]; ok {
		return c
	}
	c := m.o.URLPolicy.NewClient(o)
	m.clients[key] = c
	return c
}

func (m *Manager) warn(msg string) {
	if m.o.Warn != nil {
		m.o.Warn(msg)
	}
}

// segToSingle turns a segmented job back into a single-stream one: only
// the in-order durable prefix is kept (openPart truncates the rest).
func segToSingle(j *state.Job) {
	s := j.Seg
	j.Seg = nil
	if s == nil {
		return
	}
	p := s.Prefix()
	j.Written = p
	j.HashState = nil
	if s.Hashed == p && len(s.HashState) > 0 {
		j.HashState = s.HashState
	}
}

// segInfo is what the segment probe learned.
type segInfo struct {
	size     int64
	etag, lm string
}

func validatorOf(etag, lm string) string {
	if isStrongETag(etag) {
		return etag
	}
	return lm
}

// trySegmented runs the attempt in segments when the job asks for more
// than one connection and the server allows it. handled is false when the
// caller must run the single-stream path (j was adjusted for it).
func (m *Manager) trySegmented(ctx context.Context, jr *jobRun, j *state.Job) (handled bool, err error) {
	n := m.segmentsFor(j)
	want := n > 1 && j.Kind == "" && !j.SegOff && !j.RangeBroken && !j.VerifyPrefix
	// A part saved by one connection can be continued in segments only
	// when a validator proves it is the same file.
	if want && j.Seg == nil && j.Written > 0 && (!j.Resumable || validatorOf(j.ETag, j.LastModified) == "") {
		want = false
	}
	single := func() (bool, error) {
		if j.Seg != nil {
			segToSingle(j)
			if err := m.commit(jr, j); err != nil {
				return true, err
			}
		}
		return false, nil
	}
	if !want {
		return single()
	}
	paths, err := m.netPaths(true)
	if err != nil {
		return true, retryErr("%v", err)
	}
	info, err := m.segProbe(ctx, jr, j, paths[0].client)
	if err != nil {
		m.commit(jr, j)
		return true, err
	}
	if info == nil {
		return single()
	}
	return true, m.runSegments(ctx, jr, j, n, paths, info)
}

// segProbe asks for byte 0 to learn whether segments are safe. nil info
// (and no error) means: use one connection.
func (m *Manager) segProbe(ctx context.Context, jr *jobRun, j *state.Job, cl *http.Client) (*segInfo, error) {
	release, err := m.hostSlot(ctx, jr, hostOf(j.URL))
	if err != nil {
		return nil, err
	}
	defer release()
	req, err := newReq(ctx, http.MethodGet, j.URL, m.o.UserAgent)
	if err != nil {
		return nil, permErr("%v", err)
	}
	req.Header.Set("Range", "bytes=0-0")
	have := j.Written > 0 || j.Seg != nil
	if v := validatorOf(j.ETag, j.LastModified); have && v != "" {
		req.Header.Set("If-Range", v)
	}
	resp, err := cl.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, classify(err)
	}
	defer resp.Body.Close()
	defer io.CopyN(io.Discard, resp.Body, 4<<10) // reuse the connection when cheap
	j.FinalURL = resp.Request.URL.String()
	h := resp.Header
	off := func(msg string) (*segInfo, error) {
		j.SegOff = true
		m.notice(jr, j, msg+"; downloading with one connection")
		return nil, nil
	}
	switch code := resp.StatusCode; {
	case code == http.StatusPartialContent:
	case code == http.StatusOK:
		if !have {
			return off("server ignores range requests")
		}
		return nil, nil // maybe changed: the single-stream path decides
	case code == http.StatusRequestedRangeNotSatisfiable:
		return nil, nil
	default:
		if err := statusErr(j.ID, code, h, j.Written); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if strings.HasPrefix(h.Get("Content-Type"), "multipart/byteranges") {
		return off("server sends multipart range replies")
	}
	if enc := h.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return off("server compresses range replies")
	}
	cr, err := parseContentRange(h.Get("Content-Range"))
	if err != nil || cr.Unsat || cr.Start != 0 || cr.End != 0 || cr.Total <= 0 {
		return off("server's range replies don't match the request or the size is unknown")
	}
	etag, lm := h.Get("ETag"), h.Get("Last-Modified")
	if validatorOf(etag, lm) == "" {
		return off("server sends no strong ETag or Last-Modified, so segments could mix two versions of the file")
	}
	if err := m.acceptHeaders(j, resp); err != nil {
		return nil, err
	}
	if have {
		if (j.ETag != "" && etag != j.ETag) || (j.ETag == "" && j.LastModified != "" && lm != j.LastModified) ||
			(j.Seg != nil && j.Seg.Size != cr.Total) {
			return nil, nil // changed: the single-stream path restarts it
		}
	}
	if j.ExpectedSize >= 0 && cr.Total != j.ExpectedSize {
		return nil, nil // the single-stream path reports the mismatch
	}
	if cr.Total < 2*m.o.MinSegment {
		return nil, nil // too small to split
	}
	return &segInfo{size: cr.Total, etag: etag, lm: lm}, nil
}

// newSegState splits [0, size). A part already saved by one connection
// ([0, have), hash state hs) becomes the first, finished part.
func newSegState(size, have int64, hs []byte, n int, minSeg int64) *state.SegState {
	s := &state.SegState{Size: size, Conns: n}
	if have > 0 && have <= size {
		s.Parts = append(s.Parts, state.SegPart{Start: 0, End: have, Done: have})
		if len(hs) > 0 {
			s.Hashed, s.HashState = have, hs
		}
	} else {
		have = 0
	}
	rem := size - have
	if rem <= 0 {
		return s
	}
	k := int64(n)
	if minSeg > 0 {
		k = min(k, max(rem/minSeg, 1))
	}
	step := rem / k
	start := have
	for i := int64(0); i < k; i++ {
		end := start + step
		if i == k-1 {
			end = size
		}
		s.Parts = append(s.Parts, state.SegPart{Start: start, End: end})
		start = end
	}
	return s
}

// runSegments prepares the part file and runs the segment workers.
func (m *Manager) runSegments(ctx context.Context, jr *jobRun, j *state.Job, n int, paths []netPath, info *segInfo) error {
	pd, err := m.o.Paths.PartDir(j.Dir)
	if err != nil {
		return classify(err)
	}
	j.PartPath = filepath.Join(pd, j.ID+".part")
	if err := m.o.Paths.CheckFinalPath(filepath.Join(j.Dir, "x")); err != nil {
		return classify(err)
	}
	f, err := os.OpenFile(j.PartPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return classify(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	seg := j.Seg
	if !seg.Valid() || seg.Size != info.size {
		have := j.Written
		if j.Seg != nil || have > st.Size() {
			have = 0
		}
		seg = newSegState(info.size, have, j.HashState, n, m.o.MinSegment)
	} else {
		cp := *seg
		cp.Parts = append([]state.SegPart{}, seg.Parts...)
		seg = &cp
		for _, p := range seg.Parts {
			if p.Start+p.Done > st.Size() {
				// The part file is shorter than the journal says (lost or
				// replaced): start over.
				seg = newSegState(info.size, 0, nil, n, m.o.MinSegment)
				break
			}
		}
	}
	if seg.Conns <= 0 || seg.Conns > n {
		seg.Conns = n
	}
	if err := f.Truncate(info.size); err != nil {
		if isDiskFull(err) {
			return &attemptError{kind: kindDisk, err: fmt.Errorf("%w: %v", policy.ErrDiskSpace, err)}
		}
		return classify(err)
	}
	j.ETag, j.LastModified = info.etag, info.lm
	j.ExpectedSize = info.size
	j.Resumable = true
	j.HashState = nil
	j.Seg = seg
	j.Written = seg.Prefix()
	if err := m.commit(jr, j); err != nil {
		return err
	}
	if err := m.o.Disk.Check(j.Dir, info.size, info.size-seg.DoneBytes()); err != nil {
		if errors.Is(err, policy.ErrDiskSpace) {
			return &attemptError{kind: kindDisk, err: err}
		}
		return permErr("%v", err)
	}
	r := &segRun{
		m: m, jr: jr, j: j, f: f, size: info.size, url: j.URL, host: hostOf(j.URL),
		etag: info.etag, lm: info.lm, validator: validatorOf(info.etag, info.lm),
		paths: paths, conns: seg.Conns, h: sha256.New(),
	}
	for _, p := range seg.Parts {
		pos := p.Start + p.Done
		r.parts = append(r.parts, &segPart{start: p.Start, end: p.End, done: p.Done, pos: pos, claim: pos})
	}
	if seg.Hashed > 0 {
		if u, ok := r.h.(encoding.BinaryUnmarshaler); ok && u.UnmarshalBinary(seg.HashState) == nil {
			r.hashed = seg.Hashed
		} else {
			r.h.Reset()
		}
	}
	return r.run(ctx)
}

// segPart is one range at run time.
type segPart struct {
	start, end int64 // end shrinks when another connection takes over the tail
	done       int64 // durable bytes from start
	pos        int64 // written up to here (absolute offset)
	claim      int64 // being written up to here (pos + bytes in flight)
	busy       bool
}

// segFatal stops every segment.
type segFatal struct {
	kind int
	err  error
}

const (
	segChanged  = iota // the file changed: restart from 0
	segFallback        // ranges stopped working: continue with one connection
	segStop            // return err (disk full, auth, permanent...)
)

func (e *segFatal) Error() string { return e.err.Error() }

type segRun struct {
	m         *Manager
	jr        *jobRun
	f         *os.File
	size      int64
	url, host string
	etag, lm  string
	validator string
	paths     []netPath

	mu      sync.Mutex
	parts   []*segPart // sorted by start
	conns   int        // connections allowed now
	active  int        // connections running
	since   int64      // bytes since the last checkpoint
	fatal   *segFatal
	lastErr error
	steals  int
	cancel  context.CancelFunc

	ckMu   sync.Mutex // one checkpoint at a time; guards j, hashed, h
	j      *state.Job
	hashed int64
	h      hash.Hash
}

func (r *segRun) notice(msg string) {
	r.ckMu.Lock()
	r.m.notice(r.jr, r.j, msg)
	r.ckMu.Unlock()
}

func (r *segRun) fail(fe *segFatal) {
	r.mu.Lock()
	if r.fatal == nil {
		r.fatal = fe
	}
	r.mu.Unlock()
	r.cancel()
}

// nextLocked hands out a range: an idle unfinished part, else half of the
// largest remaining range of a busy part (work stealing).
func (r *segRun) nextLocked() *segPart {
	for _, s := range r.parts {
		if !s.busy && s.pos < s.end {
			s.busy = true
			return s
		}
	}
	var victim *segPart
	var best int64
	for _, s := range r.parts {
		if s.busy {
			if rem := s.end - max(s.claim, s.pos); rem > best {
				best, victim = rem, s
			}
		}
	}
	if victim == nil || best < 2*r.m.o.MinSegment {
		return nil
	}
	mid := max(victim.claim, victim.pos) + best/2
	ns := &segPart{start: mid, end: victim.end, pos: mid, claim: mid, busy: true}
	victim.end = mid
	i := sort.Search(len(r.parts), func(i int) bool { return r.parts[i].start > mid })
	r.parts = append(r.parts, nil)
	copy(r.parts[i+1:], r.parts[i:])
	r.parts[i] = ns
	r.steals++
	return ns
}

func (r *segRun) totalPosLocked() int64 {
	var t int64
	for _, s := range r.parts {
		t += s.pos - s.start
	}
	return t
}

func (r *segRun) stateLocked() *state.SegState {
	st := &state.SegState{Size: r.size, Conns: r.conns, Parts: make([]state.SegPart, 0, len(r.parts))}
	for _, s := range r.parts {
		st.Parts = append(st.Parts, state.SegPart{Start: s.start, End: s.end, Done: s.done})
	}
	return st
}

// checkpoint makes every byte written so far durable: fsync, then the
// journal records each part's progress and the hash of the in-order
// prefix.
func (r *segRun) checkpoint() error {
	r.ckMu.Lock()
	defer r.ckMu.Unlock()
	r.mu.Lock()
	snap := make(map[*segPart]int64, len(r.parts))
	for _, s := range r.parts {
		snap[s] = s.pos
	}
	r.since = 0
	r.mu.Unlock()
	if err := r.f.Sync(); err != nil {
		return err
	}
	r.mu.Lock()
	for s, pos := range snap {
		if d := pos - s.start; d > s.done {
			s.done = d
		}
	}
	st := r.stateLocked()
	r.mu.Unlock()
	if p := st.Prefix(); p > r.hashed {
		if err := r.hashTo(context.Background(), p); err != nil {
			return err
		}
	}
	st.Hashed, st.HashState = r.hashed, hashState(r.h)
	r.j.Seg = st
	r.j.Written = st.Prefix()
	if err := r.m.commit(r.jr, r.j); err != nil {
		return err
	}
	r.mu.Lock()
	r.jr.written.Store(r.totalPosLocked())
	r.mu.Unlock()
	return nil
}

// hashTo hashes the durable bytes [hashed, to) from disk.
func (r *segRun) hashTo(ctx context.Context, to int64) error {
	buf := make([]byte, 1<<20)
	for r.hashed < to {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := min(int64(len(buf)), to-r.hashed)
		k, err := r.f.ReadAt(buf[:n], r.hashed)
		r.h.Write(buf[:k])
		r.hashed += int64(k)
		if err != nil && !(errors.Is(err, io.EOF) && int64(k) == n) {
			return fmt.Errorf("hashing the part file: %w", err)
		}
	}
	return nil
}

func (r *segRun) run(ctx context.Context) error {
	wctx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	defer cancel()
	r.mu.Lock()
	r.jr.written.Store(r.totalPosLocked())
	workers := r.conns
	r.active = workers
	r.mu.Unlock()
	r.jr.conns.Store(int32(workers))
	defer r.jr.conns.Store(0)

	stop := make(chan struct{})
	monDone := make(chan struct{})
	go r.monitor(stop, monDone)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(np netPath) {
			defer wg.Done()
			r.worker(wctx, np)
		}(r.paths[i%len(r.paths)])
	}
	wg.Wait()
	close(stop)
	<-monDone

	r.mu.Lock()
	fe, lastErr := r.fatal, r.lastErr
	complete := true
	for _, s := range r.parts {
		if s.pos < s.end {
			complete = false
		}
	}
	r.mu.Unlock()
	m, j := r.m, r.j

	if fe != nil {
		switch fe.kind {
		case segChanged:
			r.f.Truncate(0)
			j.Seg, j.Written, j.HashState = nil, 0, nil
			j.ETag, j.LastModified = "", ""
			// The restart runs with one connection: a server whose
			// replies keep disagreeing (a broken CDN edge, nodes with
			// different ETags) would otherwise restart the job in
			// segments forever, with no wait, re-downloading every time.
			j.SegOff = true
			m.commit(r.jr, j)
			msg := "file changed on server (" + fe.err.Error() + "); stopped every segment and restarting from 0 with one connection"
			m.notice(r.jr, j, msg)
			return &attemptError{kind: kindRestart, err: errors.New(msg), reset: true}
		case segFallback:
			r.checkpoint()
			segToSingle(j)
			j.SegOff = true
			m.commit(r.jr, j)
			msg := fe.err.Error() + "; continuing with one connection"
			m.notice(r.jr, j, msg)
			return &attemptError{kind: kindRestart, err: errors.New(msg)}
		default:
			r.checkpoint()
			return fe.err
		}
	}
	if err := r.checkpoint(); err != nil {
		if isDiskFull(err) {
			return &attemptError{kind: kindDisk, err: fmt.Errorf("%w: disk full while writing", policy.ErrDiskSpace)}
		}
		if ctx.Err() == nil {
			return retryErr("checkpoint: %v", err)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !complete {
		if lastErr == nil {
			lastErr = retryErr("no connection could continue")
		}
		return lastErr
	}
	m.setState(r.jr, state.StateVerifying, "")
	if err := r.hashTo(ctx, r.size); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return retryErr("%v", err)
	}
	return m.finish(r.jr, j, &partFile{f: r.f, h: r.h, written: r.size, checkpoint: r.size})
}

// monitor reports progress and speed once a second and applies the
// low-speed rule to the whole job.
func (r *segRun) monitor(stop, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	speedT, speedB := time.Now(), r.jr.written.Load()
	winStart, winB := speedT, speedB
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			w := r.jr.written.Load()
			m := r.m
			m.mu.Lock()
			r.jr.speed = float64(w-speedB) / now.Sub(speedT).Seconds()
			v := m.viewLocked(r.jr)
			m.mu.Unlock()
			m.emit(Event{Type: EvProgress, Job: v})
			speedT, speedB = now, w
			if m.o.LowSpeedBytes > 0 {
				if el := now.Sub(winStart); el >= m.o.LowSpeedWindow {
					if float64(w-winB)/el.Seconds() < float64(m.o.LowSpeedBytes) {
						r.fail(&segFatal{kind: segStop, err: retryErr("speed below %s/s for %s; reconnecting", policy.HumanBytes(m.o.LowSpeedBytes), m.o.LowSpeedWindow)})
					}
					winStart, winB = now, w
				}
			}
		}
	}
}

// worker downloads ranges until none is left, the job stops, or its
// connection keeps failing.
func (r *segRun) worker(ctx context.Context, np netPath) {
	left := false
	defer func() {
		r.mu.Lock()
		if !left {
			r.active--
		}
		a := r.active
		r.mu.Unlock()
		r.jr.conns.Store(int32(a))
	}()
	fails := 0
	for ctx.Err() == nil {
		r.mu.Lock()
		if r.active > r.conns { // the server asked for fewer connections
			r.active--
			left = true
			a := r.active
			r.mu.Unlock()
			r.jr.conns.Store(int32(a))
			return
		}
		s := r.nextLocked()
		r.mu.Unlock()
		if s == nil {
			return
		}
		progressed, err := r.fetch(ctx, s, np)
		r.mu.Lock()
		s.busy = false
		s.claim = s.pos
		r.mu.Unlock()
		if err == nil {
			fails = 0
			continue
		}
		if ctx.Err() != nil {
			return
		}
		var fe *segFatal
		if errors.As(err, &fe) {
			r.fail(fe)
			return
		}
		r.mu.Lock()
		r.lastErr = err
		r.mu.Unlock()
		if progressed {
			fails = 0
			continue
		}
		fails++
		wait := r.m.o.Backoff[min(fails-1, len(r.m.o.Backoff)-1)]
		if ae, ok := err.(*attemptError); ok && ae.busy {
			r.mu.Lock()
			reduced := r.conns > 1
			if reduced {
				r.conns--
			}
			conns := r.conns
			r.mu.Unlock()
			if reduced {
				r.notice(fmt.Sprintf("server is busy (%v); using %d connection(s) for this download", ae, conns))
				continue // the loop top lets one connection go
			}
			if ae.wait > 0 {
				wait = min(ae.wait, r.m.o.RetryAfterCap)
			}
		}
		if fails >= segMaxFails {
			if np.name != "" {
				r.notice(fmt.Sprintf("network adapter %s failed %d times (%v); its ranges move to the other connections", np.name, fails, err))
			}
			return
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return
		}
	}
}

// fetch downloads the rest of one range with one request.
func (r *segRun) fetch(ctx context.Context, s *segPart, np netPath) (progressed bool, err error) {
	r.mu.Lock()
	from, to := s.pos, s.end
	r.mu.Unlock()
	if from >= to {
		return false, nil
	}
	// One request asks for at most MaxRequest bytes: the host slot goes
	// back after it, and the worker queues again behind other jobs.
	reqEnd := min(to, from+r.m.o.MaxRequest)
	release, err := r.m.hostSlot(ctx, r.jr, r.host)
	if err != nil {
		return false, err
	}
	defer release()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := newReq(sctx, http.MethodGet, r.url, r.m.o.UserAgent)
	if err != nil {
		return false, &segFatal{kind: segStop, err: permErr("%v", err)}
	}
	req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-"+strconv.FormatInt(reqEnd-1, 10))
	req.Header.Set("If-Range", r.validator)
	resp, err := np.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if ae := classify(err); ae.kind == kindPermanent {
			return false, &segFatal{kind: segStop, err: ae}
		}
		return false, classify(err)
	}
	defer resp.Body.Close()
	if err := r.check(resp, from); err != nil {
		return false, err
	}

	var stalled bool
	var smu sync.Mutex
	stall := r.m.o.StallTimeout
	timer := time.AfterFunc(stall, func() {
		smu.Lock()
		stalled = true
		smu.Unlock()
		cancel()
	})
	defer timer.Stop()

	buf := make([]byte, 128<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			timer.Reset(stall)
			if err := r.m.limiter.wait(sctx, n); err != nil {
				rerr = err
				n = 0
			}
		}
		if n > 0 {
			r.mu.Lock()
			k := min(int64(n), min(s.end, reqEnd)-s.pos)
			off := s.pos
			if k > 0 {
				s.claim = off + k
			}
			r.mu.Unlock()
			if k <= 0 {
				return progressed, nil // another connection took over the rest
			}
			if _, werr := r.f.WriteAt(buf[:k], off); werr != nil {
				if isDiskFull(werr) {
					return progressed, &segFatal{kind: segStop, err: &attemptError{kind: kindDisk, err: fmt.Errorf("%w: disk full while writing", policy.ErrDiskSpace)}}
				}
				return progressed, &segFatal{kind: segStop, err: retryErr("write: %v", werr)}
			}
			r.mu.Lock()
			s.pos += k
			r.since += k
			ck := r.since >= r.m.o.ChunkSize
			if ck {
				r.since = 0
			}
			finished := s.pos >= min(s.end, reqEnd)
			r.mu.Unlock()
			r.jr.written.Add(k)
			progressed = true
			if ck {
				if err := r.checkpoint(); err != nil {
					if isDiskFull(err) {
						return progressed, &segFatal{kind: segStop, err: &attemptError{kind: kindDisk, err: fmt.Errorf("%w: disk full while writing", policy.ErrDiskSpace)}}
					}
					return progressed, &segFatal{kind: segStop, err: retryErr("checkpoint: %v", err)}
				}
			}
			if finished || k < int64(n) {
				return progressed, nil
			}
		}
		if rerr == io.EOF {
			r.mu.Lock()
			short := s.pos < min(s.end, reqEnd)
			r.mu.Unlock()
			if short {
				return progressed, retryErr("connection closed early")
			}
			return progressed, nil
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return progressed, ctx.Err()
			}
			smu.Lock()
			st := stalled
			smu.Unlock()
			if st {
				return progressed, retryErr("no data for %s; reconnecting", stall)
			}
			return progressed, retryErr("connection lost: %v", rerr)
		}
	}
}

// check validates one segment reply against the version being
// downloaded.
func (r *segRun) check(resp *http.Response, from int64) error {
	h := resp.Header
	etag, lm := h.Get("ETag"), h.Get("Last-Modified")
	changed := (r.etag != "" && etag != "" && etag != r.etag) || (r.etag == "" && r.lm != "" && lm != "" && lm != r.lm)
	switch code := resp.StatusCode; {
	case code == http.StatusPartialContent:
		if changed {
			return &segFatal{kind: segChanged, err: errors.New("new ETag or Last-Modified")}
		}
		if strings.HasPrefix(h.Get("Content-Type"), "multipart/byteranges") {
			return &segFatal{kind: segFallback, err: errors.New("server sent a multipart range reply")}
		}
		if enc := h.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
			return &segFatal{kind: segFallback, err: errors.New("server compresses range replies")}
		}
		cr, err := parseContentRange(h.Get("Content-Range"))
		if err != nil || cr.Unsat || cr.Start != from {
			return &segFatal{kind: segFallback, err: fmt.Errorf("server sent a wrong Content-Range (%q for a range from %d)", h.Get("Content-Range"), from)}
		}
		if cr.Total != r.size {
			return &segFatal{kind: segChanged, err: fmt.Errorf("new size %d", cr.Total)}
		}
		return nil
	case code == http.StatusOK:
		if isPage(resp, r.j.Name) {
			// Not a changed file: stop and keep the parts.
			return &segFatal{kind: segStop, err: pageErr(resp)}
		}
		// A 200 to an If-Range request: the validator no longer matches
		// (the file changed), or the server stopped answering ranges.
		if changed || (etag == "" && lm == "") || (resp.ContentLength >= 0 && resp.ContentLength != r.size) {
			return &segFatal{kind: segChanged, err: errors.New("server sent the whole file instead of a range")}
		}
		return &segFatal{kind: segFallback, err: errors.New("server stopped answering range requests")}
	case code == http.StatusRequestedRangeNotSatisfiable:
		return &segFatal{kind: segChanged, err: errors.New("server says the range is invalid")}
	}
	r.mu.Lock()
	have := r.totalPosLocked()
	r.mu.Unlock()
	err := statusErr(r.j.ID, resp.StatusCode, h, have)
	if err == nil {
		err = permErr("server answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	ae := err.(*attemptError)
	if ae.kind == kindRetry && !ae.auth {
		return ae // busy or server error: this connection retries
	}
	return &segFatal{kind: segStop, err: ae}
}
