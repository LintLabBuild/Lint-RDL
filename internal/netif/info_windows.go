package netif

import (
	"net"
	"strings"
	"syscall"
	"unsafe"
)

// Interface types (ipifcons.h).
const (
	ifTypePPP    = 23
	ifTypeTunnel = 131
	ifTypeWWANPP = 243
	ifTypeWWAN2  = 244
)

// platformInfo reads gateways, descriptions and types with
// GetAdaptersInfo (IPv4). Errors leave everything Unknown.
func platformInfo([]net.Interface) map[int]osInfo {
	out := map[int]osInfo{}
	size := uint32(16 << 10)
	var buf []byte
	for i := 0; i < 3; i++ {
		buf = make([]byte, size)
		err := syscall.GetAdaptersInfo((*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != syscall.ERROR_BUFFER_OVERFLOW {
			return out
		}
		buf = nil
	}
	if buf == nil {
		return out
	}
	for ai := (*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0])); ai != nil; ai = ai.Next {
		oi := osInfo{defaultRoute: No, description: cstr(ai.Description[:])}
		for g := &ai.GatewayList; g != nil; g = g.Next {
			if s := cstr(g.IpAddress.String[:]); s != "" && s != "0.0.0.0" {
				oi.defaultRoute = Yes
				oi.gateway = s
				break
			}
		}
		d := strings.ToLower(oi.description)
		if ai.Type == ifTypePPP || ai.Type == ifTypeTunnel || strings.Contains(d, "vpn") || strings.Contains(d, "tap-") ||
			strings.Contains(d, "wireguard") || strings.Contains(d, "tunnel") {
			oi.tunnel = true
		}
		if ai.Type == ifTypeWWANPP || ai.Type == ifTypeWWAN2 || strings.Contains(d, "remote ndis") || strings.Contains(d, "mobile broadband") {
			oi.metered = Yes
		}
		out[int(ai.Index)] = oi
	}
	return out
}

func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
