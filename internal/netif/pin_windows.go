package netif

import (
	"strings"
	"syscall"
)

// ws2ipdef.h
const (
	ipUnicastIF   = 31
	ipv6UnicastIF = 31
)

// pinSocket uses IP_UNICAST_IF (IPv4: the index in network byte order) or
// IPV6_UNICAST_IF (host byte order). No admin rights are needed.
func pinSocket(fd uintptr, network string, it Iface) error {
	h := syscall.Handle(fd)
	if strings.HasSuffix(network, "6") {
		return syscall.SetsockoptInt(h, syscall.IPPROTO_IPV6, ipv6UnicastIF, it.Index)
	}
	return syscall.SetsockoptInt(h, syscall.IPPROTO_IP, ipUnicastIF, int(int32(htonl(uint32(it.Index)))))
}

func htonl(v uint32) uint32 {
	return v>>24 | v>>8&0xff00 | v<<8&0xff0000 | v<<24
}
