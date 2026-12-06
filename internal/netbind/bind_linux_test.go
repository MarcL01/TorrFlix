//go:build linux

package netbind

import (
	"net"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// The Control func must pin the socket with SO_BINDTODEVICE.
func TestControlSetsBindToDevice(t *testing.T) {
	name := loopbackName(t)
	b := New(name)
	lc := net.ListenConfig{Control: func(network, address string, c syscall.RawConn) error {
		if err := b.Control(network, address, c); err != nil {
			return err
		}
		var got string
		var gerr error
		if err := c.Control(func(fd uintptr) { got, gerr = unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE) }); err != nil {
			return err
		}
		if gerr != nil || got != name {
			t.Errorf("SO_BINDTODEVICE = %q (%v), want %q", got, gerr, name)
		}
		return nil
	}}
	pc, err := lc.ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("SO_BINDTODEVICE not permitted here: %v", err)
	}
	pc.Close()
}
