//go:build linux

package netbind

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// bindSocket pins the socket with SO_BINDTODEVICE (needs CAP_NET_RAW on kernels < 5.7).
func bindSocket(c syscall.RawConn, name string, _ int, _ bool) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, name)
	}); err != nil {
		return err
	}
	return serr
}
