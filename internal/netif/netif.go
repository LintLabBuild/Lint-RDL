// Package netif lists the computer's network adapters and pins a
// connection to one of them, so one download can use several networks
// (Wi-Fi + Ethernet + a phone hotspot) at once.
//
// Pinning happens in the dialer's Control hook, after the URL policy has
// checked the real socket address: the SSRF check runs on every pinned
// connection too.
package netif

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Tri is yes, no or unknown.
type Tri int

// Tri values.
const (
	Unknown Tri = iota
	Yes
	No
)

func (t Tri) String() string {
	switch t {
	case Yes:
		return "yes"
	case No:
		return "no"
	}
	return "unknown"
}

// MarshalText makes Tri readable in JSON.
func (t Tri) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// Iface is one network adapter.
type Iface struct {
	Name        string       `json:"name"`
	Index       int          `json:"index"`
	Description string       `json:"description,omitempty"`
	Addrs       []netip.Addr `json:"addrs"`
	Up          bool         `json:"up"`
	Loopback    bool         `json:"loopback"`
	// Tunnel: a VPN or tunnel adapter (only used when listed by name).
	Tunnel bool `json:"tunnel"`
	// DefaultRoute: the adapter has a default route (it reaches the
	// internet). Unknown where the OS doesn't tell cheaply (macOS).
	DefaultRoute Tri    `json:"default_route"`
	Gateway      string `json:"gateway,omitempty"`
	// Metered is a hint (phone tethering, mobile broadband), not a promise.
	Metered Tri `json:"metered"`
}

// SourceAddr returns the address used as the connection's source: the
// first usable IPv4 address, else the first global IPv6 address.
func (i Iface) SourceAddr() netip.Addr {
	for _, a := range i.Addrs {
		if a.Is4() && !a.IsLinkLocalUnicast() {
			return a
		}
	}
	for _, a := range i.Addrs {
		if a.Is6() && !a.IsLinkLocalUnicast() && !a.Is4In6() {
			return a
		}
	}
	return netip.Addr{}
}

// String is a one-line label, e.g. "Wi-Fi (192.168.1.20)".
func (i Iface) String() string {
	if a := i.SourceAddr(); a.IsValid() {
		return i.Name + " (" + a.String() + ")"
	}
	return i.Name
}

// osInfo is what the platform adds to net.Interfaces: default routes,
// gateways, descriptions, tunnel and metered hints, keyed by index.
type osInfo struct {
	defaultRoute Tri
	gateway      string
	description  string
	tunnel       bool
	metered      Tri
}

// List returns all adapters, sorted by index. Platform details that can't
// be read are left Unknown rather than failing.
func List() ([]Iface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	info := platformInfo(ifs)
	out := make([]Iface, 0, len(ifs))
	for _, ni := range ifs {
		it := Iface{
			Name: ni.Name, Index: ni.Index,
			Up:       ni.Flags&net.FlagUp != 0,
			Loopback: ni.Flags&net.FlagLoopback != 0,
			Tunnel:   ni.Flags&net.FlagPointToPoint != 0 || tunnelName(ni.Name),
			Metered:  meteredName(ni.Name),
		}
		if addrs, err := ni.Addrs(); err == nil {
			for _, a := range addrs {
				if pn, ok := a.(*net.IPNet); ok {
					if ip, ok := netip.AddrFromSlice(pn.IP); ok {
						it.Addrs = append(it.Addrs, ip.Unmap())
					}
				}
			}
		}
		if oi, ok := info[ni.Index]; ok {
			it.DefaultRoute = oi.defaultRoute
			it.Gateway = oi.gateway
			it.Description = oi.description
			it.Tunnel = it.Tunnel || oi.tunnel
			if oi.metered != Unknown {
				it.Metered = oi.metered
			}
		}
		if it.Loopback {
			it.DefaultRoute = No
		}
		out = append(out, it)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Index < out[b].Index })
	return out, nil
}

var tunnelPrefixes = []string{"tun", "tap", "wg", "ppp", "ipsec", "vti", "zt", "tailscale", "utun", "gif", "stf", "nordlynx", "proton"}

