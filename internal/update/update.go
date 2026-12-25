// Package update finds the newest rdl release on GitHub, downloads the file
// for this computer, checks its SHA-256 against the release's SHA256SUMS.txt
// (and that file's signature, when this build has a signing key) and swaps
// it in for the running program.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultAPI is the GitHub API root; tests point Client.API elsewhere.
const DefaultAPI = "https://api.github.com"

const repo = "LintLabBuild/Lint-RDL"

// maxBinary caps what is downloaded or unpacked (rdl is a few MB).
const maxBinary = 256 << 20

// Release is a GitHub release with the files that matter here.
type Release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Asset is one file attached to a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Client talks to GitHub.
type Client struct {
	API  string
	HTTP *http.Client
}

func (c *Client) api() string {
	if c.API != "" {
		return strings.TrimRight(c.API, "/")
	}
	return DefaultAPI
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		return trustedURL(req.URL.String())
	}}
}

// trustedURL accepts only https links to GitHub's own hosts. Release files
// are served from github.com and redirected to *.githubusercontent.com.
func trustedURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return fmt.Errorf("refusing to download from %q: not an https link", raw)
	}
	h := strings.ToLower(u.Hostname())
	if h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".github.com") || strings.HasSuffix(h, ".githubusercontent.com") {
		return nil
	}
	return fmt.Errorf("refusing to download from %q: not a GitHub host", raw)
}

func (c *Client) get(ctx context.Context, link string) (*http.Response, error) {
	if c.API == "" { // real GitHub (tests set API to a local server)
		if err := trustedURL(link); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "rdl-update")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", link, resp.Status)
	}
	return resp, nil
}

// Latest returns the newest published release. rdl 0.x releases are marked
// pre-release on GitHub, so /releases/latest (which skips those) is not used.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	resp, err := c.get(ctx, c.api()+"/repos/"+repo+"/releases?per_page=30")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var rels []Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rels); err != nil {
		return nil, fmt.Errorf("reading the release list: %w", err)
	}
	var best *Release
	for i := range rels {
		r := &rels[i]
		if r.Draft {
			continue
		}
		if _, ok := parseVersion(r.Tag); !ok {
			continue
		}
		if best == nil || Newer(r.Tag, best.Tag) {
			best = r
		}
	}
	if best == nil {
		return nil, errors.New("no releases found")
	}
	return best, nil
}

type version struct {
	nums [3]int
	pre  string
}

func parseVersion(s string) (version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	var v version
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.nums[i] = n
	}
	return v, true
}

// Newer reports whether version a is newer than b. A version with a
// "-suffix" (0.1.0-dev) is older than the same number without one.
func Newer(a, b string) bool {
	va, ok1 := parseVersion(a)
	vb, ok2 := parseVersion(b)
	if !ok1 {
		return false
	}
	if !ok2 {
		return true
	}
	for i := range va.nums {
		if va.nums[i] != vb.nums[i] {
			return va.nums[i] > vb.nums[i]
		}
	}
	switch {
	case va.pre == vb.pre:
		return false
	case va.pre == "":
		return true
	case vb.pre == "":
		return false
	}
	return va.pre > vb.pre
}

// AssetName is the release file for a platform: the program itself on
// Windows, a tar.gz holding it elsewhere.
func AssetName(tag, goos, goarch string) string {
	ver := strings.TrimPrefix(tag, "v")
	if goos == "windows" {
		return fmt.Sprintf("rdl-%s-%s-%s.exe", ver, goos, goarch)
	}
	return fmt.Sprintf("rdl-%s-%s-%s.tar.gz", ver, goos, goarch)
}

// FindAsset returns the named asset of a release.
func (r *Release) FindAsset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// ParseSums reads a SHA256SUMS.txt ("<hex>  <name>" per line) into name -> hash.
func ParseSums(r io.Reader) (map[string]string, error) {
	data, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || len(f[0]) != 64 {
			continue
		}
		out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
	}
	return out, nil
}

// Sums returns the checksums of a release's files (name -> SHA-256), after
// checking the signature of the list when this build has a signing key.
func (c *Client) Sums(ctx context.Context, rel *Release) (map[string]string, error) {
	sumsAsset, ok := rel.FindAsset(SumsName)
	if !ok {
		return nil, fmt.Errorf("release %s has no SHA256SUMS.txt, so the download cannot be verified", rel.Tag)
	}
	data, err := c.read(ctx, sumsAsset.URL)
	if err != nil {
		return nil, err
	}
	if err := c.checkSignature(ctx, rel, data); err != nil {
		return nil, err
	}
	return ParseSums(bytes.NewReader(data))
}

// ByTag returns the release with this tag.
func (c *Client) ByTag(ctx context.Context, tag string) (*Release, error) {
	resp, err := c.get(ctx, c.api()+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return nil, fmt.Errorf("reading release %s: %w", tag, err)
	}
	return &r, nil
}

// Fetch downloads the release file for goos/goarch into dir, checks its
// SHA-256 against SHA256SUMS.txt and returns the path of the new program
// (unpacked if it came as a tar.gz). Nothing is trusted until the hash matches.
func (c *Client) Fetch(ctx context.Context, rel *Release, goos, goarch, dir string, progress func(done, total int64)) (string, error) {
	return c.FetchAsset(ctx, rel, AssetName(rel.Tag, goos, goarch), goos, dir, progress)
}

// SetupAssetName is the one-file Windows setup of a release; it is also
// the tray app (rdl-tray.exe) once installed.
func SetupAssetName(tag, goarch string) string {
	return fmt.Sprintf("rdl-setup-%s-windows-%s.exe", strings.TrimPrefix(tag, "v"), goarch)
}

