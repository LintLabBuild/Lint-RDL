package netif

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

// Linux route flags.
const (
	rtfUp     = 0x0001
	rtfReject = 0x0200
)

// parseProcRoute reads /proc/net/route and returns the adapters with an
// IPv4 default route, and their gateway.
func parseProcRoute(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue // header
		}
		f := strings.Fields(sc.Text())
		if len(f) < 8 {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		if f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		out[f[0]] = hexIPv4LE(f[2])
	}
	return out
}

// hexIPv4LE turns /proc's little-endian hex address into dotted form.
func hexIPv4LE(h string) string {
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil || v == 0 {
		return ""
	}
	return strconv.Itoa(int(v&0xff)) + "." + strconv.Itoa(int(v>>8&0xff)) + "." + strconv.Itoa(int(v>>16&0xff)) + "." + strconv.Itoa(int(v>>24&0xff))
}

// parseProcIPv6Route reads /proc/net/ipv6_route and returns the adapters
// with an IPv6 default route (::/0, up, not a reject route).
func parseProcIPv6Route(r io.Reader) map[string]bool {
	out := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			continue
		}
		if f[0] != strings.Repeat("0", 32) || f[1] != "00" {
			continue
		}
		flags, err := strconv.ParseUint(f[8], 16, 32)
		if err != nil || flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		if f[9] == "lo" {
			continue
		}
		out[f[9]] = true
	}
	return out
}
