package torrent

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeTorrent is one torrent inside a fake client.
type fakeTorrent struct {
	hash, name, dir string
	total, done     int64
	paused, meta    bool
}

// store is the state shared by the fake clients: tests move progress
// forward with step.
type store struct {
	mu       sync.Mutex
	t        map[string]*fakeTorrent
	removed  map[string]bool // hash -> deleteData
	requests []string        // raw bodies and headers seen (to look for leaked secrets)
}

func newStore() *store { return &store{t: map[string]*fakeTorrent{}, removed: map[string]bool{}} }

func (s *store) add(src Source, dir string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ft := &fakeTorrent{dir: dir}
	if src.Magnet != "" {
		m, _ := ParseMagnet(src.Magnet)
		ft.hash, ft.name, ft.meta = m.InfoHash, m.Name, true
	} else {
		m, _ := ParseTorrent(src.Torrent)
		ft.hash, ft.name, ft.total = m.InfoHash, m.Name, m.TotalSize
	}
	s.t[ft.hash] = ft
	return ft.hash
}

// step finishes the metadata (total = 1000 for magnets) and adds n bytes.
func (s *store) step(hash string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ft := s.t[hash]
	if ft.meta {
		ft.meta, ft.total = false, 1000
		if ft.name == "" {
			ft.name = "from-magnet"
		}
		return
	}
	ft.done = min(ft.total, ft.done+n)
}

func (s *store) get(hash string) *fakeTorrent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ft, ok := s.t[hash]; ok {
		cp := *ft
		return &cp
	}
	return nil
}

func (s *store) note(r *http.Request, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var hdr []string
	for k, v := range r.Header {
		hdr = append(hdr, k+": "+strings.Join(v, ","))
	}
	s.requests = append(s.requests, r.URL.String()+"\n"+strings.Join(hdr, "\n")+"\n"+string(body))
}

// ---- qBittorrent Web API v2 subset ----

type fakeQB struct {
	*store
	srv              *httptest.Server
	user, pass       string
	sid              string
	logins           int
	refererFailures  int
	legacy           bool // 4.x: no torrents/stop and torrents/start
	mu               sync.Mutex
	expireNextSIDHit bool
}

