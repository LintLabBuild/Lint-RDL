package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.1.3", "0.1.2", true},
		{"v0.1.2", "0.1.2", false},
		{"v0.1.0", "0.1.0-dev", true},
		{"v0.1.0-dev", "0.1.0", false},
		{"v0.2.0", "0.1.9", true},
		{"v1.0.0", "0.9.9", true},
		{"v0.1.0", "garbage", true},
		{"garbage", "0.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestAssetName(t *testing.T) {
	if got := AssetName("v0.1.3", "windows", "amd64"); got != "rdl-0.1.3-windows-amd64.exe" {
		t.Error(got)
	}
	if got := AssetName("v0.1.3", "linux", "arm64"); got != "rdl-0.1.3-linux-arm64.tar.gz" {
		t.Error(got)
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	m, err := ParseSums(strings.NewReader(h + "  a.exe\n" + h + " *b.tar.gz\nshort  x\n\n"))
	if err != nil || len(m) != 2 || m["a.exe"] != h || m["b.tar.gz"] != h {
		t.Fatalf("%v %v", m, err)
	}
}

func tarGz(t *testing.T, name string, body []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// fakeGitHub serves a release list, SHA256SUMS.txt and the files.
func fakeGitHub(t *testing.T, files map[string][]byte, sumFor map[string][]byte) (*Client, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	var sums strings.Builder
	for n, b := range sumFor {
		h := sha256.Sum256(b)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	mux.HandleFunc("/repos/LintLabBuild/Lint-RDL/releases", func(w http.ResponseWriter, r *http.Request) {
		assets := `{"name":"SHA256SUMS.txt","browser_download_url":"` + srv.URL + `/dl/SHA256SUMS.txt"}`
		for n := range files {
			assets += `,{"name":"` + n + `","browser_download_url":"` + srv.URL + `/dl/` + n + `"}`
		}
		fmt.Fprintf(w, `[{"tag_name":"v0.1.2","prerelease":true,"assets":[]},
		 {"tag_name":"v0.1.3","prerelease":true,"assets":[%s]},
		 {"tag_name":"v9.9.9","draft":true,"assets":[]}]`, assets)
	})
	mux.HandleFunc("/dl/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sums.String())) })
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(files[strings.TrimPrefix(r.URL.Path, "/dl/")])
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{API: srv.URL, HTTP: srv.Client()}, srv
}

func TestLatestSkipsDraftsAndPicksHighest(t *testing.T) {
	c, _ := fakeGitHub(t, nil, nil)
	rel, err := c.Latest(context.Background())
	if err != nil || rel.Tag != "v0.1.3" {
		t.Fatalf("%v %v", rel, err)
	}
}

func TestLatestErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") == "30" {
			http.Error(w, "no", 500)
		}
	}))
	defer srv.Close()
	if _, err := (&Client{API: srv.URL}).Latest(context.Background()); err == nil {
		t.Error("want error on 500")
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) }))
	defer srv2.Close()
	if _, err := (&Client{API: srv2.URL}).Latest(context.Background()); err == nil {
		t.Error("want error when no releases")
	}
}

// noKey builds the test's rdl without a signing key, for unsigned releases.
func noKey(t *testing.T) {
	t.Helper()
	old := SigningPublicKey
	SigningPublicKey = ""
	t.Cleanup(func() { SigningPublicKey = old })
}

func TestFetchWindowsAndTar(t *testing.T) {
	noKey(t) // these releases are unsigned
	exeBody := []byte("MZ-new-program")
	tgz := tarGz(t, "rdl", []byte("#!new-linux"))
	files := map[string][]byte{
		"rdl-0.1.3-windows-amd64.exe":  exeBody,
		"rdl-0.1.3-linux-amd64.tar.gz": tgz,
	}
	c, _ := fakeGitHub(t, files, files)
	rel, _ := c.Latest(context.Background())
	dir := t.TempDir()
	var last int64
	p, err := c.Fetch(context.Background(), rel, "windows", "amd64", dir, func(d, _ int64) { last = d })
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, exeBody) || last != int64(len(exeBody)) {
		t.Errorf("windows: %q progress %d", b, last)
	}
	p, err = c.Fetch(context.Background(), rel, "linux", "amd64", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "#!new-linux" {
		t.Errorf("linux: %q", b)
	}
	if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode()&0o100 == 0 {
		t.Error("not executable")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".rdl-update-*")); len(left) != 2 {
		t.Errorf("expected exactly the 2 results, got %v", left) // the tar temp must be gone
	}
}

