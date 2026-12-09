package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/winsec"
)

// The Mark of the Web travels with a moved file (same-volume rename keeps
// the Zone.Identifier stream), so Windows still warns before opening it.
func TestMoveKeepsMarkOfTheWeb(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "f.exe")
	os.WriteFile(src, []byte("MZ"), 0o644)
	if err := winsec.WriteMOTW(src, "https://example.com/f.exe", "https://example.com/f.exe"); err != nil {
		t.Skip("no ADS support here:", err)
	}
	os.MkdirAll(filepath.Join(e.root, "sorted"), 0o755)
	if err := e.journal.Save(&state.Job{ID: "motwjob1", URL: "https://example.com/f.exe", Dir: e.root, Name: "f.exe",
		FinalPath: src, State: state.StateDone, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	m := e.manager(t)
	defer m.Close()
	v, err := m.Move("motwjob1", "sorted", "test")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(v.FinalPath + ":Zone.Identifier")
	if err != nil || !strings.Contains(string(b), "ZoneId=3") {
		t.Fatalf("Mark of the Web lost after move: %q %v", b, err)
	}
}
