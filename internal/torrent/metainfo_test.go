package torrent

import (
	"bytes"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func pieces(n int) string { return strings.Repeat("x", 20*n) }

// singleFile builds a one-file torrent.
func singleFile() (Dict, Dict) {
	info := Dict{"name": "ubuntu.iso", "length": int64(3 << 20), "piece length": int64(1 << 18), "pieces": pieces(12)}
	return Dict{"announce": "http://tracker.example/announce", "info": info}, info
}

func multiFile() (Dict, Dict) {
	info := Dict{
		"name": "album", "piece length": int64(1 << 16), "pieces": pieces(3), "private": int64(1),
		"files": List{
			Dict{"length": int64(100), "path": List{"cd1", "01.flac"}},
			Dict{"length": int64(250), "path": List{"cover.jpg"}},
		},
	}
	return Dict{
		"announce":      "udp://a.example:80",
		"announce-list": List{List{"udp://a.example:80", "udp://b.example:80"}, List{"https://c.example/announce"}},
		"info":          info,
	}, info
}

func TestParseSingleFile(t *testing.T) {
	top, info := singleFile()
	b := Encode(top)
	m, err := ParseTorrent(b)
	if err != nil {
		t.Fatal(err)
	}
	// The info-hash is the SHA-1 of the bencoded info dictionary.
	want := sha1.Sum(Encode(info))
	if m.InfoHash != hex.EncodeToString(want[:]) {
		t.Fatalf("info-hash %s, want %x", m.InfoHash, want)
	}
	if m.Name != "ubuntu.iso" || m.TotalSize != 3<<20 || m.PieceLength != 1<<18 || m.Private || len(m.Files) != 1 || m.Files[0].Path != "ubuntu.iso" {
		t.Fatalf("%+v", m)
	}
	if len(m.Trackers) != 1 {
		t.Fatalf("trackers %v", m.Trackers)
	}
}

func TestParseMultiFile(t *testing.T) {
	top, info := multiFile()
	m, err := ParseTorrent(Encode(top))
	if err != nil {
		t.Fatal(err)
	}
	want := sha1.Sum(Encode(info))
	if m.InfoHash != hex.EncodeToString(want[:]) {
		t.Fatal("info-hash")
	}
	if !m.Private || m.TotalSize != 350 || len(m.Files) != 2 || m.Files[0].Path != "cd1/01.flac" || m.Files[1].Size != 250 {
		t.Fatalf("%+v", m)
	}
	if strings.Join(m.Trackers, " ") != "udp://a.example:80 udp://b.example:80 https://c.example/announce" {
		t.Fatalf("trackers %v", m.Trackers)
	}
}

// A known info-hash, computed independently: the info dictionary
// d6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:<20 x 'a'>e.
func TestKnownInfoHash(t *testing.T) {
	info := "d6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:" + strings.Repeat("a", 20) + "e"
	b := []byte("d4:info" + info + "e")
	m, err := ParseTorrent(b)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte(info))
	if m.InfoHash != hex.EncodeToString(sum[:]) {
		t.Fatal("info-hash differs from SHA-1 of the raw info bytes")
	}
}

func TestHybridAndV2(t *testing.T) {
	top, info := singleFile()
	info["meta version"] = int64(2)
	info["file tree"] = Dict{}
	m, err := ParseTorrent(Encode(top))
	if err != nil || !m.Hybrid {
		t.Fatalf("hybrid: %v %+v", err, m)
	}
	delete(info, "pieces")
	if _, err := ParseTorrent(Encode(top)); !errors.Is(err, ErrV2Only) {
		t.Fatalf("v2-only: %v", err)
	}
}