func tunnelName(name string) bool {
	l := strings.ToLower(name)
	for _, p := range tunnelPrefixes {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return strings.Contains(l, "vpn") || strings.Contains(l, "wireguard")
}

// meteredName guesses from the name: mobile broadband and phone
// tethering adapters are usually metered.
func meteredName(name string) Tri {
	l := strings.ToLower(name)
	for _, p := range []string{"wwan", "rmnet", "usb", "rndis", "cellular", "mobile"} {
		if strings.HasPrefix(l, p) || strings.Contains(l, p) {
			return Yes
		}
	}
	return Unknown
}

// Selection modes for the `interfaces` config key.
const (
	ModeOff  = "off"
	ModeAuto = "auto"
)

// Select picks the adapters to spread connections over.
//
//   - mode off (or empty) with no names: nil (the OS routes as usual).
//   - auto: every adapter that is up, not loopback, not a VPN/tunnel, has
//     a default route and an address, and (with avoidMetered) is not a
//     likely metered one. Fewer than two such adapters gives nil: pinning
//     one adapter changes nothing. While a VPN/tunnel adapter is up, auto
//     also gives nil: pinning connections to the physical adapters would
//     route them around the VPN (and show the real address).
//   - names: exactly these adapters (by name or index), VPNs included.
//     Missing or down adapters are skipped (a hotspot was unplugged); if
//     none is left it is an error.
func Select(all []Iface, mode string, names []string, avoidMetered bool) ([]Iface, error) {
	if len(names) > 0 {
		var down []string
		var picked []Iface
		for _, n := range names {
			it, ok := find(all, n)
			switch {
			case !ok:
				down = append(down, n+" (not found)")
			case !it.Up || !it.SourceAddr().IsValid():
				down = append(down, n+" (down or no address)")
			default:
				picked = append(picked, it)
			}
		}
		if len(picked) == 0 {
			return nil, fmt.Errorf("none of the chosen network adapters can be used: %s; `rdl net list` shows the names", strings.Join(down, ", "))
		}
		return picked, nil
	}
	if mode != ModeAuto {
		return nil, nil
	}
	if ActiveTunnel(all) != "" {
		return nil, nil
	}
	var picked []Iface
	for _, it := range all {
		if !it.Up || it.Loopback || it.Tunnel || it.DefaultRoute != Yes || !it.SourceAddr().IsValid() {
			continue
		}
		if avoidMetered && it.Metered == Yes {
			continue
		}
		picked = append(picked, it)
	}
	if len(picked) < 2 {
		return nil, nil
	}
	return picked, nil
}

// ActiveTunnel returns the name of a VPN/tunnel adapter that is up and
// has an address ("" if none). auto pins nothing while one is.
func ActiveTunnel(all []Iface) string {
	for _, it := range all {
		if it.Up && it.Tunnel && !it.Loopback && it.SourceAddr().IsValid() {
			return it.Name
		}
	}
	return ""
}

func find(all []Iface, name string) (Iface, bool) {
	for _, it := range all {
		if strings.EqualFold(it.Name, name) {
			return it, true
		}
	}
	if n, err := strconv.Atoi(name); err == nil {
		for _, it := range all {
			if it.Index == n {
				return it, true
			}
		}
	}
	return Iface{}, false
}

// errNeedCap is returned by pinSocket when the OS refuses to pin without
// a privilege (Linux SO_BINDTODEVICE without CAP_NET_RAW).
var errNeedCap = errors.New("not permitted")

// CapHint is printed once when Linux refuses SO_BINDTODEVICE.
const CapHint = "pinning connections to a network adapter needs CAP_NET_RAW on Linux; rdl falls back to binding the adapter's " +
	"source address (works with per-adapter policy routing, see docs/NETWORK.md). To pin directly, run once: " +
	"sudo setcap cap_net_raw+ep $(command -v rdl)"

var capOnce sync.Once

// pinHook is pinSocket; tests replace it.
var pinHook = pinSocket

// Control returns a dialer Control hook that pins the socket to it.
// Chain it after the URL policy's hook. warn (may be nil) is called at
// most once per process when the OS refuses direct pinning and the
// source-address bind (Dialer.LocalAddr) is used instead.
func Control(it Iface, warn func(string)) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		var perr error
		if err := c.Control(func(fd uintptr) { perr = pinHook(fd, network, it) }); err != nil {
			return err
		}
		if errors.Is(perr, errNeedCap) {
			if it.SourceAddr().IsValid() {
				capOnce.Do(func() {
					if warn != nil {
						warn(CapHint)
					}
				})
				return nil
			}
			return fmt.Errorf("pin connection to network adapter %s: %w (%s)", it.Name, perr, CapHint)
		}
		if perr != nil {
			return fmt.Errorf("pin connection to network adapter %s: %w", it.Name, perr)
		}
		return nil
	}
}

// LocalAddr is the dialer's source address for it (nil if it has none).
func LocalAddr(it Iface) net.Addr {
	a := it.SourceAddr()
	if !a.IsValid() {
		return nil
	}
	return &net.TCPAddr{IP: a.AsSlice()}
}