func newFakeQB(t *testing.T, user, pass string) *fakeQB {
	f := &fakeQB{store: newStore(), user: user, pass: pass}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeQB) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.note(r, body)
	// CSRF protection: Referer or Origin must be qBittorrent's own address.
	if ref := r.Header.Get("Referer"); ref != "" && !strings.HasPrefix(ref, f.srv.URL) || r.Header.Get("Referer") == "" && r.Header.Get("Origin") != f.srv.URL {
		f.mu.Lock()
		f.refererFailures++
		f.mu.Unlock()
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v2/")
	if p == "auth/login" {
		v, _ := parseForm(r, body)
		f.mu.Lock()
		f.logins++
		f.mu.Unlock()
		if v.Get("username") != f.user || v.Get("password") != f.pass {
			io.WriteString(w, "Fails.")
			return
		}
		f.mu.Lock()
		f.sid = "sid" + strconv.Itoa(f.logins)
		sid := f.sid
		f.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/"})
		io.WriteString(w, "Ok.")
		return
	}
	c, err := r.Cookie("SID")
	f.mu.Lock()
	ok := err == nil && c.Value == f.sid && f.sid != ""
	if ok && f.expireNextSIDHit {
		f.expireNextSIDHit, f.sid, ok = false, "", false
	}
	legacy := f.legacy
	f.mu.Unlock()
	if !ok {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	switch p {
	case "app/version":
		io.WriteString(w, "v5.0.0")
	case "torrents/add":
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		dir := r.FormValue("savepath")
		if u := r.FormValue("urls"); u != "" {
			f.add(Source{Magnet: u}, dir)
		} else if fh := r.MultipartForm.File["torrents"]; len(fh) == 1 {
			fl, _ := fh[0].Open()
			b, _ := io.ReadAll(fl)
			if _, err := ParseTorrent(b); err != nil {
				http.Error(w, "", http.StatusUnsupportedMediaType)
				return
			}
			f.add(Source{Torrent: b}, dir)
		} else {
			io.WriteString(w, "Fails.")
			return
		}
		io.WriteString(w, "Ok.")
	case "torrents/info":
		var out []map[string]any
		if ft := f.get(r.URL.Query().Get("hashes")); ft != nil {
			st := "downloading"
			switch {
			case ft.meta:
				st = "metaDL"
			case ft.paused && ft.done == ft.total:
				st = "stoppedUP"
			case ft.paused:
				st = "stoppedDL"
			case ft.done == ft.total:
				st = "uploading"
			}
			prog := 0.0
			if ft.total > 0 {
				prog = float64(ft.done) / float64(ft.total)
			}
			out = append(out, map[string]any{"name": ft.name, "state": st, "progress": prog, "size": ft.total, "completed": ft.done,
				"amount_left": ft.total - ft.done, "dlspeed": 100, "num_seeds": 3, "num_leechs": 2, "ratio": 0.5})
		}
		json.NewEncoder(w).Encode(out)
	case "torrents/files":
		ft := f.get(r.URL.Query().Get("hash"))
		if ft == nil {
			http.Error(w, "Torrent hash was not found", 404)
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{{"name": ft.name, "size": ft.total, "progress": 1.0}})
	case "torrents/stop", "torrents/start", "torrents/pause", "torrents/resume":
		if legacy != (p == "torrents/pause" || p == "torrents/resume") {
			http.NotFound(w, r)
			return
		}
		v, _ := parseForm(r, body)
		f.store.mu.Lock()
		if ft := f.t[v.Get("hashes")]; ft != nil {
			ft.paused = p == "torrents/stop" || p == "torrents/pause"
		}
		f.store.mu.Unlock()
	case "torrents/delete":
		v, _ := parseForm(r, body)
		f.store.mu.Lock()
		delete(f.t, v.Get("hashes"))
		f.removed[v.Get("hashes")] = v.Get("deleteFiles") == "true"
		f.store.mu.Unlock()
	default:
		http.NotFound(w, r)
	}
}

func parseForm(r *http.Request, body []byte) (url.Values, error) {
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	err := r.ParseForm()
	return r.PostForm, err
}

// ---- Transmission RPC subset ----

type fakeTR struct {
	*store
	srv        *httptest.Server
	user, pass string
	conflicts  int
}

func newFakeTR(t *testing.T, user, pass string) *fakeTR {
	f := &fakeTR{store: newStore(), user: user, pass: pass}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

const trSession = "session-123"

func (f *fakeTR) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.note(r, body)
	if f.user != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != f.user || p != f.pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	if r.Header.Get("X-Transmission-Session-Id") != trSession {
		f.store.mu.Lock()
		f.conflicts++
		f.store.mu.Unlock()
		w.Header().Set("X-Transmission-Session-Id", trSession)
		w.WriteHeader(http.StatusConflict)
		return
	}
	var req struct {
		Method    string         `json:"method"`
		Arguments map[string]any `json:"arguments"`
	}
	json.Unmarshal(body, &req)
	ids := func() string {
		l, _ := req.Arguments["ids"].([]any)
		if len(l) == 1 {
			s, _ := l[0].(string)
			return s
		}
		return ""
	}
	args := map[string]any{}
	switch req.Method {
	case "session-get":
		args["version"] = "4.0.5"
	case "torrent-add":
		dir, _ := req.Arguments["download-dir"].(string)
		if fn, _ := req.Arguments["filename"].(string); fn != "" {
			args["torrent-added"] = map[string]any{"hashString": f.add(Source{Magnet: fn}, dir)}
		} else {
			mi, _ := req.Arguments["metainfo"].(string)
			b, _ := base64.StdEncoding.DecodeString(mi)
			if _, err := ParseTorrent(b); err != nil {
				json.NewEncoder(w).Encode(map[string]any{"result": "invalid or corrupt torrent file"})
				return
			}
			args["torrent-added"] = map[string]any{"hashString": f.add(Source{Torrent: b}, dir)}
		}
	case "torrent-get":
		var list []map[string]any
		if ft := f.get(ids()); ft != nil {
			st := 4
			if ft.paused {
				st = 0
			} else if ft.done == ft.total && !ft.meta {
				st = 6
			}
			mp := 1.0
			if ft.meta {
				mp = 0.2
			}
			list = append(list, map[string]any{"hashString": ft.hash, "name": ft.name, "status": st, "sizeWhenDone": ft.total,
				"leftUntilDone": ft.total - ft.done, "rateDownload": 50, "peersConnected": 4, "uploadRatio": -1,
				"error": 0, "errorString": "", "metadataPercentComplete": mp,
				"files": []map[string]any{{"name": ft.name, "length": ft.total, "bytesCompleted": ft.done}}})
		}
		args["torrents"] = list
	case "torrent-stop", "torrent-start":
		f.store.mu.Lock()
		if ft := f.t[ids()]; ft != nil {
			ft.paused = req.Method == "torrent-stop"
		}
		f.store.mu.Unlock()
	case "torrent-remove":
		f.store.mu.Lock()
		delete(f.t, ids())
		f.removed[ids()], _ = req.Arguments["delete-local-data"].(bool)
		f.store.mu.Unlock()
	default:
		json.NewEncoder(w).Encode(map[string]any{"result": "method name not recognized"})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": args})
}

// ---- aria2 JSON-RPC subset ----

type fakeAria2 struct {
	*store
	srv    *httptest.Server
	secret string
}

func newFakeAria2(t *testing.T, secret string) *fakeAria2 {
	f := &fakeAria2{store: newStore(), secret: secret}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAria2) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.note(r, body)
	var req struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}
	json.Unmarshal(body, &req)
	reply := func(res any) { json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "result": res}) }
	if len(req.Params) == 0 || req.Params[0] != "token:"+f.secret {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "error": map[string]any{"code": 1, "message": "Unauthorized"}})
		return
	}
	ps := req.Params[1:]
	gidOf := func(h string) string { return h[:16] }
	find := func(gid string) *fakeTorrent {
		f.store.mu.Lock()
		defer f.store.mu.Unlock()
		for _, ft := range f.t {
			if gidOf(ft.hash) == gid {
				return ft
			}
		}
		return nil
	}
	switch req.Method {
	case "aria2.getVersion":
		reply(map[string]any{"version": "1.37.0"})
	case "aria2.addUri":
		uris, _ := ps[0].([]any)
		opts, _ := ps[1].(map[string]any)
		dir, _ := opts["dir"].(string)
		reply(gidOf(f.add(Source{Magnet: uris[0].(string)}, dir)))
	case "aria2.addTorrent":
		b, _ := base64.StdEncoding.DecodeString(ps[0].(string))
		opts, _ := ps[2].(map[string]any)
		dir, _ := opts["dir"].(string)
		reply(gidOf(f.add(Source{Torrent: b}, dir)))
	case "aria2.tellActive", "aria2.tellWaiting", "aria2.tellStopped":
		var list []map[string]any
		f.store.mu.Lock()
		for _, ft := range f.t {
			st := "active"
			if ft.paused {
				st = "paused"
			}
			want := map[string]string{"active": "aria2.tellActive", "paused": "aria2.tellWaiting"}[st]
			if want != req.Method {
				continue
			}
			name := ft.name
			if ft.meta {
				name = "[METADATA]" + ft.name
			}
			seeder := "false"
			if !ft.meta && ft.done == ft.total {
				seeder = "true"
			}
			list = append(list, map[string]any{"gid": gidOf(ft.hash), "status": st, "infoHash": ft.hash,
				"totalLength": strconv.FormatInt(ft.total, 10), "completedLength": strconv.FormatInt(ft.done, 10),
				"downloadSpeed": "10", "uploadLength": "0", "connections": "5", "seeder": seeder,
				"bittorrent": map[string]any{"info": map[string]any{"name": name}},
				"files":      []map[string]any{{"path": ft.dir + "/" + ft.name, "length": strconv.FormatInt(ft.total, 10), "completedLength": strconv.FormatInt(ft.done, 10)}}})
		}
		f.store.mu.Unlock()
		reply(list)
	case "aria2.forcePause", "aria2.unpause":
		if ft := find(ps[0].(string)); ft != nil {
			f.store.mu.Lock()
			ft.paused = req.Method == "aria2.forcePause"
			f.store.mu.Unlock()
		}
		reply(ps[0])
	case "aria2.forceRemove":
		if ft := find(ps[0].(string)); ft != nil {
			f.store.mu.Lock()
			delete(f.t, ft.hash)
			f.removed[ft.hash] = false
			f.store.mu.Unlock()
		}
		reply(ps[0])
	case "aria2.removeDownloadResult":
		reply("OK")
	default:
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "rdl", "error": map[string]any{"code": 1, "message": "No such method"}})
	}
}
