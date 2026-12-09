package places

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// Tuning. Small numbers on purpose: see docs/tasks/02-smart-destinations.
const (
	// HalfLife: a choice counts half as much after this long.
	HalfLife = 30 * 24 * time.Hour
	// MaxAge: a choice not repeated for this long is ignored and pruned.
	MaxAge = 60 * 24 * time.Hour
	// MaxSuggestions is the most the picker shows.
	MaxSuggestions = 5
	// maxChoices bounds places.json; the oldest entries go first.
	maxChoices = 2000
	// maxFileSize: a bigger places.json is not ours (2000 choices are well
	// under 1 MB) and is treated as corrupt instead of being read.
	maxFileSize = 4 << 20
)

// Weights per matching key. A more specific match counts more.
const (
	wPathKey      = 4
	wSiteCategory = 3
	wSite         = 2
	wCategory     = 1
)

// FileName is the store's name inside the state folder.
const FileName = "places.json"

// choice is one (keys -> folder) pair. Repeating the same choice
// reinforces it: Weight is decayed to Last, then 1 is added.
type choice struct {
	Site     string    `json:"site,omitempty"`
	PathKey  string    `json:"path_key,omitempty"`
	Category string    `json:"category,omitempty"`
	Folder   string    `json:"folder"`
	Weight   float64   `json:"weight"`
	Last     time.Time `json:"last"`
}

type fileData struct {
	Version int      `json:"version"`
	Choices []choice `json:"choices"`
	Parents []string `json:"parents,omitempty"`
}

// Store keeps the learned choices and the marked parent folders in one
// JSON file, written atomically. A missing or corrupt file is treated as
// empty (rdl starts learning again instead of failing).
type Store struct {
	path string
	// Now is the clock (tests inject one). Nil means time.Now.
	Now func() time.Time
	mu  sync.Mutex
}

// Open returns the store kept at path (normally <state>/places.json).
// Nothing is read until it is used.
func Open(path string) *Store { return &Store{path: path} }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) load() fileData {
	var d fileData
	f, err := os.Open(s.path)
	if err != nil {
		return d
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil || len(b) > maxFileSize {
		return d
	}
	if json.Unmarshal(b, &d) != nil {
		return fileData{}
	}
	return d
}

func (s *Store) save(d fileData) error {
	d.Version = 1
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return state.WriteFileAtomic(s.path, b, 0o600)
}

// decay returns w, recorded at from, as it counts at to.
func decay(w float64, from, to time.Time) float64 {
	age := to.Sub(from)
	if age <= 0 {
		return w
	}
	return w * math.Exp2(-float64(age)/float64(HalfLife))
}

func samePath(a, b string) bool { return policy.IsWithin(a, b) && policy.IsWithin(b, a) }

// prune drops choices older than MaxAge and keeps at most maxChoices.
func prune(d *fileData, now time.Time) {
	kept := d.Choices[:0]
	for _, c := range d.Choices {
		if now.Sub(c.Last) <= MaxAge && filepath.IsAbs(c.Folder) {
			kept = append(kept, c)
		}
	}
	d.Choices = kept
	if len(d.Choices) > maxChoices {
		sort.SliceStable(d.Choices, func(i, j int) bool { return d.Choices[i].Last.After(d.Choices[j].Last) })
		d.Choices = d.Choices[:maxChoices]
	}
}

// Record remembers that a download with features f was saved in folder
// (a real, already checked path). Call it only for folders the user
// chose; the default folder used without asking is not a choice.
func (s *Store) Record(f Features, folder string) error {
	return s.Correct(f, "", folder)
}

// Correct records a move: the file with features f belonged in folder,
// not in from. The choice that sent it to from (same keys) is forgotten,
// so the correction wins right away. from may be empty.
func (s *Store) Correct(f Features, from, folder string) error {
	if f.Site == "" && f.Category == "" {
		return nil
	}
	if !filepath.IsAbs(folder) {
		return errors.New("places: folder must be an absolute path")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	d := s.load()
	prune(&d, now)
	if from != "" && !samePath(from, folder) {
		kept := d.Choices[:0]
		for _, c := range d.Choices {
			if !(c.Site == f.Site && c.PathKey == f.PathKey && c.Category == f.Category && samePath(c.Folder, from)) {
				kept = append(kept, c)
			}
		}
		d.Choices = kept
	}
	found := false
	for i := range d.Choices {
		c := &d.Choices[i]
		if c.Site == f.Site && c.PathKey == f.PathKey && c.Category == f.Category && samePath(c.Folder, folder) {
			c.Weight = decay(c.Weight, c.Last, now) + 1
			c.Last = now
			found = true
			break
		}
	}
	if !found {
		d.Choices = append(d.Choices, choice{Site: f.Site, PathKey: f.PathKey, Category: f.Category, Folder: folder, Weight: 1, Last: now})
	}
	prune(&d, now)
	return s.save(d)
}

// Parents returns the folders marked as parents.
func (s *Store) Parents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.load().Parents...)
}

