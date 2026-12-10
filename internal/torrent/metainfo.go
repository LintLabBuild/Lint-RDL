package torrent

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
)

// colonBanned: ':' in a path part is refused on Windows (NTFS alternate
// data streams) but is a normal character on Linux and macOS. A variable
// so tests can cover both.
var colonBanned = runtime.GOOS == "windows"

// File is one file inside a torrent.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Done is the bytes the client has (only in Client.Files answers).
	Done int64 `json:"done,omitempty"`
}

// Meta is what a .torrent file says, read by rdl itself before anything
// starts.
type Meta struct {
	Name        string   `json:"name"`
	InfoHash    string   `json:"info_hash"` // v1 info-hash, 40 lower-case hex
	Files       []File   `json:"files"`
	TotalSize   int64    `json:"total_size"`
	PieceLength int64    `json:"piece_length"`
	Private     bool     `json:"private,omitempty"`
	Trackers    []string `json:"trackers,omitempty"`
	// Hybrid: the torrent also has BitTorrent v2 data. rdl uses its v1
	// info-hash; the client handles both.
	Hybrid bool `json:"hybrid,omitempty"`
}

// ErrV2Only is returned for BitTorrent v2-only torrents and magnets.
var ErrV2Only = errors.New("v2-only torrents (BitTorrent v2 without a v1 info-hash) are not supported yet; add it in your client directly")

const maxTrackers = 200

// ParseTorrent reads a .torrent file. Size, nesting and value counts are
// limited, every file path is checked (no "..", no absolute paths), and
// the info-hash is the SHA-1 of the bencoded info dictionary exactly as
// it appears in the file.
func ParseTorrent(b []byte) (*Meta, error) {
	v, span, err := decode(b)
	if err != nil {
		return nil, err
	}
	top, ok := v.(Dict)
	if !ok {
		return nil, bad("not a dictionary")
	}
	info, ok := top["info"].(Dict)
	if !ok || span[1] <= span[0] {
		return nil, bad("no info dictionary")
	}
	m := &Meta{}
	sum := sha1.Sum(b[span[0]:span[1]])
	m.InfoHash = hex.EncodeToString(sum[:])

	if mv, _ := info["meta version"].(int64); mv == 2 {
		if _, ok := info["pieces"]; !ok {
			return nil, ErrV2Only
		}
		m.Hybrid = true
	}
	name, _ := info["name.utf-8"].(string)
	if name == "" {
		name, _ = info["name"].(string)
	}
	if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." || hasControl(name) || (colonBanned && strings.Contains(name, ":")) {
		return nil, bad("missing or unsafe name")
	}
	m.Name = name
	pl, _ := info["piece length"].(int64)
	if pl <= 0 {
		return nil, bad("missing piece length")
	}
	m.PieceLength = pl
	pieces, _ := info["pieces"].(string)
	if len(pieces) == 0 || len(pieces)%20 != 0 {
		return nil, bad("pieces must be a non-empty multiple of 20 bytes")
	}
	if p, _ := info["private"].(int64); p == 1 {
		m.Private = true
	}

	if files, ok := info["files"].(List); ok {
		if _, single := info["length"]; single {
			return nil, bad("both length and files")
		}
		if len(files) == 0 {
			return nil, bad("empty file list")
		}
		for _, fv := range files {
			fd, ok := fv.(Dict)
			if !ok {
				return nil, bad("file entry is not a dictionary")
			}
			size, ok := fd["length"].(int64)
			if !ok || size < 0 {
				return nil, bad("file has no valid length")
			}
			pl, ok := fd["path.utf-8"].(List)
			if !ok {
				pl, ok = fd["path"].(List)
			}
			if !ok || len(pl) == 0 {
				return nil, bad("file has no path")
			}
			var parts []string
			for _, pv := range pl {
				s, ok := pv.(string)
				if !ok {
					return nil, bad("file path part is not a string")
				}
				if s == "" && len(pl) > 1 {
					continue
				}
				if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\\x00") || (colonBanned && strings.Contains(s, ":")) || hasControl(s) {
					return nil, bad("unsafe file path %q", s)
				}
				parts = append(parts, s)
			}
			if err := m.addFile(strings.Join(parts, "/"), size); err != nil {
				return nil, err
			}
		}
	} else {
		size, ok := info["length"].(int64)
		if !ok || size < 0 {
			return nil, bad("no length and no files")
		}
		if err := m.addFile(name, size); err != nil {
			return nil, err
		}
	}

	addTr := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || hasControl(s) || len(m.Trackers) >= maxTrackers {
			return
		}
		for _, t := range m.Trackers {
			if t == s {
				return
			}
		}
		m.Trackers = append(m.Trackers, s)
	}
	if a, ok := top["announce"].(string); ok {
		addTr(a)
	}
	if al, ok := top["announce-list"].(List); ok {
		for _, tier := range al {
			if tl, ok := tier.(List); ok {
				for _, t := range tl {
					if s, ok := t.(string); ok {
						addTr(s)
					}
				}
			}
		}
	}
	return m, nil
}