func TestRejectsMalformed(t *testing.T) {
	top, info := multiFile()
	cases := map[string][]byte{
		"empty":         nil,
		"not dict":      []byte("i3e"),
		"trailing":      append(Encode(top), 'x'),
		"unterminated":  []byte("d4:infod"),
		"leading zero":  []byte("i03e"),
		"neg zero":      []byte("i-0e"),
		"huge string":   []byte("99999999999:x"),
		"bad len":       []byte("5:ab"),
		"unsorted keys": []byte("d1:bi1e1:ai1ee"),
		"dup keys":      []byte("d1:ai1e1:ai1ee"),
		"int key":       []byte("di1ei1ee"),
		"no info":       Encode(Dict{"announce": "x"}),
		"deep":          []byte(strings.Repeat("l", 100) + strings.Repeat("e", 100)),
		"too big":       bytes.Repeat([]byte("0"), MaxTorrentSize+1),
		"long int":      []byte("i" + strings.Repeat("9", 30) + "e"),
	}
	for name, b := range cases {
		if _, err := ParseTorrent(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Unsafe paths: a buggy client could write outside the save folder.
	for _, p := range []List{{".."}, {"a", "..", "b"}, {"/etc"}, {`a\b`}} {
		info["files"] = List{Dict{"length": int64(1), "path": p}}
		if _, err := ParseTorrent(Encode(top)); err == nil {
			t.Errorf("path %v accepted", p)
		}
	}
	info["files"] = List{Dict{"length": int64(-1), "path": List{"a"}}}
	if _, err := ParseTorrent(Encode(top)); err == nil {
		t.Error("negative length accepted")
	}
	info["files"] = List{Dict{"length": int64(1) << 62, "path": List{"a"}}, Dict{"length": int64(1) << 62, "path": List{"b"}}}
	if _, err := ParseTorrent(Encode(top)); err == nil {
		t.Error("overflowing total accepted")
	}
	info["files"] = List{Dict{"length": int64(1), "path": List{"a"}}}
	info["pieces"] = "short"
	if _, err := ParseTorrent(Encode(top)); err == nil {
		t.Error("bad pieces accepted")
	}
}

func TestMagnet(t *testing.T) {
	hexHash := "c12fe1c06bba254a9dc9f519b335aa7c1367a88a"
	raw, _ := hex.DecodeString(hexHash)
	b32 := base32.StdEncoding.EncodeToString(raw)
	for _, s := range []string{
		"magnet:?xt=urn:btih:" + strings.ToUpper(hexHash) + "&dn=Some+Name&tr=udp%3A%2F%2Ft.example%3A80",
		"MAGNET:?dn=Some%20Name&xt=urn:btih:" + b32 + "&tr=udp://t.example:80",
		"magnet:?xt=urn:btih:" + strings.ToLower(b32) + "&dn=Some Name&tr=udp://t.example:80",
	} {
		m, err := ParseMagnet(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if m.InfoHash != hexHash || m.Name != "Some Name" || len(m.Trackers) != 1 || m.Trackers[0] != "udp://t.example:80" {
			t.Fatalf("%s: %+v", s, m)
		}
		if !IsMagnet(s) {
			t.Fatal("IsMagnet")
		}
		again, err := ParseMagnet(m.String())
		if err != nil || again.InfoHash != hexHash || again.Name != m.Name {
			t.Fatalf("round trip: %v %+v", err, again)
		}
	}
	for _, s := range []string{
		"magnet:?dn=x",
		"magnet:?xt=urn:btih:zz",
		"magnet:?xt=urn:btih:" + strings.Repeat("g", 40),
		"magnet:?xt=urn:sha1:abc",
		"http://example.com/?xt=urn:btih:" + hexHash,
		"magnet:?xt=urn:btih:" + hexHash + "&dn=a\nb",
		"magnet:?xt=urn:btih:" + hexHash + strings.Repeat("&tr=x", MaxMagnetLen/5),
	} {
		if _, err := ParseMagnet(s); err == nil {
			t.Errorf("accepted %q", s[:min(len(s), 60)])
		}
	}
	if _, err := ParseMagnet("magnet:?xt=urn:btmh:1220" + strings.Repeat("a", 64)); !errors.Is(err, ErrV2Only) {
		t.Errorf("btmh only: %v", err)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	top, _ := multiFile()
	v, err := Decode(Encode(top))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Encode(v), Encode(top)) {
		t.Fatal("round trip changed the bytes")
	}
}

// FuzzBencode: no input may panic, hang or allocate without bound; a
// decoded value re-encodes to exactly the input (bencode is canonical).
func FuzzBencode(f *testing.F) {
	top, _ := multiFile()
	f.Add(Encode(top))
	s, _ := singleFile()
	f.Add(Encode(s))
	f.Add([]byte("d1:ai-5e1:bl1:xi0eee"))
	f.Add([]byte("llllllee"))
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := Decode(b)
		if err == nil && !bytes.Equal(Encode(v), b) {
			t.Fatalf("decode/encode differs for %q", b)
		}
		ParseTorrent(b)
	})
}

// Control characters (e.g. ESC sequences that would drive the terminal
// when `rdl probe` prints the name) are refused in names, paths and
// magnet fields; trackers with them are dropped; two different btih
// values in one magnet are refused instead of the last one winning.
func TestControlCharsAndConflictingXT(t *testing.T) {
	for _, n := range []string{"evil\x1b[2Jname", "a\x7fb", "a\u009bb"} {
		top, info := singleFile()
		info["name"] = n
		if _, err := ParseTorrent(Encode(top)); err == nil {
			t.Errorf("name %q accepted", n)
		}
		top, info = multiFile()
		info["files"] = List{Dict{"length": int64(1), "path": List{n}}}
		if _, err := ParseTorrent(Encode(top)); err == nil {
			t.Errorf("path %q accepted", n)
		}
	}
	top, _ := singleFile()
	top["announce"] = "http://t.example/\x1b]0;x\x07"
	top["announce-list"] = List{List{"udp://ok.example:80"}}
	m, err := ParseTorrent(Encode(top))
	if err != nil || len(m.Trackers) != 1 || m.Trackers[0] != "udp://ok.example:80" {
		t.Fatalf("trackers: %v %v", err, m)
	}

	h1 := "c12fe1c06bba254a9dc9f519b335aa7c1367a88a"
	h2 := "0000000000000000000000000000000000000001"
	for _, s := range []string{
		"magnet:?xt=urn:btih:" + h1 + "&dn=a%1B%5B2Jb",
		"magnet:?xt=urn:btih:" + h1 + "&dn=a%0Ab",
		"magnet:?xt=urn:btih:" + h1 + "&tr=udp%3A%2F%2Fx%1B",
		"magnet:?xt=urn:btih:" + h1 + "&xt=urn:btih:" + h2,
	} {
		if _, err := ParseMagnet(s); !errors.Is(err, ErrMagnet) {
			t.Errorf("%s: %v", s, err)
		}
	}
	// The same hash twice (hex and upper-case hex) is fine.
	if m, err := ParseMagnet("magnet:?xt=urn:btih:" + h1 + "&xt=urn:btih:" + strings.ToUpper(h1)); err != nil || m.InfoHash != h1 {
		t.Errorf("same hash twice: %v", err)
	}
}

func TestColonInPathPart(t *testing.T) {
	top, info := singleFile()
	delete(info, "length")
	info["files"] = List{Dict{"length": int64(1), "path": List{"Chapter 1: Intro.mp3"}}}
	defer func(v bool) { colonBanned = v }(colonBanned)
	colonBanned = false
	if _, err := ParseTorrent(Encode(top)); err != nil {
		t.Errorf("colon refused off Windows: %v", err)
	}
	colonBanned = true
	if _, err := ParseTorrent(Encode(top)); err == nil {
		t.Error("colon accepted on Windows rules")
	}
}
