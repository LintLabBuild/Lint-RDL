package netif

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseProcRoute(t *testing.T) {
	f, err := os.Open("testdata/route")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := parseProcRoute(f)
	if got["wlan0"] != "192.168.1.1" || got["eth0"] != "10.10.0.1" {
		t.Fatalf("gateways: %v", got)
	}
	if _, ok := got["docker0"]; ok {
		t.Fatal("docker0 has no default route")
	}
	if _, ok := got["bad0"]; ok {
		t.Fatal("reject routes are not default routes")
	}
}

func TestParseProcIPv6Route(t *testing.T) {
	f, err := os.Open("testdata/ipv6_route")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := parseProcIPv6Route(f)
	if !got["usb0"] || got["eth0"] || got["lo"] || len(got) != 1 {
		t.Fatalf("ipv6 defaults: %v", got)
	}
}

// TestListDoesNotCrash runs on every OS in CI (Linux, Windows).
func TestListDoesNotCrash(t *testing.T) {
	ifs, err := List()
	if err != nil {
		t.Fatal(err)
	}
	lo := false
	for _, it := range ifs {
		if it.Name == "" {
			t.Fatalf("adapter without a name: %+v", it)
		}
		if it.Loopback {
			lo = true
			if it.DefaultRoute == Yes {
				t.Fatal("loopback must not count as having a default route")
			}
		}
	}
	if !lo {
		t.Log("no loopback adapter listed")
	}
	t.Logf("%d adapters", len(ifs))
}

func addr(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }

func TestSelect(t *testing.T) {
	all := []Iface{
		{Name: "lo", Index: 1, Up: true, Loopback: true, Addrs: addr("127.0.0.1"), DefaultRoute: No},
		{Name: "eth0", Index: 2, Up: true, Addrs: addr("10.0.0.5"), DefaultRoute: Yes},
		{Name: "wlan0", Index: 3, Up: true, Addrs: addr("192.168.1.20"), DefaultRoute: Yes},
		{Name: "usb0", Index: 4, Up: true, Addrs: addr("192.168.42.7"), DefaultRoute: Yes, Metered: Yes},
		{Name: "wg0", Index: 5, Up: true, Addrs: addr("10.8.0.2"), DefaultRoute: Yes, Tunnel: true},
		{Name: "eth1", Index: 6, Up: false, Addrs: addr("10.1.0.5"), DefaultRoute: Yes},
		{Name: "docker0", Index: 7, Up: true, Addrs: addr("172.17.0.1"), DefaultRoute: No},
	}
	names := func(l []Iface) string {
		var s []string
		for _, i := range l {
			s = append(s, i.Name)
		}
		return strings.Join(s, ",")
	}
	if got, _ := Select(all, ModeOff, nil, true); got != nil {
		t.Fatalf("off: %v", got)
	}
	// While a VPN is up, auto pins nothing: pinning to eth0/wlan0 would
	// send the traffic around the VPN.
	if got, err := Select(all, ModeAuto, nil, true); got != nil || err != nil {
		t.Fatalf("auto with an active VPN must leave routing to the OS: %v %v", names(got), err)
	}
	all[4].Up = false // VPN off
	got, err := Select(all, ModeAuto, nil, true)
	if err != nil || names(got) != "eth0,wlan0" {
		t.Fatalf("auto avoid metered: %v %v", names(got), err)
	}
	got, _ = Select(all, ModeAuto, nil, false)
	if names(got) != "eth0,wlan0,usb0" {
		t.Fatalf("auto allow metered: %v", names(got))
	}
	// A VPN is used only when listed explicitly; missing/down are skipped.
	all[4].Up = true
	got, err = Select(all, ModeAuto, []string{"wg0", "eth1", "nope", "3"}, true)
	if err != nil || names(got) != "wg0,wlan0" {
		t.Fatalf("explicit: %v %v", names(got), err)
	}
	if _, err := Select(all, "", []string{"nope0"}, true); err == nil || !strings.Contains(err.Error(), "nope0 (not found)") {
		t.Fatalf("missing adapter must fail clearly: %v", err)
	}
	// One usable adapter in auto: no pinning (the OS routes as usual).
	if got, _ := Select(all[:2], ModeAuto, nil, true); got != nil {
		t.Fatalf("auto with one adapter: %v", names(got))
	}
}

func TestSourceAddr(t *testing.T) {
	it := Iface{Addrs: []netip.Addr{netip.MustParseAddr("fe80::1"), netip.MustParseAddr("2001:db8::5"), netip.MustParseAddr("169.254.3.3"), netip.MustParseAddr("10.0.0.9")}}
	if it.SourceAddr().String() != "10.0.0.9" {
		t.Fatal(it.SourceAddr())
	}
	it.Addrs = it.Addrs[:3]
	if it.SourceAddr().String() != "2001:db8::5" {
		t.Fatal(it.SourceAddr())
	}
}

func loopback(t *testing.T) Iface {
	t.Helper()
	ifs, err := List()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range ifs {
		if it.Loopback && it.Up {
			for _, a := range it.Addrs {
				if a.Is4() {
					it.Addrs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
					return it
				}
			}
		}
	}
	t.Skip("no IPv4 loopback adapter")
	return Iface{}
}

// dialPinned connects to srv through a dialer pinned to it.
func dialPinned(it Iface, url string, warn func(string)) error {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: Control(it, warn), LocalAddr: LocalAddr(it)}
	cl := &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
	resp, err := cl.Get(url)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// TestPinLoopback pins to the loopback adapter and connects to a local
// server: Linux SO_BINDTODEVICE (or the source-address fallback without
// CAP_NET_RAW), Windows IP_UNICAST_IF, macOS IP_BOUND_IF.
func TestPinLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	it := loopback(t)
	var warned []string
	err := dialPinned(it, srv.URL, func(s string) { warned = append(warned, s) })
	if err != nil {
		t.Fatalf("pinned connection to %s via %s (index %d) failed: %v", srv.URL, it.Name, it.Index, err)
	}
	t.Logf("pinned to %s (index %d); fallback warnings: %d", it.Name, it.Index, len(warned))
}

func TestPinMissingAdapterFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	// No source address, so there is no fallback: the pin itself must fail.
	it := Iface{Name: "rdlnope0", Index: 987654}
	err := dialPinned(it, srv.URL, nil)
	if err == nil {
		t.Fatal("pinning to a missing adapter must fail")
	}
	if !strings.Contains(err.Error(), "rdlnope0") {
		t.Fatalf("error should name the adapter: %v", err)
	}
}
