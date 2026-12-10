package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A save folder added in the web UI reaches the running service at once:
// no restart note, and the status does not ask for a restart.
func TestRootsAddAppliesLive(t *testing.T) {
	f := newFx(t)
	var gotRoots, gotDeny []string
	f.runner.ApplyFolders = func(roots, deny []string) { gotRoots, gotDeny = roots, deny }
	dir := filepath.Join(f.root, "Live")
	os.MkdirAll(dir, 0o755)
	r := f.cmd(t, atThePC, "roots-add", dir)
	if !r.OK || strings.Contains(r.Message, "Restart") {
		t.Fatalf("roots-add: %+v", r)
	}
	found := false
	for _, x := range gotRoots {
		if x == dir {
			found = true
		}
	}
	if !found {
		t.Errorf("service not given the new folder: %v", gotRoots)
	}
	if st := f.cmd(t, atThePC, "status"); strings.Contains(js(st.Data), `"restart_needed":true`) {
		t.Error("restart asked for after a live folder change")
	}
	deny := filepath.Join(f.root, "Private")
	if r := f.cmd(t, atThePC, "deny-add", deny); !r.OK || len(gotDeny) != 1 {
		t.Errorf("deny-add: %+v %v", r, gotDeny)
	}
}
