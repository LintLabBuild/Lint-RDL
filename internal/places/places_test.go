package places

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/policy"
)

type fixture struct {
	t     *testing.T
	root  string
	paths *policy.PathPolicy
	store *Store
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	root, err := policy.RealPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, paths: &policy.PathPolicy{Roots: []string{root}},
		now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	f.store = Open(filepath.Join(t.TempDir(), FileName))
	f.store.Now = func() time.Time { return f.now }
	return f
}

// dir creates a folder below the save folder and returns its real path.
func (f *fixture) dir(rel string) string {
	f.t.Helper()
	p := filepath.Join(f.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(p, 0o755); err != nil {
		f.t.Fatal(err)
	}
	r, err := policy.RealPath(p)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) choose(url, name, folder string) {
	f.t.Helper()
	feat, ok := FeaturesOf(url, name, "")
	if !ok {
		f.t.Fatalf("no features for %s", url)
	}
	if err := f.store.Record(feat, folder); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) suggest(url, name string) []Suggestion {
	f.t.Helper()
	feat, ok := FeaturesOf(url, name, "")
	if !ok {
		f.t.Fatalf("no features for %s", url)
	}
	return f.store.Suggest(f.paths, feat)
}

func has(sg []Suggestion, path string) bool {
	for _, s := range sg {
		if s.Path == path {
			return true
		}
	}
	return false
}

func TestFeatures(t *testing.T) {
	cases := []struct {
		url, name, kind string
		want            Features
	}{
		{"https://www.nexusmods.com/skyrimspecialedition/mods/266?tab=files", "SkyUI.7z", "", Features{"nexusmods.com", "nexusmods.com/skyrimspecialedition", CatArchive}},
		{"https://huggingface.co/Comfy-Org/flux/resolve/main/flux.safetensors", "", "", Features{"huggingface.co", "huggingface.co/Comfy-Org", CatModel}},
		{"https://WWW.Example.COM:8443/file.GGUF", "", "", Features{"example.com", "", CatModel}},
		{"https://i.pinimg.com/originals/ab/cd/x.png", "", "", Features{"i.pinimg.com", "i.pinimg.com/originals", CatImage}},
		{"https://drive.google.com/uc?id=123", "notes.pdf", "", Features{"drive.google.com", "", CatDocument}},
		{"https://example.org/download", "", "executable", Features{"example.org", "", CatProgram}},
		{"https://example.org/a/b/data.bin", "", "", Features{"example.org", "example.org/a", CatOther}},
		{"http://example.org/x/model.pth", "", "", Features{"example.org", "example.org/x", CatModel}},
	}
	for _, c := range cases {
		got, ok := FeaturesOf(c.url, c.name, c.kind)
		if !ok || got != c.want {
			t.Errorf("FeaturesOf(%q, %q) = %+v, want %+v", c.url, c.name, got, c.want)
		}
	}
	for _, bad := range []string{"", "ftp://example.com/x", "not a url", "file:///etc/passwd"} {
		if _, ok := FeaturesOf(bad, "", ""); ok {
			t.Errorf("FeaturesOf(%q) accepted", bad)
		}
	}
}

// The acceptance table from docs/HANDOFF.md, step 2.
func TestAcceptanceCyberpunk(t *testing.T) {
	f := newFixture(t)
	cp := f.dir("Games/Cyberpunk 2077/Mods")
	f.dir("Wallpapers")
	f.choose("https://www.nexusmods.com/cyberpunk2077/mods/107?tab=files", "CET.zip", cp)
	sg := f.suggest("https://www.nexusmods.com/cyberpunk2077/mods/3858?tab=files", "Redscript.zip")
	if len(sg) == 0 || sg[0].Path != cp {
		t.Fatalf("first suggestion %+v, want %s", sg, cp)
	}
	if sg[0].Reason != "last time for nexusmods.com/cyberpunk2077" {
		t.Fatalf("reason %q", sg[0].Reason)
	}
	if want := filepath.Join("Games", "Cyberpunk 2077", "Mods"); sg[0].Label != want {
		t.Fatalf("label %q, want %q", sg[0].Label, want)
	}
}

func TestAcceptanceUnseenGameSameSite(t *testing.T) {
	f := newFixture(t)
	cp := f.dir("Games/Cyberpunk 2077/Mods")
	w3 := f.dir("Games/Witcher 3/Mods")
	thumbs := f.dir("YouTube/Thumbnails")
	f.choose("https://www.nexusmods.com/cyberpunk2077/mods/107", "CET.zip", cp)
	f.choose("https://www.nexusmods.com/witcher3/mods/1", "w3.zip", w3)
	f.choose("https://www.pinterest.com/pin/1/a.png", "a.png", thumbs)

	sg := f.suggest("https://www.nexusmods.com/skyrimspecialedition/mods/266", "SkyUI.7z")
	if len(sg) < 2 || !has(sg[:2], cp) || !has(sg[:2], w3) {
		t.Fatalf("the nexusmods.com folders should come first: %+v", sg)
	}
	if !strings.Contains(sg[0].Reason, "nexusmods.com") {
		t.Fatalf("reason %q", sg[0].Reason)
	}

	// With Games marked as a parent, both collapse into "Games ▸".
	games := f.dir("Games")
	if _, err := f.store.AddParent(games); err != nil {
		t.Fatal(err)
	}
	sg = f.suggest("https://www.nexusmods.com/skyrimspecialedition/mods/266", "SkyUI.7z")
	if sg[0].Path != games || !sg[0].IsParent || !strings.HasPrefix(sg[0].Label, "Games ▸") {
		t.Fatalf("want Games ▸ first, got %+v", sg)
	}
	if has(sg, cp) || has(sg, w3) {
		t.Fatalf("children of a parent listed on their own: %+v", sg)
	}
}

func TestAcceptanceCollegePDF(t *testing.T) {
	f := newFixture(t)
	dbms := f.dir("College/Sem 5/DBMS")
	college := f.dir("College")
	if _, err := f.store.AddParent(college); err != nil {
		t.Fatal(err)
	}
	f.choose("https://drive.google.com/uc?id=abc&export=download", "DBMS_unit3.pdf", dbms)
	f.now = f.now.Add(48 * time.Hour)
	sg := f.suggest("https://drive.google.com/uc?id=def&export=download", "DBMS_unit4.pdf")
	if len(sg) == 0 || sg[0].Path != college || !sg[0].IsParent || sg[0].Label != "College ▸ (last: DBMS)" {
		t.Fatalf("want \"College ▸ (last: DBMS)\" first, got %+v", sg)
	}
	if sg[0].Reason != "you saved documents from drive.google.com here" {
		t.Fatalf("reason %q", sg[0].Reason)
	}
}

func TestAcceptancePinterestPNG(t *testing.T) {
	f := newFixture(t)
	thumbs := f.dir("YouTube/Thumbnails")
	f.dir("Wallpapers")
	f.choose("https://www.pinterest.com/pin/123456/", "thumbnail_final.png", thumbs)
	sg := f.suggest("https://www.pinterest.com/pin/987654/", "another.png")
	if len(sg) == 0 || sg[0].Path != thumbs {
		t.Fatalf("first suggestion %+v, want %s", sg, thumbs)
	}
	// A PNG from another site still finds the image folder (category key).
	sg = f.suggest("https://example.com/img/x.png", "")
	if len(sg) == 0 || sg[0].Path != thumbs || sg[0].Reason != "you use this for images" {
		t.Fatalf("category match: %+v", sg)
	}
}

func TestAcceptanceProjectsParent(t *testing.T) {
	f := newFixture(t)
	projects := f.dir("Projects")
	a, b, c := f.dir("Projects/Alpha"), f.dir("Projects/Lint-RDL"), f.dir("Projects/Gamma")
	base := time.Now().Add(-time.Hour)
	os.Chtimes(a, base, base)
	os.Chtimes(c, base.Add(10*time.Minute), base.Add(10*time.Minute))
	os.Chtimes(b, base.Add(20*time.Minute), base.Add(20*time.Minute))
	if _, err := f.store.AddParent(projects); err != nil {
		t.Fatal(err)
	}
	for i, d := range []string{a, c, b} {
		f.now = f.now.Add(time.Duration(i+1) * time.Hour)
		f.choose("https://github.com/owner/repo/archive/main.zip", "main.zip", d)
	}
	sg := f.suggest("https://github.com/other/thing/archive/v1.zip", "v1.zip")
	n := 0
	for _, s := range sg {
		if policy.IsWithin(projects, s.Path) {
			n++
		}
	}
	if n != 1 || sg[0].Path != projects || sg[0].Label != "Projects ▸ (last: Lint-RDL)" {
		t.Fatalf("want one \"Projects ▸ (last: Lint-RDL)\" entry first, got %+v", sg)
	}
	kids, err := Children(f.paths, projects)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(kids, ",") != "Lint-RDL,Gamma,Alpha" {
		t.Fatalf("children not newest first: %v", kids)
	}
}

func TestChildrenUsesPathPolicy(t *testing.T) {
	f := newFixture(t)
	p := f.dir("P")
	f.dir("P/.hidden")
	f.dir("P/.rdl")
	f.dir("P/ok")
	os.WriteFile(filepath.Join(p, "file.txt"), []byte("x"), 0o644)
	kids, err := Children(f.paths, p)
	if err != nil || strings.Join(kids, ",") != "ok" {
		t.Fatalf("children %v %v", kids, err)
	}
	if _, err := Children(f.paths, t.TempDir()); err == nil {
		t.Fatal("listed a folder outside the save folders")
	}
}

func TestAtMostFive(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 8; i++ {
		f.choose("https://files.example.com/pack/x.zip", "x.zip", f.dir("Box"+string(rune('A'+i))))
	}
	if sg := f.suggest("https://files.example.com/pack/y.zip", "y.zip"); len(sg) != MaxSuggestions {
		t.Fatalf("got %d suggestions, want %d", len(sg), MaxSuggestions)
	}
}

func TestDecayAndPruning(t *testing.T) {
	f := newFixture(t)
	old, recent, kept := f.dir("Old"), f.dir("Recent"), f.dir("Kept")
	t0 := f.now
	url := "https://example.com/files/a.zip"
	f.choose(url, "a.zip", old)
	f.choose(url, "a.zip", old) // picked twice
	f.choose(url, "a.zip", kept)

	f.now = t0.Add(50 * 24 * time.Hour)
	f.choose(url, "a.zip", kept) // reinforced before it faded
	f.now = t0.Add(55 * 24 * time.Hour)
	f.choose(url, "a.zip", recent)

	// Old was picked twice, but 56 days ago: decay puts the recent pick first.
	f.now = t0.Add(56 * 24 * time.Hour)
	sg := f.suggest(url, "a.zip")
	if sg[0].Path == old || !has(sg, old) {
		t.Fatalf("decay: %+v", sg)
	}

	// After 60 days without being picked again, Old is ignored...
	f.now = t0.Add(61 * 24 * time.Hour)
	sg = f.suggest(url, "a.zip")
	if has(sg, old) {
		t.Fatalf("stale choice still suggested: %+v", sg)
	}
	if !has(sg, kept) || !has(sg, recent) {
		t.Fatalf("reinforced choices lost: %+v", sg)
	}
	// ...and pruned from places.json on the next write.
	f.choose("https://other.example/x/y.png", "y.png", recent)
	b, _ := os.ReadFile(f.store.path)
	if strings.Contains(string(b), `Old"`) || !strings.Contains(string(b), "Kept") {
		t.Fatalf("pruning: %s", b)
	}
}

func TestDeletedFolderSkipped(t *testing.T) {
	f := newFixture(t)
	gone := f.dir("Gone")
	f.choose("https://example.com/files/a.zip", "a.zip", gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	sg := f.suggest("https://example.com/files/b.zip", "b.zip")
	if has(sg, gone) {
		t.Fatalf("deleted folder suggested: %+v", sg)
	}
	if len(sg) == 0 || sg[0].Path != f.root || sg[0].Reason != "your default folder" {
		t.Fatalf("default folder missing: %+v", sg)
	}
}

func TestCorruptFileTolerated(t *testing.T) {
	f := newFixture(t)
	os.WriteFile(f.store.path, []byte("{not json"), 0o600)
	sg := f.suggest("https://example.com/x/y.zip", "y.zip")
	if len(sg) != 1 || sg[0].Path != f.root {
		t.Fatalf("corrupt file: %+v", sg)
	}
	d := f.dir("D")
	f.choose("https://example.com/x/y.zip", "y.zip", d)
	b, _ := os.ReadFile(f.store.path)
	var fd fileData
	if err := json.Unmarshal(b, &fd); err != nil || len(fd.Choices) != 1 {
		t.Fatalf("not rewritten as valid JSON: %s (%v)", b, err)
	}
	if st, err := os.Stat(f.store.path); err == nil && st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("places.json mode %v, want 0600", st.Mode().Perm())
	}
}

func TestNeverSuggestsOutsideSaveFolders(t *testing.T) {
	f := newFixture(t)
	outside, _ := policy.RealPath(t.TempDir())
	hidden := f.dir(".secret")
	f.choose("https://example.com/files/a.zip", "a.zip", outside)
	f.choose("https://example.com/files/a.zip", "a.zip", hidden)
	f.store.AddParent(outside)
	sg := f.suggest("https://example.com/files/b.zip", "b.zip")
	for _, s := range sg {
		if !policy.IsWithin(f.root, s.Path) || strings.Contains(s.Path, ".secret") {
			t.Fatalf("suggested a folder the path policy forbids: %+v", s)
		}
	}
	// A folder that was fine when chosen but is denied later is skipped too.
	ok := f.dir("Fine")
	f.choose("https://example.com/files/a.zip", "a.zip", ok)
	f.paths = &policy.PathPolicy{Roots: []string{f.root}, Deny: []string{ok}}
	if sg := f.suggest("https://example.com/files/b.zip", "b.zip"); has(sg, ok) {
		t.Fatalf("denied folder suggested: %+v", sg)
	}
}

func TestParentsAddRemove(t *testing.T) {
	f := newFixture(t)
	p := f.dir("Projects")
	if added, err := f.store.AddParent(p); !added || err != nil {
		t.Fatal(added, err)
	}
	if added, _ := f.store.AddParent(p); added {
		t.Fatal("added twice")
	}
	if ps := f.store.Parents(); len(ps) != 1 || ps[0] != p {
		t.Fatalf("parents %v", ps)
	}
	if removed, _ := f.store.RemoveParent(p); !removed {
		t.Fatal("not removed")
	}
	if removed, _ := f.store.RemoveParent(p); removed {
		t.Fatal("removed twice")
	}
	if _, err := f.store.AddParent("relative/path"); err == nil {
		t.Fatal("relative parent accepted")
	}
}

func TestCorrectionReplacesChoice(t *testing.T) {
	f := newFixture(t)
	wrong, right, other := f.dir("Wrong"), f.dir("Right"), f.dir("Other")
	url := "https://example.com/files/a.zip"
	f.choose(url, "a.zip", wrong)
	f.choose(url, "a.zip", wrong)
	f.choose("https://example.com/files/b.png", "b.png", other)
	feat, _ := FeaturesOf(url, "a.zip", "")
	if err := f.store.Correct(feat, wrong, right); err != nil {
		t.Fatal(err)
	}
	sg := f.suggest(url, "a.zip")
	if sg[0].Path != right || has(sg, wrong) {
		t.Fatalf("correction: %+v", sg)
	}
	if !has(sg, other) {
		t.Fatalf("unrelated choice lost: %+v", sg)
	}
}

// A hostile or damaged places.json can't point outside the save folders
// (".." included) and an oversized one is not read at all.
func TestHostileFile(t *testing.T) {
	f := newFixture(t)
	ok := f.dir("ok")
	outside, _ := policy.RealPath(t.TempDir())
	now := f.now.Format(time.RFC3339)
	entry := func(folder string) string {
		b, _ := json.Marshal(folder)
		return `{"site":"example.com","category":"archive","folder":` + string(b) + `,"weight":50,"last":"` + now + `"}`
	}
	sneaky := f.root + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(outside)
	outsideJSON, _ := json.Marshal(outside)
	body := `{"version":1,"choices":[` + entry(outside) + `,` + entry(sneaky) + `,` + entry(f.root+"/ok/../../x") + `,` +
		entry("relative/dir") + `,` + entry(ok) + `],"parents":[` + string(outsideJSON) + `]}`
	if err := os.WriteFile(f.store.path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sg := f.suggest("https://example.com/files/b.zip", "b.zip")
	if len(sg) == 0 || sg[0].Path != ok {
		t.Fatalf("the valid choice should come first: %+v", sg)
	}
	for _, s := range sg {
		if !policy.IsWithin(f.root, s.Path) {
			t.Fatalf("suggested outside the save folders: %+v", s)
		}
	}

	// Oversized: treated as empty, and the next choice replaces it.
	big := make([]byte, maxFileSize+10)
	for i := range big {
		big[i] = ' '
	}
	copy(big, body)
	if err := os.WriteFile(f.store.path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if sg := f.suggest("https://example.com/files/b.zip", "b.zip"); has(sg, ok) {
		t.Fatalf("oversized file was read: %+v", sg)
	}
	f.choose("https://example.com/files/b.zip", "b.zip", ok)
	if st, _ := os.Stat(f.store.path); st.Size() > 4096 {
		t.Fatalf("oversized file not replaced: %d bytes", st.Size())
	}
}