// AddParent marks folder (a real, checked path) as a parent. It reports
// false if it was already marked.
func (s *Store) AddParent(folder string) (bool, error) {
	if !filepath.IsAbs(folder) {
		return false, errors.New("places: folder must be an absolute path")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.load()
	for _, p := range d.Parents {
		if samePath(p, folder) {
			return false, nil
		}
	}
	d.Parents = append(d.Parents, folder)
	prune(&d, s.now())
	return true, s.save(d)
}

// RemoveParent unmarks folder. It reports false if it was not marked.
func (s *Store) RemoveParent(folder string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.load()
	for i, p := range d.Parents {
		if samePath(p, folder) {
			d.Parents = append(d.Parents[:i], d.Parents[i+1:]...)
			prune(&d, s.now())
			return true, s.save(d)
		}
	}
	return false, nil
}

// Suggestion is one place offered to the user.
type Suggestion struct {
	Path     string  `json:"path"`
	Label    string  `json:"label"`
	Reason   string  `json:"reason"`
	IsParent bool    `json:"is_parent,omitempty"`
	Score    float64 `json:"score"`
}

type cand struct {
	path      string
	score     float64
	best      float64 // largest single contribution, decides the reason
	reason    string
	last      time.Time
	lastChild string // for parents: base name of the newest child chosen
	childAt   time.Time
	order     int // ties: default, parents, save folders, learned
	parent    bool
}

func (c *cand) add(score float64, reason string, last time.Time) {
	c.score += score
	if score > c.best || c.reason == "" {
		c.best, c.reason = score, reason
	}
	if last.After(c.last) {
		c.last = last
	}
}

// matches returns the contribution of one choice to a download with
// features f, and the reason of its strongest key.
func matches(c choice, f Features) (float64, string) {
	var total, best float64
	reason := ""
	try := func(ok bool, w float64, why string) {
		if !ok {
			return
		}
		total += w
		if w > best {
			best, reason = w, why
		}
	}
	try(f.PathKey != "" && c.PathKey == f.PathKey, wPathKey, "last time for "+f.PathKey)
	try(f.Site != "" && c.Site == f.Site && c.Category == f.Category, wSiteCategory, "you saved "+plural(f.Category)+" from "+f.Site+" here")
	try(f.Site != "" && c.Site == f.Site, wSite, "you saved files from "+f.Site+" here")
	try(f.Category != "" && f.Category != CatOther && c.Category == f.Category, wCategory, "you use this for "+plural(f.Category))
	return total, reason
}

// Suggest ranks places for a download with features f: folders chosen
// before, the save folders (roots and pinned favorites), the marked
// parents and the default folder. Every folder is re-checked with the
// path policy; gone or no longer allowed folders are skipped. Folders
// inside a marked parent collapse into one entry for the parent.
func (s *Store) Suggest(p *policy.PathPolicy, f Features) []Suggestion {
	s.mu.Lock()
	d := s.load()
	s.mu.Unlock()
	now := s.now()

	// Folders from the file are only touched (resolved, stat'ed) when they
	// lie inside a save folder on paper: a hostile places.json can't make
	// rdl look at other paths (on Windows, a \\server\share path would
	// otherwise reach the network just to be refused).
	var roots []string
	for _, sf := range p.SaveFolders() {
		roots = append(roots, sf.Path)
	}
	if def := p.DefaultRoot(); def != "" {
		roots = append(roots, filepath.Clean(def))
	}
	inRoots := func(folder string) bool {
		for _, r := range roots {
			if policy.IsWithin(r, folder) {
				return true
			}
		}
		return false
	}
	resolved := map[string]string{}
	resolve := func(folder string) (string, bool) {
		if !filepath.IsAbs(folder) {
			return "", false
		}
		folder = filepath.Clean(folder)
		if !inRoots(folder) {
			return "", false
		}
		if r, ok := resolved[folder]; ok {
			return r, r != ""
		}
		r, err := p.ResolveDir(folder)
		if err != nil {
			r = ""
		}
		resolved[folder] = r
		return r, r != ""
	}
	cands := map[string]*cand{}
	var keys []string
	get := func(real string, order int) *cand {
		for _, k := range keys {
			if samePath(k, real) {
				return cands[k]
			}
		}
		c := &cand{path: real, order: order}
		cands[real] = c
		keys = append(keys, real)
		return c
	}

	for _, ch := range d.Choices {
		if now.Sub(ch.Last) > MaxAge {
			continue
		}
		w := decay(ch.Weight, ch.Last, now)
		score, why := matches(ch, f)
		if score == 0 {
			continue
		}
		real, ok := resolve(ch.Folder)
		if !ok {
			continue
		}
		get(real, 3).add(score*w, why, ch.Last)
	}

	// Places offered even without history.
	if def, ok := resolve(p.DefaultRoot()); ok {
		c := get(def, 0)
		c.add(0.02, "your default folder", time.Time{})
		c.order = 0
	}
	var parents []string
	for _, pp := range d.Parents {
		if real, ok := resolve(pp); ok {
			parents = append(parents, real)
			get(real, 1).add(0.01, "parent folder: pick a subfolder inside", time.Time{})
		}
	}
	for _, sf := range p.SaveFolders() {
		why := "one of your save folders"
		if sf.Source != "root" {
			why = "pinned in your file manager"
		}
		if real, ok := resolve(sf.Path); ok {
			c := get(real, 2)
			c.add(0, why, time.Time{})
		}
	}

	// Collapse folders inside a marked parent into the parent entry.
	out := map[string]*cand{}
	var order []string
	for _, k := range keys {
		c := cands[k]
		target := ""
		for _, pp := range parents {
			if policy.IsWithin(pp, c.path) && len(pp) > len(target) {
				target = pp
			}
		}
		if target == "" {
			out[k] = c
			order = append(order, k)
			continue
		}
		pc, ok := out[target]
		if !ok {
			pc = &cand{path: target, order: 1, parent: true}
			out[target] = pc
			order = append(order, target)
		}
		pc.parent = true
		if c.order < pc.order {
			pc.order = c.order
		}
		pc.add(c.score, c.reason, c.last)
		if !samePath(c.path, target) && c.last.After(pc.childAt) {
			pc.childAt, pc.lastChild = c.last, filepath.Base(c.path)
		}
	}

	list := make([]*cand, 0, len(order))
	for _, k := range order {
		list = append(list, out[k])
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if !a.last.Equal(b.last) {
			return a.last.After(b.last)
		}
		return a.order < b.order
	})
	if len(list) > MaxSuggestions {
		list = list[:MaxSuggestions]
	}
	res := make([]Suggestion, 0, len(list))
	for _, c := range list {
		sg := Suggestion{Path: c.path, Label: label(p, c.path), Reason: c.reason, IsParent: c.parent, Score: math.Round(c.score*100) / 100}
		if c.parent {
			sg.Label += " ▸"
			if c.lastChild != "" {
				sg.Label += " (last: " + c.lastChild + ")"
			}
		}
		res = append(res, sg)
	}
	return res
}

