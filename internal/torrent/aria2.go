package torrent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// aria2 speaks aria2's JSON-RPC interface (aria2c --enable-rpc). Calls
// carry the RPC secret as the first parameter ("token:<secret>").
// aria2 names downloads by GID, so rdl finds a torrent by its info-hash
// among the active, waiting and stopped downloads.
type aria2 struct {
	base *url.URL
	cfg  Config
	hc   *http.Client
}

func (a *aria2) Name() string { return "aria2" }

type aria2Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (a *aria2) call(ctx context.Context, method string, params []any, out any) error {
	ps := []any{}
	if a.cfg.Secret != "" {
		ps = append(ps, "token:"+a.cfg.Secret)
	}
	ps = append(ps, params...)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "rdl", "method": method, "params": ps})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("aria2 is not reachable at %s (started with --enable-rpc?): %w", a.base.Host, err)
	}
	defer resp.Body.Close()
	b, err := readBody(resp.Body, maxAnswer)
	if err != nil {
		return err
	}
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *aria2Error     `json:"error"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		if resp.StatusCode != http.StatusOK {
			return clientErr("aria2", resp)
		}
		return fmt.Errorf("aria2 sent an unexpected answer: %v", err)
	}
	if r.Error != nil {
		if strings.Contains(strings.ToLower(r.Error.Message), "unauthorized") {
			return ErrAuth
		}
		return fmt.Errorf("aria2: %s", truncate(r.Error.Message, 200))
	}
	if resp.StatusCode != http.StatusOK {
		return clientErr("aria2", resp)
	}
	if out != nil {
		if err := json.Unmarshal(r.Result, out); err != nil {
			return fmt.Errorf("aria2 sent an unexpected answer: %v", err)
		}
	}
	return nil
}

func (a *aria2) Check(ctx context.Context) error {
	return a.call(ctx, "aria2.getVersion", nil, nil)
}

func (a *aria2) Add(ctx context.Context, src Source, dir string) (string, error) {
	hash, err := src.Hash()
	if err != nil {
		return "", err
	}
	if _, err := a.find(ctx, hash); err == nil {
		return hash, nil // already there
	}
	opts := map[string]string{"dir": dir}
	var gid string
	if src.Magnet != "" {
		err = a.call(ctx, "aria2.addUri", []any{[]string{src.Magnet}, opts}, &gid)
	} else {
		err = a.call(ctx, "aria2.addTorrent", []any{base64.StdEncoding.EncodeToString(src.Torrent), []string{}, opts}, &gid)
	}
	if err != nil {
		return "", err
	}
	return hash, nil
}

type aria2Status struct {
	GID             string   `json:"gid"`
	Status          string   `json:"status"`
	TotalLength     string   `json:"totalLength"`
	CompletedLength string   `json:"completedLength"`
	DownloadSpeed   string   `json:"downloadSpeed"`
	UploadLength    string   `json:"uploadLength"`
	Connections     string   `json:"connections"`
	InfoHash        string   `json:"infoHash"`
	Seeder          string   `json:"seeder"`
	FollowedBy      []string `json:"followedBy"`
	ErrorMessage    string   `json:"errorMessage"`
	BitTorrent      struct {
		Info struct {
			Name string `json:"name"`
		} `json:"info"`
	} `json:"bittorrent"`
	Files []struct {
		Path            string `json:"path"`
		Length          string `json:"length"`
		CompletedLength string `json:"completedLength"`
	} `json:"files"`
}

var aria2Keys = []string{"gid", "status", "totalLength", "completedLength", "downloadSpeed", "uploadLength", "connections",
	"infoHash", "seeder", "followedBy", "errorMessage", "bittorrent", "files"}

// find returns the download for hash: the real download, not the
// "[METADATA]" step of a magnet that has already been followed by it.
func (a *aria2) find(ctx context.Context, hash string) (*aria2Status, error) {
	var all []aria2Status
	for _, q := range []struct {
		m string
		p []any
	}{
		{"aria2.tellActive", []any{aria2Keys}},
		{"aria2.tellWaiting", []any{0, 1000, aria2Keys}},
		{"aria2.tellStopped", []any{0, 1000, aria2Keys}},
	} {
		var l []aria2Status
		if err := a.call(ctx, q.m, q.p, &l); err != nil {
			return nil, err
		}
		all = append(all, l...)
	}
	var best *aria2Status
	for i := range all {
		s := &all[i]
		if !strings.EqualFold(s.InfoHash, hash) || s.Status == "removed" {
			continue
		}
		if best == nil || (len(best.FollowedBy) > 0 && len(s.FollowedBy) == 0) {
			best = s
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

func num(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func (a *aria2) Status(ctx context.Context, hash string) (*Progress, error) {
	s, err := a.find(ctx, hash)
	if err != nil {
		return nil, err
	}
	p := &Progress{Name: s.BitTorrent.Info.Name, Total: num(s.TotalLength), Done: num(s.CompletedLength),
		Speed: num(s.DownloadSpeed), Peers: int(num(s.Connections)), Files: len(s.Files)}
	if p.Total > 0 {
		p.Ratio = float64(num(s.UploadLength)) / float64(p.Total)
	}
	meta := len(s.FollowedBy) > 0 || strings.HasPrefix(p.Name, "[METADATA]") || (p.Name == "" && p.Total == 0)
	switch s.Status {
	case "active":
		p.State = StateDownloading
		if s.Seeder == "true" {
			p.State = StateSeeding
		} else if p.Speed == 0 {
			p.State = StateStalled
		}
	case "waiting":
		p.State = StateQueued
	case "paused":
		p.State = StatePaused
	case "error":
		p.State, p.Error = StateError, "aria2: "+truncate(s.ErrorMessage, 200)
	case "complete":
		p.State = StateComplete
	}
	if meta {
		p.State, p.Total, p.Done = StateMetadata, 0, 0
		if s.Status == "error" {
			p.State = StateError
		}
	}
	p.Complete = !meta && p.Total > 0 && p.Done >= p.Total && p.State != StateError
	if p.Complete && p.State != StateSeeding {
		p.State = StateComplete
	}
	return p, nil
}

func (a *aria2) Files(ctx context.Context, hash string) ([]File, error) {
	s, err := a.find(ctx, hash)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(s.Files))
	for _, f := range s.Files {
		out = append(out, File{Path: f.Path, Size: num(f.Length), Done: num(f.CompletedLength)})
	}
	return out, nil
}

func (a *aria2) Pause(ctx context.Context, hash string) error {
	s, err := a.find(ctx, hash)
	if err != nil {
		return err
	}
	return a.call(ctx, "aria2.forcePause", []any{s.GID}, nil)
}

func (a *aria2) Resume(ctx context.Context, hash string) error {
	s, err := a.find(ctx, hash)
	if err != nil {
		return err
	}
	return a.call(ctx, "aria2.unpause", []any{s.GID}, nil)
}

// Remove stops the download in aria2 and forgets it. aria2 never deletes
// downloaded files, so deleteData can't be honoured.
func (a *aria2) Remove(ctx context.Context, hash string, deleteData bool) error {
	if deleteData {
		return fmt.Errorf("aria2 can't delete downloaded files; remove them yourself")
	}
	s, err := a.find(ctx, hash)
	if err != nil {
		return err
	}
	if s.Status == "active" || s.Status == "waiting" || s.Status == "paused" {
		if err := a.call(ctx, "aria2.forceRemove", []any{s.GID}, nil); err != nil {
			return err
		}
	}
	a.call(ctx, "aria2.removeDownloadResult", []any{s.GID}, nil)
	return nil
}
