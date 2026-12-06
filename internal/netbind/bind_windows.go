//go:build windows

package netbind

import (
	"encoding/binary"
	"syscall"

	"golang.org/x/sys/windows"
)

const unicastIf = 31 // IP_UNICAST_IF and IPV6_UNICAST_IF

// bindSocket sets IP_UNICAST_IF (index in network byte order) / IPV6_UNICAST_IF (host order).
// The Binder additionally binds the local address to the interface IP (best effort, see README).
func bindSocket(c syscall.RawConn, _ string, index int, v6 bool) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		h := windows.Handle(fd)
		if v6 {
			serr = windows.SetsockoptInt(h, windows.IPPROTO_IPV6, unicastIf, index)
			return
		}
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(index))
		serr = windows.SetsockoptInt(h, windows.IPPROTO_IP, unicastIf, int(binary.LittleEndian.Uint32(b[:])))
	}); err != nil {
		return err
	}
	return serr
}