// AppAssetName is the desktop window (rdl-app.exe) of a release.
func AppAssetName(tag, goarch string) string {
	return fmt.Sprintf("rdl-app-%s-windows-%s.exe", strings.TrimPrefix(tag, "v"), goarch)
}

// ExtensionAssetName is a release's Chrome extension zip.
func ExtensionAssetName(tag string) string {
	return fmt.Sprintf("rdl-%s-extension-chrome.zip", strings.TrimPrefix(tag, "v"))
}

// FetchAsset is Fetch for a named release file.
func (c *Client) FetchAsset(ctx context.Context, rel *Release, name, goos, dir string, progress func(done, total int64)) (string, error) {
	asset, ok := rel.FindAsset(name)
	if !ok {
		return "", fmt.Errorf("release %s has no file %s for this computer", rel.Tag, name)
	}
	sums, err := c.Sums(ctx, rel)
	if err != nil {
		return "", err
	}
	want, ok := sums[name]
	if !ok {
		return "", fmt.Errorf("SHA256SUMS.txt of %s does not list %s", rel.Tag, name)
	}

	resp, err := c.get(ctx, asset.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.CreateTemp(dir, ".rdl-update-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	cleanup := func() { f.Close(); os.Remove(tmp) }
	h := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = asset.Size
	}
	n, err := io.Copy(io.MultiWriter(f, h, &counter{total: total, fn: progress}), io.LimitReader(resp.Body, maxBinary+1))
	if err != nil {
		cleanup()
		return "", err
	}
	if n > maxBinary {
		cleanup()
		return "", errors.New("the download is larger than expected")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		cleanup()
		return "", fmt.Errorf("checksum mismatch for %s: expected %s, got %s (nothing was changed)", name, want, got)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if goos == "windows" || !strings.HasSuffix(name, ".tar.gz") {
		return tmp, nil
	}
	out, err := untar(tmp, dir)
	os.Remove(tmp)
	return out, err
}

// read downloads a small file (at most 1 MB).
func (c *Client) read(ctx context.Context, link string) ([]byte, error) {
	resp, err := c.get(ctx, link)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("%s is larger than expected", link)
	}
	return data, nil
}

// checkSignature verifies SHA256SUMS.txt against SHA256SUMS.txt.sig with
// the built-in public key. Without a built-in key there is nothing to
// check against, and the release page is trusted as before.
func (c *Client) checkSignature(ctx context.Context, rel *Release, sums []byte) error {
	if !Signed() {
		return nil
	}
	pub, err := ParsePublicKey(SigningPublicKey)
	if err != nil {
		return fmt.Errorf("this rdl has a broken signing key built in: %v", err)
	}
	sigAsset, ok := rel.FindAsset(SigName)
	if !ok {
		return fmt.Errorf("release %s is not signed (no %s), so it is not trusted (nothing was changed)", rel.Tag, SigName)
	}
	sig, err := c.read(ctx, sigAsset.URL)
	if err != nil {
		return err
	}
	if err := VerifySums(pub, sums, sig); err != nil {
		return fmt.Errorf("release %s failed the signature check: %v (nothing was changed)", rel.Tag, err)
	}
	return nil
}

type counter struct {
	done, total int64
	fn          func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	if c.fn != nil {
		c.fn(c.done, c.total)
	}
	return len(p), nil
}

// untar pulls the single "rdl" file out of a tar.gz into dir.
func untar(archive, dir string) (string, error) {
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	tr := tar.NewReader(gz)
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			return "", errors.New("the download does not contain the rdl program")
		}
		if err != nil {
			return "", err
		}
		if hd.Typeflag != tar.TypeReg || filepath.Base(hd.Name) != "rdl" {
			continue
		}
		out, err := os.CreateTemp(dir, ".rdl-update-*")
		if err != nil {
			return "", err
		}
		n, err := io.Copy(out, io.LimitReader(tr, maxBinary+1))
		if err == nil && n > maxBinary {
			err = errors.New("the program is larger than expected")
		}
		if err == nil {
			err = out.Chmod(0o755)
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out.Name())
			return "", err
		}
		return out.Name(), nil
	}
}

// Replace puts newPath in place of the program at exe. On Windows a running
// exe can be renamed but not overwritten, so it is moved to rdl.old.exe
// first (and moved back if the second step fails); elsewhere a rename over
// the old file is atomic. newPath is consumed.
func Replace(exe, newPath, goos string) error {
	if err := os.Chmod(newPath, 0o755); err != nil {
		return err
	}
	if goos != "windows" {
		if err := os.Rename(newPath, exe); err != nil {
			os.Remove(newPath)
			return err
		}
		return nil
	}
	old := strings.TrimSuffix(exe, filepath.Ext(exe)) + ".old" + filepath.Ext(exe)
	os.Remove(old) // left from an earlier update; fails harmlessly if still in use
	if err := os.Rename(exe, old); err != nil {
		os.Remove(newPath)
		return fmt.Errorf("could not move the running program aside: %w", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		os.Rename(old, exe)
		os.Remove(newPath)
		return err
	}
	return nil
}

// CleanOld removes the rdl.old.exe an earlier Windows update left next to
// exe. It is best effort: nothing happens elsewhere, or while the old copy
// is still running.
func CleanOld(exe string) {
	if runtime.GOOS != "windows" || exe == "" {
		return
	}
	os.Remove(strings.TrimSuffix(exe, filepath.Ext(exe)) + ".old" + filepath.Ext(exe))
}
