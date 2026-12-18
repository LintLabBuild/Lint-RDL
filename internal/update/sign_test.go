package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withKey builds in a fresh public key for one test.
func withKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := SigningPublicKey
	SigningPublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { SigningPublicKey = old })
	return priv
}

// signedGitHub serves release v0.1.3 with one file, its SHA256SUMS.txt and,
// when sig is not nil, a SHA256SUMS.txt.sig holding sig(sums).
func signedGitHub(t *testing.T, name string, body []byte, sig func(sums []byte) string) *Client {
	t.Helper()
	h := sha256.Sum256(body)
	sums := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(h[:]), name))
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/LintLabBuild/Lint-RDL/releases", func(w http.ResponseWriter, r *http.Request) {
		a := `{"name":"SHA256SUMS.txt","browser_download_url":"` + srv.URL + `/dl/SHA256SUMS.txt"},` +
			`{"name":"` + name + `","browser_download_url":"` + srv.URL + `/dl/` + name + `"}`
		if sig != nil {
			a += `,{"name":"SHA256SUMS.txt.sig","browser_download_url":"` + srv.URL + `/dl/SHA256SUMS.txt.sig"}`
		}
		fmt.Fprintf(w, `[{"tag_name":"v0.1.3","prerelease":true,"assets":[%s]}]`, a)
	})
	mux.HandleFunc("/dl/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) { w.Write(sums) })
	mux.HandleFunc("/dl/SHA256SUMS.txt.sig", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sig(sums))) })
	mux.HandleFunc("/dl/"+name, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{API: srv.URL, HTTP: srv.Client()}
}

func fetchExe(t *testing.T, c *Client) (string, error) {
	t.Helper()
	rel, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c.Fetch(context.Background(), rel, "windows", "amd64", t.TempDir(), nil)
}

const exeName = "rdl-0.1.3-windows-amd64.exe"

func TestSignedReleaseAccepted(t *testing.T) {
	priv := withKey(t)
	c := signedGitHub(t, exeName, []byte("MZ-signed"), func(s []byte) string { return SignSums(priv, s) })
	p, err := fetchExe(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "MZ-signed" {
		t.Errorf("got %q", b)
	}
}

func TestSignatureRefusals(t *testing.T) {
	priv := withKey(t)
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	cases := map[string]struct {
		sig  func([]byte) string
		want string
	}{
		"missing":   {nil, "is not signed"},
		"other key": {func(s []byte) string { return SignSums(otherKey, s) }, "does not match"},
		"changed":   {func(s []byte) string { return SignSums(priv, append(s, 'x')) }, "does not match"},
		"no context": {func(s []byte) string {
			return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, s))
		}, "does not match"},
		"garbage": {func([]byte) string { return "not base64!" }, "damaged"},
	}
	for name, tc := range cases {
		c := signedGitHub(t, exeName, []byte("MZ"), tc.sig)
		_, err := fetchExe(t, c)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

// Without a built-in key nothing can be checked: the release page is
// trusted as before, signed or not.
func TestNoKeyTrustsSums(t *testing.T) {
	old := SigningPublicKey
	SigningPublicKey = ""
	t.Cleanup(func() { SigningPublicKey = old })
	if Signed() {
		t.Fatal("Signed with no key")
	}
	if _, err := fetchExe(t, signedGitHub(t, exeName, []byte("MZ"), nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchExe(t, signedGitHub(t, exeName, []byte("MZ"), func([]byte) string { return "junk" })); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenBuiltInKey(t *testing.T) {
	old := SigningPublicKey
	SigningPublicKey = "short"
	t.Cleanup(func() { SigningPublicKey = old })
	_, err := fetchExe(t, signedGitHub(t, exeName, []byte("MZ"), nil))
	if err == nil || !strings.Contains(err.Error(), "broken signing key") {
		t.Fatalf("got %v", err)
	}
}

// The built-in key, once filled in, must be a valid one.
func TestBuiltInKeyValid(t *testing.T) {
	if !Signed() {
		t.Skip("no signing key built in yet")
	}
	if _, err := ParsePublicKey(SigningPublicKey); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceChecked(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "rdl")
	os.WriteFile(exe, []byte("old"), 0o755)
	np := filepath.Join(dir, "new")
	os.WriteFile(np, []byte("new"), 0o644)
	sum, _ := FileSum(np)
	os.WriteFile(np, []byte("swapped"), 0o644) // changed after the check
	if err := ReplaceChecked(exe, np, sum, "linux"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("exe=%q", b)
	}
	if _, err := os.Stat(np); err == nil {
		t.Error("temp file left behind")
	}
	os.WriteFile(np, []byte("new"), 0o644)
	if err := ReplaceChecked(exe, np, sum, "linux"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Errorf("exe=%q", b)
	}
}
