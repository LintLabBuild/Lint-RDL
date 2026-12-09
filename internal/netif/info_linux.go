package netif

import (
	"net"
	"os"
)

func platformInfo(ifs []net.Interface) map[int]osInfo {
	v4 := map[string]string{}
	v6 := map[string]bool{}
	known := false
	if f, err := os.Open("/proc/net/route"); err == nil {
		v4 = parseProcRoute(f)
		f.Close()
		known = true
	}
	if f, err := os.Open("/proc/net/ipv6_route"); err == nil {
		v6 = parseProcIPv6Route(f)
		f.Close()
		known = true
	}
	out := map[int]osInfo{}
	for _, ni := range ifs {
		oi := osInfo{}
		if known {
			oi.defaultRoute = No
			if gw, ok := v4[ni.Name]; ok {
				oi.defaultRoute = Yes
				oi.gateway = gw
			} else if v6[ni.Name] {
				oi.defaultRoute = Yes
			}
		}
		if _, err := os.Stat("/sys/class/net/" + ni.Name + "/tun_flags"); err == nil {
			oi.tunnel = true
		}
		if _, err := os.Stat("/sys/class/net/" + ni.Name + "/wireguard"); err == nil {
			oi.tunnel = true
		}
		out[ni.Index] = oi
	}
	return out
}
