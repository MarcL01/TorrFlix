//go:build !linux && !darwin && !windows

package netbind

import "syscall"

// bindSocket is a no-op: on this OS the Binder only binds the local address to the
// interface's IPs (see needsLocalBind).
func bindSocket(syscall.RawConn, string, int, bool) error { return nil }
