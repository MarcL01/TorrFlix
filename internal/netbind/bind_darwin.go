//go:build darwin

package netbind

import (
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	ipBoundIf   = 25  // IP_BOUND_IF
	ipv6BoundIf = 125 // IPV6_BOUND_IF
)

// bindSocket pins the socket with IP_BOUND_IF / IPV6_BOUND_IF.
func bindSocket(c syscall.RawConn, _ string, index int, v6 bool) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		if v6 {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, ipv6BoundIf, index)
		} else {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, ipBoundIf, index)
		}
	}); err != nil {
		return err
	}
	return serr
}
