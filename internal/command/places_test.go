package command

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

var (
	ownerID = Identity{ID: "cli:me", Via: "cli", Role: RoleOwner}
	aliceID = Identity{ID: "telegram:1", Via: "telegram", Role: RoleUser}
	bobID   = Identity{ID: "telegram:2", Via: "telegram", Role: RoleUser}
	agentID = Identity{ID: "mcp:a", Via: "mcp", Role: RoleAgent}
)

func mkdir(t *testing.T, d *Dispatcher, rel string) string {
	t.Helper()
	p := filepath.Join(d.Paths.Roots[0], rel)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	r, _ := policy.RealPath(p)
	return r
}

func suggestions(t *testing.T, d *Dispatcher, id Identity, args ...string) []places.Suggestion {
	t.Helper()
	r := d.Dispatch(context.Background(), Command{Name: "suggest", Args: args, Identity: id})
	if !r.OK {
		t.Fatal(r.Message)
	}
	return r.Data.([]places.Suggestion)
}

func TestAddLearnsOnlyExplicitUserChoices(t *testing.T) {
	ctx := context.Background()

	// Default-folder adds teach nothing.
	d, srv := setup(t)
	if r := d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL()}, Identity: ownerID}); !r.OK {
		t.Fatal(r.Message)
	}
	if sg := suggestions(t, d, ownerID, srv.URL+"/other.bin"); len(sg) != 1 || sg[0].Reason != "your default folder" {
		t.Fatalf("default add was learned: %+v", sg)
	}

	// An agent's folder is not learned.
	d, srv = setup(t)
	mkdir(t, d, "agent-pick")
	if r := d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL()}, Flags: map[string]string{"to": "agent-pick"}, Identity: agentID}); !r.OK {
		t.Fatal(r.Message)
	}
	if sg := suggestions(t, d, agentID, srv.URL+"/other.bin"); sg[0].Reason != "your default folder" {
		t.Fatalf("agent choice was learned: %+v", sg)
	}

	// A user's explicit folder is learned and suggested first, with a reason.
	d, srv = setup(t)
	models := mkdir(t, d, "models")
	r := d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL()}, Flags: map[string]string{"to": "models", "reason": "suggested \"models\": test"}, Identity: aliceID})
	if !r.OK {
		t.Fatal(r.Message)
	}
	sg := suggestions(t, d, aliceID, srv.URL+"/other.bin")
	if sg[0].Path != models || !strings.Contains(sg[0].Reason, "127.0.0.1") {
		t.Fatalf("user choice not suggested first: %+v", sg)
	}
	id := r.Data.(*state.Job).ID
	r = d.Dispatch(ctx, Command{Name: "why", Args: []string{id}, Identity: aliceID})
	if !r.OK || !strings.Contains(r.Message, `suggested "models": test`) {
		t.Fatalf("why: %v %q", r.OK, r.Message)
	}
	if r := d.Dispatch(ctx, Command{Name: "why", Args: []string{id}, Identity: bobID}); r.OK {
		t.Fatal("bob read why for alice's job")
	}

	// Bad links are refused.
	if r := d.Dispatch(ctx, Command{Name: "suggest", Args: []string{"ftp://x/y"}, Identity: aliceID}); r.OK {
		t.Fatal("suggest accepted a non-http link")
	}
}

