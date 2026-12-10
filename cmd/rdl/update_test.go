package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

func fakeReleases(t *testing.T, tag string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `[{"tag_name":%q,"prerelease":true,"assets":[]}]`, tag)
	}))
	t.Cleanup(srv.Close)
	old := updateClient
	updateClient = &update.Client{API: srv.URL, HTTP: srv.Client()}
	t.Cleanup(func() { updateClient = old })
}

func TestUpdateUpToDate(t *testing.T) {
	fakeReleases(t, "v"+version)
	var out bytes.Buffer
	if err := cmdUpdate(nil, &out); err != nil || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestUpdateCheckOnlyExit10(t *testing.T) {
	fakeReleases(t, "v99.0.0")
	var out bytes.Buffer
	err := cmdUpdate([]string{"--check"}, &out)
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 10 || !strings.Contains(out.String(), "v99.0.0") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestUpdateNeverSilent(t *testing.T) {
	fakeReleases(t, "v99.0.0")
	var out bytes.Buffer
	// tests run without a terminal: it must refuse instead of updating
	if err := cmdUpdate(nil, &out); err == nil || !strings.Contains(err.Error(), "without asking") {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateUsageAndNetworkError(t *testing.T) {
	var out bytes.Buffer
	if err := cmdUpdate([]string{"extra"}, &out); err == nil {
		t.Error("want usage error")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", 500) }))
	defer srv.Close()
	old := updateClient
	updateClient = &update.Client{API: srv.URL}
	defer func() { updateClient = old }()
	if err := cmdUpdate(nil, &out); err == nil || !strings.Contains(err.Error(), "could not check") {
		t.Errorf("got %v", err)
	}
}
