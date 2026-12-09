package torrent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
)

// qbittorrent speaks the qBittorrent Web API v2: sign in with
// /api/v2/auth/login (a session cookie), then call /api/v2/torrents/*.
// qBittorrent checks Referer/Origin against its own address (CSRF
// protection), so every request carries them.
type qbittorrent struct {
	base *url.URL
	cfg  Config
	hc   *http.Client

	mu       sync.Mutex
	loggedIn bool
}

func newQBittorrent(base *url.URL, c Config, hc *http.Client) *qbittorrent {
	jar, _ := cookiejar.New(nil)
	hc.Jar = jar
	return &qbittorrent{base: base, cfg: c, hc: hc}
}

func (q *qbittorrent) Name() string { return "qBittorrent" }

func (q *qbittorrent) origin() string { return q.base.Scheme + "://" + q.base.Host }

func (q *qbittorrent) endpoint(p string) string {
	return strings.TrimRight(q.base.String(), "/") + "/api/v2/" + p
}

func (q *qbittorrent) login(ctx context.Context) error {
	form := url.Values{"username": {q.cfg.User}, "password": {q.cfg.Secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.endpoint("auth/login"), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", q.origin())
	req.Header.Set("Origin", q.origin())
	resp, err := q.hc.Do(req)
	if err != nil {
		return fmt.Errorf("qBittorrent is not reachable at %s (is its Web UI on?): %w", q.origin(), err)
	}
	defer resp.Body.Close()
	body, _ := readBody(resp.Body, 4096)
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w (qBittorrent blocked this address after too many failed sign-ins; wait or restart it)", ErrAuth)
	case resp.StatusCode != http.StatusOK:
		return clientErr("qBittorrent", resp)
	case strings.TrimSpace(string(body)) != "Ok.":
		return ErrAuth
	}
	q.loggedIn = true
	return nil
}

// call sends one API request, signing in first and once more after a 403
// (the session expired or qBittorrent restarted).
func (q *qbittorrent) call(ctx context.Context, method, p string, body []byte, ctype string) ([]byte, int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for try := 0; try < 2; try++ {
		if !q.loggedIn {
			if err := q.login(ctx); err != nil {
				return nil, 0, err
			}
		}
		var rd *bytes.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		var req *http.Request
		var err error
		if rd != nil {
			req, err = http.NewRequestWithContext(ctx, method, q.endpoint(p), rd)
		} else {
			req, err = http.NewRequestWithContext(ctx, method, q.endpoint(p), nil)
		}
		if err != nil {
			return nil, 0, err
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		req.Header.Set("Referer", q.origin())
		req.Header.Set("Origin", q.origin())
		resp, err := q.hc.Do(req)
		if err != nil {
			return nil, 0, fmt.Errorf("qBittorrent is not reachable at %s: %w", q.origin(), err)
		}
		b, rerr := readBody(resp.Body, maxAnswer)
		resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden {
			q.loggedIn = false
			continue
		}
		if rerr != nil {
			return nil, resp.StatusCode, rerr
		}
		return b, resp.StatusCode, nil
	}
	return nil, http.StatusForbidden, ErrAuth
}

func (q *qbittorrent) form(ctx context.Context, p string, v url.Values) ([]byte, int, error) {
	return q.call(ctx, http.MethodPost, p, []byte(v.Encode()), "application/x-www-form-urlencoded")
}

func (q *qbittorrent) Check(ctx context.Context) error {
	_, code, err := q.call(ctx, http.MethodGet, "app/version", nil, "")
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("qBittorrent answered %d to app/version", code)
	}
	return nil
}

func (q *qbittorrent) Add(ctx context.Context, src Source, dir string) (string, error) {
	hash, err := src.Hash()
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if src.Magnet != "" {
		mw.WriteField("urls", src.Magnet)
	} else {
		fw, err := mw.CreateFormFile("torrents", hash+".torrent")
		if err != nil {
			return "", err
		}
		fw.Write(src.Torrent)
	}
	mw.WriteField("savepath", dir)
	mw.Close()
	body, code, err := q.call(ctx, http.MethodPost, "torrents/add", buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		return "", err
	}
	switch {
	case code == http.StatusUnsupportedMediaType:
		return "", fmt.Errorf("qBittorrent says the torrent is not valid")
	case code == http.StatusOK && !strings.Contains(string(body), "Fails"):
		return hash, nil
	case code == http.StatusOK || code == http.StatusConflict:
		// "Fails." also means "already added".
		if _, err := q.Status(ctx, hash); err == nil {
			return hash, nil
		}
		return "", fmt.Errorf("qBittorrent refused the torrent")
	}
	return "", fmt.Errorf("qBittorrent answered %d to torrents/add", code)
}

type qbInfo struct {
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	Size       int64   `json:"size"`
	Completed  int64   `json:"completed"`
	AmountLeft int64   `json:"amount_left"`
	DLSpeed    int64   `json:"dlspeed"`
	NumSeeds   int     `json:"num_seeds"`
	NumLeechs  int     `json:"num_leechs"`
	Ratio      float64 `json:"ratio"`
}

func (q *qbittorrent) Status(ctx context.Context, hash string) (*Progress, error) {
	body, code, err := q.call(ctx, http.MethodGet, "torrents/info?hashes="+url.QueryEscape(hash), nil, "")
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("qBittorrent answered %d to torrents/info", code)
	}
	var list []qbInfo
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("qBittorrent sent an unexpected answer: %v", err)
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	t := list[0]
	p := &Progress{Name: t.Name, Done: t.Completed, Total: t.Size, Peers: t.NumSeeds + t.NumLeechs, Ratio: t.Ratio, Speed: t.DLSpeed}
	switch t.State {
	case "metaDL", "forcedMetaDL":
		p.State, p.Total = StateMetadata, 0
	case "error", "missingFiles":
		p.State, p.Error = StateError, "qBittorrent reports "+t.State
	case "uploading", "forcedUP":
		p.State = StateSeeding
	case "pausedUP", "stoppedUP", "queuedUP", "stalledUP":
		p.State = StateComplete
	case "checkingUP", "checkingDL", "checkingResumeData", "allocating", "moving":
		p.State = StateChecking
	case "pausedDL", "stoppedDL":
		p.State = StatePaused
	case "queuedDL":
		p.State = StateQueued
	case "stalledDL":
		p.State = StateStalled
	default:
		p.State = StateDownloading
	}
	p.Complete = p.State != StateMetadata && p.State != StateChecking && p.State != StateError && t.Size > 0 && (t.Progress >= 1 || t.AmountLeft == 0)
	if p.Complete && p.State != StateSeeding {
		p.State = StateComplete
	}
	return p, nil
}

