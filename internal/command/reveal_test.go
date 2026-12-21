package command

import (
	"context"
	"os"
	"testing"
)

func TestReveal(t *testing.T) {
	ctx := context.Background()
	d, srv := setup(t)
	d.M.Start()
	var shown []string
	d.Reveal = func(p string) error { shown = append(shown, p); return nil }
	browser := Identity{ID: "browser:chrome", Via: "browser", Role: RoleUser}
	other := Identity{ID: "browser:edge", Via: "browser", Role: RoleUser}
	r := d.Dispatch(ctx, Command{Name: "add", Args: []string{srv.FileURL()}, Identity: browser})
	if !r.OK {
		t.Fatal(r.Message)
	}
	if r = d.Dispatch(ctx, Command{Name: "wait", Identity: browser}); !r.OK {
		t.Fatal(r.Message)
	}
	j := d.M.List()[0]
	reveal := func(ctx context.Context, id Identity) bool {
		return d.Dispatch(ctx, Command{Name: "reveal", Args: []string{j.ID}, Identity: id}).OK
	}

	web := Identity{ID: "web:owner", Via: "web", Role: RoleOwner}
	for name, id := range map[string]Identity{"another browser": other, "agent": agentID, "telegram": aliceID, "web through a tunnel": web} {
		if reveal(ctx, id) {
			t.Errorf("%s could open the folder", name)
		}
	}
	if len(shown) != 0 {
		t.Fatalf("shown: %v", shown)
	}
	if !reveal(ctx, browser) || !reveal(ctx, ownerID) || !reveal(WithAtPC(ctx, true), web) {
		t.Fatal("reveal refused at the PC")
	}
	if len(shown) != 3 || shown[0] != j.FinalPath {
		t.Fatalf("shown: %v", shown)
	}
	if err := os.Remove(j.FinalPath); err != nil {
		t.Fatal(err)
	}
	if reveal(ctx, browser) {
		t.Fatal("revealed a file that is gone")
	}
}