func (m *Meta) addFile(path string, size int64) error {
	if m.TotalSize > 1<<62-size {
		return bad("total size overflows")
	}
	m.TotalSize += size
	m.Files = append(m.Files, File{Path: path, Size: size})
	return nil
}

// Magnet is a parsed magnet link.
type Magnet struct {
	InfoHash string   `json:"info_hash"` // 40 lower-case hex
	Name     string   `json:"name,omitempty"`
	Trackers []string `json:"trackers,omitempty"`
}

// MaxMagnetLen caps magnet links.
const MaxMagnetLen = 16 << 10

// ErrMagnet marks a magnet link rdl can't use.
var ErrMagnet = errors.New("not a usable magnet link")

// IsMagnet reports whether s starts like a magnet link.
func IsMagnet(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "magnet:")
}

// ParseMagnet reads xt (urn:btih, hex or base32), dn and tr.
func ParseMagnet(s string) (*Magnet, error) {
	s = strings.TrimSpace(s)
	if len(s) > MaxMagnetLen {
		return nil, fmt.Errorf("%w: too long", ErrMagnet)
	}
	if strings.ContainsAny(s, "\x00\r\n\t") {
		return nil, fmt.Errorf("%w: control characters", ErrMagnet)
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return nil, fmt.Errorf("%w: must start with magnet:?", ErrMagnet)
	}
	raw := u.RawQuery
	if raw == "" && strings.HasPrefix(u.Opaque, "?") {
		raw = u.Opaque[1:]
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMagnet, err)
	}
	m := &Magnet{}
	v2 := false
	for _, xt := range q["xt"] {
		lx := strings.ToLower(xt)
		switch {
		case strings.HasPrefix(lx, "urn:btih:"):
			h := xt[len("urn:btih:"):]
			switch len(h) {
			case 40:
				b, err := hex.DecodeString(h)
				if err != nil {
					return nil, fmt.Errorf("%w: bad hex info-hash", ErrMagnet)
				}
				h = hex.EncodeToString(b)
			case 32:
				b, err := base32.StdEncoding.DecodeString(strings.ToUpper(h))
				if err != nil {
					return nil, fmt.Errorf("%w: bad base32 info-hash", ErrMagnet)
				}
				h = hex.EncodeToString(b)
			default:
				return nil, fmt.Errorf("%w: info-hash must be 40 hex or 32 base32 characters", ErrMagnet)
			}
			if m.InfoHash != "" && m.InfoHash != h {
				return nil, fmt.Errorf("%w: two different info-hashes", ErrMagnet)
			}
			m.InfoHash = h
		case strings.HasPrefix(lx, "urn:btmh:"):
			v2 = true
		}
	}
	if m.InfoHash == "" {
		if v2 {
			return nil, ErrV2Only
		}
		return nil, fmt.Errorf("%w: no xt=urn:btih:<info-hash>", ErrMagnet)
	}
	m.Name = strings.TrimSpace(q.Get("dn"))
	if hasControl(m.Name) {
		return nil, fmt.Errorf("%w: control characters in the name", ErrMagnet)
	}
	for _, tr := range q["tr"] {
		if hasControl(tr) {
			return nil, fmt.Errorf("%w: control characters in a tracker", ErrMagnet)
		}
		if tr = strings.TrimSpace(tr); tr != "" && len(m.Trackers) < maxTrackers {
			m.Trackers = append(m.Trackers, tr)
		}
	}
	return m, nil
}

// String rebuilds a clean magnet link (xt, dn, tr only).
func (m *Magnet) String() string {
	v := url.Values{}
	if m.Name != "" {
		v.Set("dn", m.Name)
	}
	for _, t := range m.Trackers {
		v.Add("tr", t)
	}
	s := "magnet:?xt=urn:btih:" + m.InfoHash
	if e := v.Encode(); e != "" {
		s += "&" + e
	}
	return s
}

// ValidHash reports whether h is a 40-character lower-case hex info-hash.
func ValidHash(h string) bool {
	if len(h) != 40 {
		return false
	}
	for _, c := range h {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// hasControl reports control characters (C0, DEL, C1), which have no
// place in names or tracker addresses and could drive a terminal when
// rdl prints them.
func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return true
		}
	}
	return false
}
