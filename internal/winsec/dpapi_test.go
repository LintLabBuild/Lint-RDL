package winsec

import (
	"runtime"
	"strings"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	for _, secret := range []string{"hunter2hunter2", "päss wörd ✓", "a:b:c"} {
		sealed, err := Seal(secret)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "windows" && (strings.Contains(sealed, secret) || !strings.HasPrefix(sealed, "dpapi:")) {
			t.Fatalf("not encrypted on Windows: %q", sealed)
		}
		if got, err := Open(sealed); err != nil || got != secret {
			t.Fatalf("round trip %q: %q %v", secret, got, err)
		}
	}
}

func TestOpenPlainAndDamaged(t *testing.T) {
	if got, err := Open("plain-old-secret"); err != nil || got != "plain-old-secret" {
		t.Fatalf("plain: %q %v", got, err)
	}
	if _, err := Open("dpapi:!!!"); err == nil {
		t.Fatal("damaged accepted")
	}
}

func TestSealRefusesMarkerOutsideWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("always encrypted on Windows")
	}
	if _, err := Seal("dpapi:abc"); err == nil {
		t.Fatal("ambiguous secret accepted")
	}
}