func TestFetchRejectsBadChecksum(t *testing.T) {
	noKey(t) // these releases are unsigned
	files := map[string][]byte{"rdl-0.1.3-windows-amd64.exe": []byte("tampered")}
	c, _ := fakeGitHub(t, files, map[string][]byte{"rdl-0.1.3-windows-amd64.exe": []byte("original")})
	rel, _ := c.Latest(context.Background())
	dir := t.TempDir()
	_, err := c.Fetch(context.Background(), rel, "windows", "amd64", dir, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("got %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error("temp file left behind")
	}
}

func TestFetchMissingPieces(t *testing.T) {
	noKey(t) // these releases are unsigned
	c, _ := fakeGitHub(t, map[string][]byte{"rdl-0.1.3-windows-amd64.exe": []byte("x")}, nil)
	rel, _ := c.Latest(context.Background())
	if _, err := c.Fetch(context.Background(), rel, "windows", "arm64", t.TempDir(), nil); err == nil {
		t.Error("want no-asset error")
	}
	if _, err := c.Fetch(context.Background(), rel, "windows", "amd64", t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "does not list") {
		t.Errorf("want not-listed error, got %v", err)
	}
	rel.Assets = rel.Assets[1:] // drop SHA256SUMS.txt
	if _, err := c.Fetch(context.Background(), rel, "windows", "amd64", t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "SHA256SUMS") {
		t.Errorf("want no-sums error, got %v", err)
	}
}

func TestTarWithoutProgram(t *testing.T) {
	files := map[string][]byte{"rdl-0.1.3-linux-amd64.tar.gz": tarGz(t, "README", []byte("hi"))}
	c, _ := fakeGitHub(t, files, files)
	rel, _ := c.Latest(context.Background())
	if _, err := c.Fetch(context.Background(), rel, "linux", "amd64", t.TempDir(), nil); err == nil {
		t.Error("want error when tar has no rdl")
	}
}

func TestReplace(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		dir := t.TempDir()
		exe := filepath.Join(dir, "rdl.exe")
		os.WriteFile(exe, []byte("old"), 0o755)
		os.WriteFile(filepath.Join(dir, "rdl.old.exe"), []byte("older"), 0o755)
		np := filepath.Join(dir, "new")
		os.WriteFile(np, []byte("new"), 0o644)
		if err := Replace(exe, np, goos); err != nil {
			t.Fatal(goos, err)
		}
		if b, _ := os.ReadFile(exe); string(b) != "new" {
			t.Errorf("%s: exe=%q", goos, b)
		}
		if _, err := os.Stat(np); err == nil {
			t.Errorf("%s: new file not consumed", goos)
		}
		if goos == "windows" {
			if b, _ := os.ReadFile(filepath.Join(dir, "rdl.old.exe")); string(b) != "old" {
				t.Errorf("old copy=%q", b)
			}
		}
	}
}

func TestReplaceFailsCleanly(t *testing.T) {
	dir := t.TempDir()
	np := filepath.Join(dir, "new")
	os.WriteFile(np, []byte("new"), 0o644)
	// the program to replace does not exist: windows path fails at the move-aside step
	if err := Replace(filepath.Join(dir, "missing.exe"), np, "windows"); err == nil {
		t.Error("want error")
	}
	if _, err := os.Stat(np); err == nil {
		t.Error("temp file left behind")
	}
}

// The one-file Windows setup is fetched and verified like the program, and
// stays a plain file (it becomes rdl-tray.exe).
func TestFetchAssetSetupFile(t *testing.T) {
	noKey(t) // these releases are unsigned
	setup := []byte("MZ-new-tray-with-embedded-rdl")
	name := SetupAssetName("v0.1.3", "amd64")
	if name != "rdl-setup-0.1.3-windows-amd64.exe" {
		t.Fatal(name)
	}
	files := map[string][]byte{name: setup}
	c, _ := fakeGitHub(t, files, files)
	rel, _ := c.Latest(context.Background())
	p, err := c.FetchAsset(context.Background(), rel, name, "windows", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, setup) {
		t.Errorf("got %q", b)
	}
	if _, err := c.FetchAsset(context.Background(), rel, SetupAssetName("v0.1.3", "arm64"), "windows", t.TempDir(), nil); err == nil {
		t.Error("missing setup file accepted")
	}
}

func TestTrustedURL(t *testing.T) {
	for _, ok := range []string{
		"https://github.com/LintLabBuild/Lint-RDL/releases/download/v1/x",
		"https://api.github.com/repos/x",
		"https://objects.githubusercontent.com/a",
		"https://release-assets.githubusercontent.com/a",
	} {
		if err := trustedURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"http://github.com/x",
		"https://evil.example/github.com",
		"https://github.com.evil.example/x",
		"https://evilgithubusercontent.com/x",
		"ftp://github.com/x",
	} {
		if err := trustedURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
