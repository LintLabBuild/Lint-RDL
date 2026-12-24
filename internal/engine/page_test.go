package engine

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const quotaPage = "<!DOCTYPE html><html><head><title>Google Drive - Quota\n exceeded</title></head></html>"

// refusing serves a file to HEAD and ranged requests but answers a plain
// GET with a web page, like a host whose download limit is used up.
func refusing(t *testing.T, page string) *httptest.Server {
	t.Helper()
	data := bytes.Repeat([]byte("x"), 4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(page))
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRefusalPage(t *testing.T) {
	for _, c := range []struct {
		page, state, title string
	}{
		{quotaPage, "retrying", `"Google Drive - Quota exceeded"`},
		{"<html><head><title>Sign in &amp; continue</title></head></html>", "failed", `"Sign in & continue"`},
	} {
		srv := refusing(t, c.page)
		m := newEnv(t).manager(t)
		ctx := context.Background()

		r, err := m.Probe(ctx, srv.URL+"/a.zip")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(r.Verdict, "Can't download") || !strings.Contains(r.Verdict, c.title) {
			t.Errorf("probe verdict: %s", r.Verdict)
		}

		m.Start()
		job, err := m.Add(AddRequest{URL: srv.URL + "/a.zip"})
		if err != nil {
			t.Fatal(err)
		}
		var v JobView
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if v, err = m.Get(job.ID); err != nil {
				t.Fatal(err)
			}
			if string(v.State) == c.state {
				break
			}
		}
		if string(v.State) != c.state || !strings.Contains(v.Error, c.title) {
			t.Errorf("want %s with %s, got %s: %s", c.state, c.title, v.State, v.Error)
		}
		if c.state == "retrying" && time.Until(v.NextRetry) < 59*time.Minute {
			t.Errorf("next retry in %s", time.Until(v.NextRetry))
		}
		m.Close()
	}
}

// A refusal page on resume must not cost the part already saved.
func TestRefusalPageKeepsPart(t *testing.T) {
	var sent atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sent.Load() {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("ETag", `"page"`)
			w.Write([]byte(quotaPage))
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "8192")
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Length", "0") // no ranges: one connection
			return
		}
		sent.Store(true)
		w.Write(make([]byte, 4096))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)
	m := newEnv(t).manager(t)
	defer m.Close()
	m.Start()
	job, err := m.Add(AddRequest{URL: srv.URL + "/a.zip"})
	if err != nil {
		t.Fatal(err)
	}
	var v JobView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v, err = m.Get(job.ID); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(v.Error, "Quota") {
			break
		}
	}
	if !strings.Contains(v.Error, "Quota") || v.Written != 4096 {
		t.Fatalf("%s written=%d %s", v.State, v.Written, v.Error)
	}
}

// The same in the middle of a segmented download: a page is not a changed
// file, so the finished segments stay.
func TestRefusalPageKeepsSegments(t *testing.T) {
	data := make([]byte, 256<<10)
	var sent atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "bytes=0-0" || (strings.HasPrefix(rng, "bytes=0-") && !sent.Swap(true)) {
			w.Header().Set("ETag", `"v1"`)
			http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
			return
		}
		for !sent.Load() {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // let the first segment arrive
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(quotaPage))
	}))
	t.Cleanup(srv.Close)
	e := newEnv(t)
	e.opts.MinSegment = 16 << 10
	m := e.manager(t)
	defer m.Close()
	m.Start()
	job, err := m.Add(AddRequest{URL: srv.URL + "/a.zip", Segments: 4})
	if err != nil {
		t.Fatal(err)
	}
	var v JobView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v, err = m.Get(job.ID); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(v.Error, "Quota") {
			break
		}
	}
	if v.State != "retrying" || v.Seg == nil || v.Seg.DoneBytes() == 0 {
		t.Fatalf("%s seg=%+v %s", v.State, v.Seg, v.Error)
	}
}
