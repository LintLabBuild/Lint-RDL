package netif

import (
	"strings"
	"syscall"
)

// netinet/in.h, netinet6/in6.h
const (
	ipBoundIF   = 25
	ipv6BoundIF = 125
)

// pinSocket uses IP_BOUND_IF / IPV6_BOUND_IF (best effort on macOS).
func pinSocket(fd uintptr, network string, it Iface) error {
	if strings.HasSuffix(network, "6") {
		return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, ipv6BoundIF, it.Index)
	}
	return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipBoundIF, it.Index)
}