func (q *qbittorrent) Files(ctx context.Context, hash string) ([]File, error) {
	body, code, err := q.call(ctx, http.MethodGet, "torrents/files?hash="+url.QueryEscape(hash), nil, "")
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("qBittorrent answered %d to torrents/files", code)
	}
	var list []struct {
		Name     string  `json:"name"`
		Size     int64   `json:"size"`
		Progress float64 `json:"progress"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("qBittorrent sent an unexpected answer: %v", err)
	}
	out := make([]File, 0, len(list))
	for _, f := range list {
		out = append(out, File{Path: f.Name, Size: f.Size, Done: int64(f.Progress * float64(f.Size))})
	}
	return out, nil
}

// action calls the qBittorrent 5 name, then the 4.x name if it is unknown.
func (q *qbittorrent) action(ctx context.Context, names [2]string, hash string) error {
	for _, n := range names {
		_, code, err := q.form(ctx, "torrents/"+n, url.Values{"hashes": {hash}})
		if err != nil {
			return err
		}
		if code == http.StatusNotFound {
			continue
		}
		if code != http.StatusOK {
			return fmt.Errorf("qBittorrent answered %d to torrents/%s", code, n)
		}
		return nil
	}
	return fmt.Errorf("qBittorrent doesn't know torrents/%s", names[1])
}

func (q *qbittorrent) Pause(ctx context.Context, hash string) error {
	return q.action(ctx, [2]string{"stop", "pause"}, hash)
}

func (q *qbittorrent) Resume(ctx context.Context, hash string) error {
	return q.action(ctx, [2]string{"start", "resume"}, hash)
}

func (q *qbittorrent) Remove(ctx context.Context, hash string, deleteData bool) error {
	_, code, err := q.form(ctx, "torrents/delete", url.Values{"hashes": {hash}, "deleteFiles": {fmt.Sprint(deleteData)}})
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("qBittorrent answered %d to torrents/delete", code)
	}
	return nil
}
