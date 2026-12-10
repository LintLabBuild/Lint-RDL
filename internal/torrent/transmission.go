package torrent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// transmission speaks the Transmission RPC protocol: JSON requests to
// /transmission/rpc. The first request gets 409 with an
// X-Transmission-Session-Id header (CSRF protection), which every later
// request must send back. Basic auth is optional.
type transmission struct {
	base *url.URL
	cfg  Config
	hc   *http.Client

	mu      sync.Mutex
	session string
}

func (t *transmission) Name() string { return "Transmission" }

type trResponse struct {
	Result    string          `json:"result"`
	Arguments json.RawMessage `json:"arguments"`
}

func (t *transmission) rpc(ctx context.Context, method string, args any, out any) error {
	body, err := json.Marshal(map[string]any{"method": method, "arguments": args})
	if err != nil {
		return err
	}
	for try := 0; try < 3; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base.String(), bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		t.mu.Lock()
		if t.session != "" {
			req.Header.Set("X-Transmission-Session-Id", t.session)
		}
		t.mu.Unlock()
		if t.cfg.User != "" || t.cfg.Secret != "" {
			req.SetBasicAuth(t.cfg.User, t.cfg.Secret)
		}
		resp, err := t.hc.Do(req)
		if err != nil {
			return fmt.Errorf("transmission is not reachable at %s (is transmission-daemon or its web interface on?): %w", t.base.Host, err)
		}
		b, rerr := readBody(resp.Body, maxAnswer)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusConflict:
			sid := resp.Header.Get("X-Transmission-Session-Id")
			if sid == "" {
				return fmt.Errorf("transmission answered 409 without a session id")
			}
			t.mu.Lock()
			t.session = sid
			t.mu.Unlock()
			continue
		case http.StatusUnauthorized, http.StatusForbidden:
			return ErrAuth
		case http.StatusOK:
		default:
			return clientErr("Transmission", resp)
		}
		if rerr != nil {
			return rerr
		}
		var r trResponse
		if err := json.Unmarshal(b, &r); err != nil {
			return fmt.Errorf("transmission sent an unexpected answer: %v", err)
		}
		if r.Result != "success" {
			return fmt.Errorf("transmission: %s", truncate(r.Result, 200))
		}
		if out != nil && len(r.Arguments) > 0 {
			if err := json.Unmarshal(r.Arguments, out); err != nil {
				return fmt.Errorf("transmission sent an unexpected answer: %v", err)
			}
		}
		return nil
	}
	return fmt.Errorf("transmission kept refusing the session id")
}

// truncate makes a message from a torrent client safe to show: control
// characters (terminal escapes, newlines) become spaces, and the cut is at
// most n bytes and never inside a character.
func truncate(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		return s[:n] + "..."
	}
	return s
}

func (t *transmission) Check(ctx context.Context) error {
	return t.rpc(ctx, "session-get", map[string]any{"fields": []string{"version"}}, nil)
}

func (t *transmission) Add(ctx context.Context, src Source, dir string) (string, error) {
	hash, err := src.Hash()
	if err != nil {
		return "", err
	}
	args := map[string]any{"download-dir": dir}
	if src.Magnet != "" {
		args["filename"] = src.Magnet
	} else {
		args["metainfo"] = base64.StdEncoding.EncodeToString(src.Torrent)
	}
	var out map[string]json.RawMessage
	if err := t.rpc(ctx, "torrent-add", args, &out); err != nil {
		return "", err
	}
	if out["torrent-added"] == nil && out["torrent-duplicate"] == nil {
		return "", fmt.Errorf("transmission did not add the torrent")
	}
	return hash, nil
}

type trTorrent struct {
	HashString     string  `json:"hashString"`
	Name           string  `json:"name"`
	Status         int     `json:"status"`
	SizeWhenDone   int64   `json:"sizeWhenDone"`
	LeftUntilDone  int64   `json:"leftUntilDone"`
	RateDownload   int64   `json:"rateDownload"`
	PeersConnected int     `json:"peersConnected"`
	UploadRatio    float64 `json:"uploadRatio"`
	Error          int     `json:"error"`
	ErrorString    string  `json:"errorString"`
	MetadataPct    float64 `json:"metadataPercentComplete"`
	Files          []struct {
		Name           string `json:"name"`
		Length         int64  `json:"length"`
		BytesCompleted int64  `json:"bytesCompleted"`
	} `json:"files"`
}

func (t *transmission) get(ctx context.Context, hash string, fields []string) (*trTorrent, error) {
	var out struct {
		Torrents []trTorrent `json:"torrents"`
	}
	if err := t.rpc(ctx, "torrent-get", map[string]any{"ids": []string{hash}, "fields": fields}, &out); err != nil {
		return nil, err
	}
	for i := range out.Torrents {
		if strings.EqualFold(out.Torrents[i].HashString, hash) {
			return &out.Torrents[i], nil
		}
	}
	return nil, ErrNotFound
}

func (t *transmission) Status(ctx context.Context, hash string) (*Progress, error) {
	tt, err := t.get(ctx, hash, []string{"hashString", "name", "status", "sizeWhenDone", "leftUntilDone", "rateDownload",
		"peersConnected", "uploadRatio", "error", "errorString", "metadataPercentComplete"})
	if err != nil {
		return nil, err
	}
	p := &Progress{Name: tt.Name, Total: tt.SizeWhenDone, Done: tt.SizeWhenDone - tt.LeftUntilDone, Peers: tt.PeersConnected,
		Speed: tt.RateDownload, Ratio: tt.UploadRatio}
	if p.Ratio < 0 {
		p.Ratio = 0 // -1 = not available
	}
	switch tt.Status {
	case 0:
		p.State = StatePaused
	case 1, 2:
		p.State = StateChecking
	case 3:
		p.State = StateQueued
	case 4:
		p.State = StateDownloading
		if tt.RateDownload == 0 {
			p.State = StateStalled
		}
	case 5, 6:
		p.State = StateSeeding
	}
	if tt.MetadataPct < 1 {
		p.State, p.Total, p.Done = StateMetadata, 0, 0
	}
	if tt.Error != 0 {
		p.Error = "Transmission: " + truncate(tt.ErrorString, 200)
		if tt.Error == 3 { // local error (disk); tracker errors are warnings
			p.State = StateError
		}
	}
	p.Complete = tt.MetadataPct >= 1 && tt.SizeWhenDone > 0 && tt.LeftUntilDone == 0 && p.State != StateChecking && p.State != StateError
	if p.Complete && p.State != StateSeeding {
		p.State = StateComplete
	}
	return p, nil
}

func (t *transmission) Files(ctx context.Context, hash string) ([]File, error) {
	tt, err := t.get(ctx, hash, []string{"hashString", "files"})
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(tt.Files))
	for _, f := range tt.Files {
		out = append(out, File{Path: f.Name, Size: f.Length, Done: f.BytesCompleted})
	}
	return out, nil
}

func (t *transmission) Pause(ctx context.Context, hash string) error {
	return t.rpc(ctx, "torrent-stop", map[string]any{"ids": []string{hash}}, nil)
}

func (t *transmission) Resume(ctx context.Context, hash string) error {
	return t.rpc(ctx, "torrent-start", map[string]any{"ids": []string{hash}}, nil)
}

func (t *transmission) Remove(ctx context.Context, hash string, deleteData bool) error {
	return t.rpc(ctx, "torrent-remove", map[string]any{"ids": []string{hash}, "delete-local-data": deleteData}, nil)
}