// label names a folder for people: the save folder's label, or the path
// below it ("Games/Cyberpunk 2077/Mods" inside the default folder,
// "Work/Reports" inside a save folder labelled Work).
func label(p *policy.PathPolicy, folder string) string {
	sfs := p.SaveFolders()
	best := -1
	for i, sf := range sfs {
		if policy.IsWithin(sf.Path, folder) && (best < 0 || len(sf.Path) > len(sfs[best].Path)) {
			best = i
		}
	}
	if best < 0 {
		return filepath.Base(folder)
	}
	sf := sfs[best]
	rel, err := filepath.Rel(sf.Path, folder)
	if err != nil || rel == "." {
		return sf.Label
	}
	if best == 0 {
		return rel
	}
	return filepath.Join(sf.Label, rel)
}

// Children lists the subfolders of parent (checked by the path policy),
// newest first by modification time. Names only.
func Children(p *policy.PathPolicy, parent string) ([]string, error) {
	real, err := p.ResolveDir(parent)
	if err != nil {
		return nil, err
	}
	ents, err := p.List(real, false)
	if err != nil {
		return nil, err
	}
	type kid struct {
		name string
		mod  time.Time
	}
	var kids []kid
	for _, e := range ents {
		if !e.IsDir {
			continue
		}
		var mod time.Time
		if st, err := os.Stat(filepath.Join(real, e.Name)); err == nil {
			mod = st.ModTime()
		}
		kids = append(kids, kid{e.Name, mod})
	}
	sort.SliceStable(kids, func(i, j int) bool {
		if !kids[i].mod.Equal(kids[j].mod) {
			return kids[i].mod.After(kids[j].mod)
		}
		return kids[i].name < kids[j].name
	})
	names := make([]string, len(kids))
	for i, k := range kids {
		names[i] = k.name
	}
	return names, nil
}
