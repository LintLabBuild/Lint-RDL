//go:build !linux && !windows

package netif

import "net"

// platformInfo: default routes are not read on this OS (left Unknown), so
// `interfaces: auto` uses no adapter here; list adapters by name instead.
func platformInfo([]net.Interface) map[int]osInfo { return nil }
