package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

// releaseServer serves unsigned releases: tag -> file name -> content.
func releaseServer(t *testing.T, rels map[string]map[string]string) *update.Release {
	t.Helper()
	oldKey, oldClient := update.SigningPublicKey, updateClient
	update.SigningPublicKey = ""
	var srv *httptest.Server
	release := func(tag string) update.Release {
		r := update.Release{Tag: tag, Assets: []update.Asset{{Name: update.SumsName, URL: srv.URL + "/f/" + tag + "/" + update.SumsName}}}
		for name := range rels[tag] {
			r.Assets = append(r.Assets, update.Asset{Name: name, URL: srv.URL + "/f/" + tag + "/" + name})
		}
		return r
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case p[0] == "f" && p[2] == update.SumsName:
			for name, body := range rels[p[1]] {
				fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(body)), name)
			}
		case p[0] == "f":
			w.Write([]byte(rels[p[1]][p[2]]))
		case len(p) == 6 && rels[p[5]] != nil: // repos/o/r/releases/tags/<tag>
			json.NewEncoder(w).Encode(release(p[5]))
		default:
			http.NotFound(w, r)
		}
	}))
	updateClient = &update.Client{API: srv.URL, HTTP: srv.Client()}
	t.Cleanup(func() {
		srv.Close()
		update.SigningPublicKey, updateClient = oldKey, oldClient
	})
	r := release("v99.0.0")
	return &r
}

func installApp(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rdl-app.exe")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	old := installedApp
	installedApp = func() string { return path }
	t.Cleanup(func() { installedApp = old })
	return path
}

func content(path string) string { b, _ := os.ReadFile(path); return string(b) }

func TestAppReplaced(t *testing.T) {
	rel := releaseServer(t, map[string]map[string]string{"v99.0.0": {update.AppAssetName("v99.0.0", "amd64"): "new app"}})
	path := installApp(t, "old app")
	var out bytes.Buffer
	a, err := fetchApp(context.Background(), rel, path, "amd64", &out)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.replace(&out); err != nil || content(path) != "new app" {
		t.Fatalf("%v %q", err, content(path))
	}
	// No build for this processor: the app stays, the update goes on.
	a, err = fetchApp(context.Background(), rel, path, "arm64", &out)
	if err != nil || a.newPath != "" || !strings.Contains(out.String(), "no build of it for arm64") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestRepairApp(t *testing.T) {
	rel := releaseServer(t, map[string]map[string]string{"v99.0.0": {update.AppAssetName("v99.0.0", runtime.GOARCH): "new app"}})
	path := installApp(t, "old app")
	var out bytes.Buffer
	var ee exitError
	if err := repairApp(context.Background(), rel, true, false, &out); !errors.As(err, &ee) || ee.code != 10 || content(path) != "old app" {
		t.Fatalf("check only: %v", err)
	}
	if err := repairApp(context.Background(), rel, false, false, &out); err == nil || content(path) != "old app" {
		t.Fatalf("without asking: %v", err)
	}
	if err := repairApp(context.Background(), rel, false, true, &out); err != nil || content(path) != "new app" {
		t.Fatalf("%v %q", err, out.String())
	}
	out.Reset()
	if err := repairApp(context.Background(), rel, false, false, &out); err != nil || out.Len() != 0 {
		t.Fatalf("already current: %v %q", err, out.String())
	}
}

func TestExtensionNotice(t *testing.T) {
	old := "v" + version
	ext := update.ExtensionAssetName
	for _, c := range []struct {
		was  map[string]string
		want string
	}{
		{map[string]string{ext(old): "same"}, ""},
		{map[string]string{ext(old): "other"}, "changed too"},
		{map[string]string{}, "may have changed"},
	} {
		rel := releaseServer(t, map[string]map[string]string{old: c.was, "v99.0.0": {ext("v99.0.0"): "same"}})
		got := extensionNotice(context.Background(), rel)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%v: got %q", c.was, got)
		}
	}
}
