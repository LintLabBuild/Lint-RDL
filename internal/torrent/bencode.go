// Package torrent hands magnet links and .torrent files to the torrent
// client the user already runs (qBittorrent, Transmission, aria2) through
// that client's own remote-control API, and reads .torrent files and
// magnet links so rdl can show what they contain before anything starts.
//
// rdl has no BitTorrent engine: it never connects to peers or trackers,
// never checks piece hashes and never reads the downloaded files. The
// client does all of that under its own settings, including seeding.
package torrent

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
)

// Limits for untrusted bencode input.
const (
	// MaxTorrentSize is the largest .torrent file rdl reads.
	MaxTorrentSize = 10 << 20
	// maxDepth is how deeply lists and dictionaries may nest.
	maxDepth = 64
	// maxItems caps the number of values in one file (each list item,
	// dictionary key and value counts).
	maxItems = 2_000_000
)

// ErrBencode marks input that is not valid bencode (or breaks a limit).
var ErrBencode = errors.New("not a valid .torrent file")

// Dict is a decoded bencode dictionary. Keys are byte strings.
type Dict map[string]any

// List is a decoded bencode list.
type List []any

// Values are int64, string, List or Dict.

type decoder struct {
	b     []byte
	pos   int
	items int
	// infoStart/infoEnd record the raw bytes of the top-level "info"
	// value (the info-hash is the SHA-1 of exactly these bytes).
	infoStart, infoEnd int
}

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBencode, fmt.Sprintf(format, a...))
}

// Decode parses one bencoded value that must fill all of b.
func Decode(b []byte) (any, error) {
	v, _, err := decode(b)
	return v, err
}

// decode also returns the byte range of the top-level dictionary's "info"
// value (0, 0 if there is none).
func decode(b []byte) (any, [2]int, error) {
	if len(b) > MaxTorrentSize {
		return nil, [2]int{}, bad("larger than %d MB", MaxTorrentSize>>20)
	}
	d := &decoder{b: b}
	v, err := d.value(0)
	if err != nil {
		return nil, [2]int{}, err
	}
	if d.pos != len(b) {
		return nil, [2]int{}, bad("extra data after the end")
	}
	return v, [2]int{d.infoStart, d.infoEnd}, nil
}

func (d *decoder) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, bad("nested too deeply")
	}
	d.items++
	if d.items > maxItems {
		return nil, bad("too many values")
	}
	if d.pos >= len(d.b) {
		return nil, bad("unexpected end")
	}
	switch c := d.b[d.pos]; {
	case c == 'i':
		return d.integer()
	case c >= '0' && c <= '9':
		return d.str()
	case c == 'l':
		d.pos++
		var l List
		for {
			if d.pos >= len(d.b) {
				return nil, bad("unterminated list")
			}
			if d.b[d.pos] == 'e' {
				d.pos++
				return l, nil
			}
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
	case c == 'd':
		d.pos++
		m := Dict{}
		last := ""
		first := true
		for {
			if d.pos >= len(d.b) {
				return nil, bad("unterminated dictionary")
			}
			if d.b[d.pos] == 'e' {
				d.pos++
				return m, nil
			}
			if c := d.b[d.pos]; c < '0' || c > '9' {
				return nil, bad("dictionary key is not a string")
			}
			k, err := d.str()
			if err != nil {
				return nil, err
			}
			if !first && k <= last {
				return nil, bad("dictionary keys out of order or repeated")
			}
			first, last = false, k
			start := d.pos
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			if depth == 0 && k == "info" {
				d.infoStart, d.infoEnd = start, d.pos
			}
			m[k] = v
		}
	}
	return nil, bad("unexpected byte %q", d.b[d.pos])
}

func (d *decoder) integer() (int64, error) {
	d.pos++ // 'i'
	end := d.pos
	for end < len(d.b) && d.b[end] != 'e' {
		end++
		if end-d.pos > 20 {
			return 0, bad("integer too long")
		}
	}
	if end >= len(d.b) {
		return 0, bad("unterminated integer")
	}
	s := string(d.b[d.pos:end])
	if s == "" || s == "-" || s == "-0" || (len(s) > 1 && s[0] == '0') || (len(s) > 2 && s[0] == '-' && s[1] == '0') {
		return 0, bad("malformed integer %q", s)
	}
	for i, c := range s {
		if (c < '0' || c > '9') && !(i == 0 && c == '-') {
			return 0, bad("malformed integer %q", s)
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, bad("malformed integer %q", s)
	}
	d.pos = end + 1
	return n, nil
}

func (d *decoder) str() (string, error) {
	colon := d.pos
	for colon < len(d.b) && d.b[colon] != ':' {
		if c := d.b[colon]; c < '0' || c > '9' {
			return "", bad("malformed string length")
		}
		colon++
		if colon-d.pos > 10 {
			return "", bad("string length too long")
		}
	}
	if colon >= len(d.b) || colon == d.pos {
		return "", bad("malformed string length")
	}
	ls := string(d.b[d.pos:colon])
	if len(ls) > 1 && ls[0] == '0' {
		return "", bad("malformed string length")
	}
	n, err := strconv.Atoi(ls)
	if err != nil || n < 0 || n > len(d.b)-colon-1 {
		return "", bad("string runs past the end")
	}
	s := string(d.b[colon+1 : colon+1+n])
	d.pos = colon + 1 + n
	return s, nil
}

// Encode writes v (int, int64, string, []byte, List, []any, Dict,
// map[string]any) as bencode. Tests and the fake clients use it to build
// .torrent files.
func Encode(v any) []byte {
	var out []byte
	var enc func(v any)
	enc = func(v any) {
		switch x := v.(type) {
		case int:
			out = append(out, 'i')
			out = strconv.AppendInt(out, int64(x), 10)
			out = append(out, 'e')
		case int64:
			out = append(out, 'i')
			out = strconv.AppendInt(out, x, 10)
			out = append(out, 'e')
		case string:
			out = strconv.AppendInt(out, int64(len(x)), 10)
			out = append(out, ':')
			out = append(out, x...)
		case []byte:
			enc(string(x))
		case List:
			enc([]any(x))
		case []any:
			out = append(out, 'l')
			for _, e := range x {
				enc(e)
			}
			out = append(out, 'e')
		case Dict:
			enc(map[string]any(x))
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out = append(out, 'd')
			for _, k := range keys {
				enc(k)
				enc(x[k])
			}
			out = append(out, 'e')
		default:
			panic(fmt.Sprintf("bencode: can't encode %T", v))
		}
	}
	enc(v)
	return out
}
