package setup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowseDirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"b-dir", "A-dir", ".hidden", "$Recycle"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := BrowseDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Dirs) != 2 || b.Dirs[0].Name != "A-dir" || b.Dirs[1].Name != "b-dir" {
		t.Fatalf("dirs = %+v, want A-dir, b-dir (no files, no hidden)", b.Dirs)
	}
	if b.Path != root || b.Parent != filepath.Dir(root) || b.Dirs[0].Path != filepath.Join(root, "A-dir") {
		t.Errorf("bad paths: %+v", b)
	}
	if _, err := BrowseDirs("relative/dir"); err == nil {
		t.Error("a relative path was accepted")
	}
	if _, err := BrowseDirs(filepath.Join(root, "nope")); err == nil {
		t.Error("a missing folder was listed")
	}
	if _, err := BrowseDirs(filepath.Join(root, "file.txt")); err == nil {
		t.Error("a file was listed as a folder")
	}
}

func TestBrowseTop(t *testing.T) {
	// The top of the disk: the parent is empty and "Up" goes to the drive list.
	top := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	b, err := BrowseDirs(top)
	if err != nil {
		t.Fatal(err)
	}
	if b.Parent != "" || !b.Up {
		t.Errorf("top = %+v, want no parent and Up", b)
	}
	// No folder: the drives.
	old := driveRoots
	defer func() { driveRoots = old }()
	driveRoots = func() []string { return []string{"D:\\", "E:\\"} }
	b, err = BrowseDirs("")
	if err != nil || len(b.Dirs) != 2 || b.Path != "" || b.Dirs[1].Path != "E:\\" {
		t.Errorf("drives = %+v, %v", b, err)
	}
}

func TestDefaultDriveRoots(t *testing.T) {
	if len(driveRoots()) == 0 {
		t.Error("no places to browse from")
	}
}

func TestBrowseActionAtPC(t *testing.T) {
	f := newFx(t)
	sub := filepath.Join(f.root, "Elsewhere")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"browse", f.root}
	res := f.web(t, atThePC, "setup", args, nil)
	if !res.OK || res.Data == nil {
		t.Fatalf("browse: %+v", res)
	}
	// Making a folder: opens it, and creating it twice is fine.
	for i := 0; i < 2; i++ {
		res = f.web(t, atThePC, "setup", args, map[string]string{"new": "Fresh"})
		if !res.OK {
			t.Fatalf("new folder: %+v", res)
		}
	}
	if st, err := os.Stat(filepath.Join(f.root, "Fresh")); err != nil || !st.IsDir() {
		t.Error("the new folder was not made")
	}
	for _, bad := range []string{"..", "a/b", `a\b`, "."} {
		if res = f.web(t, atThePC, "setup", args, map[string]string{"new": bad}); res.OK {
			t.Errorf("new folder %q was accepted", bad)
		}
	}
	if res = f.web(t, atThePC, "setup", []string{"browse"}, map[string]string{"new": "x"}); res.OK {
		t.Error("a new folder with no parent was accepted")
	}
	if res = f.web(t, atThePC, "setup", []string{"browse", filepath.Join(f.root, "missing")}, nil); res.OK {
		t.Error("a missing folder was listed")
	}
	// Away from the PC: TestAtPCActionsRefusedRemotely covers every action,
	// "browse" included.
}