func TestMove(t *testing.T) {
	d, srv := setup(t)
	d.M.Start()
	ctx := context.Background()
	first := mkdir(t, d, "first")
	r := d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL()}, Flags: map[string]string{"to": "first"}, Identity: aliceID})
	if !r.OK {
		t.Fatal(r.Message)
	}
	id := r.Data.(*state.Job).ID
	if r := d.Dispatch(ctx, Command{Name: "wait", Args: []string{id}, Flags: map[string]string{"timeout": "20s"}, Identity: aliceID}); r.Message != "1 done" {
		t.Fatal(r.Message)
	}
	j, _ := d.M.Get(id)
	orig := j.FinalPath

	sorted := mkdir(t, d, "sorted")
	existing := filepath.Join(sorted, "file.bin")
	os.WriteFile(existing, []byte("keep me"), 0o644)

	outside := t.TempDir()
	for _, bad := range []string{outside, "../", "missing"} {
		if r := d.Dispatch(ctx, Command{Name: "move", Args: []string{id, bad}, Identity: aliceID}); r.OK {
			t.Fatalf("moved to %q", bad)
		}
	}
	if r := d.Dispatch(ctx, Command{Name: "move", Args: []string{id, "sorted"}, Identity: bobID}); r.OK || !strings.Contains(r.Message, "someone else") {
		t.Fatalf("bob moved alice's job: %v", r.Message)
	}
	if sg := suggestions(t, d, aliceID, srv.URL+"/next.bin"); sg[0].Path != first {
		t.Fatalf("add --to not learned: %+v", sg)
	}
	if r := d.Dispatch(ctx, Command{Name: "move", Args: []string{id, "first"}, Identity: aliceID}); r.OK {
		t.Fatal("moved into the folder it is already in")
	}

	r = d.Dispatch(ctx, Command{Name: "move", Args: []string{id, "sorted"}, Identity: aliceID})
	if !r.OK {
		t.Fatal(r.Message)
	}
	v := r.Data.(engine.JobView)
	if v.FinalPath != filepath.Join(sorted, "file (1).bin") || v.Dir != sorted {
		t.Fatalf("final path %q", v.FinalPath)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep me" {
		t.Fatal("move overwrote an existing file")
	}
	if _, err := os.Stat(orig); !os.IsNotExist(err) {
		t.Fatal("old file still there")
	}
	if b, err := os.ReadFile(v.FinalPath); err != nil || len(b) != 4096 {
		t.Fatalf("moved file: %d bytes, %v", len(b), err)
	}
	// The job remembers, the correction is learned, and why explains it.
	if jv, _ := d.M.Get(id); jv.FinalPath != v.FinalPath {
		t.Fatal("job not updated")
	}
	// The correction replaces the mistaken choice.
	sg := suggestions(t, d, aliceID, srv.URL+"/next.bin")
	for _, s := range sg {
		if s.Path == first {
			t.Fatalf("corrected folder still suggested: %+v", sg)
		}
	}
	if sg[0].Path != sorted {
		t.Fatalf("move not learned: %+v", sg)
	}
	if r := d.Dispatch(ctx, Command{Name: "why", Args: []string{id}, Identity: aliceID}); !strings.Contains(r.Message, "rdl move") {
		t.Fatalf("why after move: %q", r.Message)
	}
	// Unfinished jobs can't be moved.
	r = d.Dispatch(ctx, Command{Name: "add", Args: []string{"https://example.invalid/x.bin"}, Identity: aliceID})
	if r.OK {
		id2 := r.Data.(*state.Job).ID
		d.Dispatch(ctx, Command{Name: "pause", Args: []string{id2}, Identity: aliceID})
		if r := d.Dispatch(ctx, Command{Name: "move", Args: []string{id2, "sorted"}, Identity: aliceID}); r.OK {
			t.Fatal("moved an unfinished job")
		}
	}
}

func TestParentOwnerOnly(t *testing.T) {
	d, _ := setup(t)
	ctx := context.Background()
	projects := mkdir(t, d, "Projects")
	for _, who := range []Identity{aliceID, agentID} {
		r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"add", "Projects"}, Identity: who})
		if r.OK || !strings.Contains(r.Message, ErrDenied.Error()) {
			t.Fatalf("%s marked a parent: %v", who.Role, r.Message)
		}
	}
	if r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"add", t.TempDir()}, Identity: ownerID}); r.OK {
		t.Fatal("parent outside the save folders accepted")
	}
	// The default folder (and anything above it) can't be a parent: every
	// learned folder would collapse into one entry.
	if r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"add", d.Paths.Roots[0]}, Identity: ownerID}); r.OK || !strings.Contains(r.Message, "default save folder") {
		t.Fatalf("default folder accepted as a parent: %v", r.Message)
	}
	if r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"add", "Projects"}, Identity: ownerID}); !r.OK {
		t.Fatal(r.Message)
	}
	r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"list"}, Identity: ownerID})
	if ps := r.Data.([]string); len(ps) != 1 || ps[0] != projects {
		t.Fatalf("list %v", r.Data)
	}
	// Users and agents may still ask for suggestions; the parent shows up.
	sg := suggestions(t, d, agentID, "https://example.com/a/b.zip")
	found := false
	for _, s := range sg {
		found = found || (s.IsParent && s.Path == projects)
	}
	if !found {
		t.Fatalf("parent not offered: %+v", sg)
	}
	if r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"remove", "Projects"}, Identity: ownerID}); !r.OK {
		t.Fatal(r.Message)
	}
	if r := d.Dispatch(ctx, Command{Name: "parent", Args: []string{"remove", "Projects"}, Identity: ownerID}); r.OK {
		t.Fatal("removed twice")
	}
}

func TestChildrenNewestFirst(t *testing.T) {
	d, _ := setup(t)
	ctx := context.Background()
	old := mkdir(t, d, "Projects/old")
	mkdir(t, d, "Projects/new")
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	r := d.Dispatch(ctx, Command{Name: "children", Args: []string{"Projects"}, Identity: aliceID})
	if kids, _ := r.Data.([]string); !r.OK || len(kids) != 2 || kids[0] != "new" || kids[1] != "old" {
		t.Fatalf("children %v %s", r.Data, r.Message)
	}
	if r := d.Dispatch(ctx, Command{Name: "children", Args: []string{t.TempDir()}, Identity: ownerID}); r.OK {
		t.Fatal("folder outside the save folders listed")
	}
	if r := d.Dispatch(ctx, Command{Name: "children", Args: []string{"Projects/new"}, Identity: ownerID}); !r.OK || r.Data == nil {
		t.Fatalf("empty folder: %+v", r)
	}
	// Survives the trip through the API.
	w := WireResult{OK: true, Data: []byte(`["a","b"]`)}
	if res, err := w.Decode("children", nil); err != nil || len(res.Data.([]string)) != 2 {
		t.Fatalf("decode %v %v", res, err)
	}
}
