// Package netbind binds ALL torrent traffic to one network interface (VPN kill switch).
//
// A Binder produces dialers / packet listeners whose sockets are pinned to the interface
// with per-OS socket options, plus a resolver whose DNS traffic is pinned too. A Watcher
// polls the interface; callers suspend the engine while it is down (fail closed: there is
// never a fallback to the default route).
package netbind

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// SystemResolver is the resolver the process had before any binding. Non-torrent HTTP
// clients (Prowlarr, Cinemeta, ...) use it so metadata keeps working independently of the VPN.
var SystemResolver = net.DefaultResolver

// ErrInterfaceDown is returned by every Binder operation while the interface is unavailable.
var ErrInterfaceDown = errors.New("torrent interface is down")

// Status describes the bound interface.
type Status struct {
	Name      string
	Up        bool
	Addresses []string
	Index     int
}

// Binder pins sockets to a named interface.
type Binder struct {
	dials, listens atomic.Int64
	Name           string
}

// New returns a Binder for the named interface.
func New(name string) *Binder { return &Binder{Name: name} }

// Status inspects the interface right now.
func (b *Binder) Status() Status {
	st := Status{Name: b.Name, Addresses: []string{}}
	ifi, err := net.InterfaceByName(b.Name)
	if err != nil {
		return st
	}
	st.Index = ifi.Index
	if ifi.Flags&net.FlagUp == 0 {
		return st
	}
	addrs, _ := ifi.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ipn.IP.IsLinkLocalUnicast() && ipn.IP.To4() == nil {
				continue // an fe80:: address alone is not a usable path
			}
			st.Addresses = append(st.Addresses, ipn.IP.String())
		}
	}
	st.Up = len(st.Addresses) > 0
	return st
}

// HasIPv6 reports whether the interface has a global IPv6 address.
func (b *Binder) HasIPv6() bool {
	for _, a := range b.Status().Addresses {
		if ip := net.ParseIP(a); ip != nil && ip.To4() == nil {
			return true
		}
	}
	return false
}

func (b *Binder) localIP(v6 bool) net.IP {
	for _, a := range b.Status().Addresses {
		ip := net.ParseIP(a)
		if ip == nil {
			continue
		}
		if (ip.To4() == nil) == v6 {
			return ip
		}
	}
	return nil
}

// needsLocalBind: on OSes without a reliable device-binding socket option we additionally bind
// the local address to the interface's IP.
func needsLocalBind() bool {
	return runtime.GOOS != "linux" && runtime.GOOS != "darwin"
}

// family returns true for IPv6 given a Go network string and address.
func family(network, address string) (v6 bool) {
	switch {
	case strings.HasSuffix(network, "6"):
		return true
	case strings.HasSuffix(network, "4"):
		return false
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.To4() == nil
	}
	return false
}

// Control is a net.Dialer / net.ListenConfig Control func pinning the socket to the interface.
// It fails (closing the socket) when the interface is gone, so nothing leaks.
func (b *Binder) Control(network, address string, c syscall.RawConn) error {
	st := b.Status()
	if !st.Up {
		return fmt.Errorf("%w: %s", ErrInterfaceDown, b.Name)
	}
	return bindSocket(c, b.Name, st.Index, family(network, address))
}

// Dialer returns a net.Dialer pinned to the interface (no resolver; see DialContext).
func (b *Binder) Dialer(v6 bool) *net.Dialer {
	d := &net.Dialer{Control: b.Control, FallbackDelay: -1, KeepAlive: -1}
	if needsLocalBind() {
		if ip := b.localIP(v6); ip != nil {
			d.LocalAddr = &net.TCPAddr{IP: ip}
		}
	}
	return d
}

// DialContext resolves the host through the bound resolver, then dials with a pinned socket.
func (b *Binder) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if !b.Status().Up {
		return nil, fmt.Errorf("%w: %s", ErrInterfaceDown, b.Name)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := b.Resolver().LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	var lastErr error = fmt.Errorf("no addresses for %s", host)
	for _, ip := range ips {
		v6 := ip.To4() == nil
		if (strings.HasSuffix(network, "4") && v6) || (strings.HasSuffix(network, "6") && !v6) {
			continue
		}
		d := b.Dialer(v6)
		if d.LocalAddr != nil && strings.HasPrefix(network, "udp") {
			d.LocalAddr = &net.UDPAddr{IP: d.LocalAddr.(*net.TCPAddr).IP}
		}
		n := network
		if !strings.HasSuffix(n, "4") && !strings.HasSuffix(n, "6") {
			if v6 {
				n += "6"
			} else {
				n += "4"
			}
		}
		b.dials.Add(1)
		c, err := d.DialContext(ctx, n, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// ListenPacket opens a UDP socket pinned to the interface (uTP, DHT, UDP trackers).
func (b *Binder) ListenPacket(network, addr string) (net.PacketConn, error) {
	st := b.Status()
	if !st.Up {
		return nil, fmt.Errorf("%w: %s", ErrInterfaceDown, b.Name)
	}
	v6 := family(network, addr)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "", "0"
	}
	if needsLocalBind() {
		if ip := b.localIP(v6); ip != nil {
			host = ip.String()
		} else {
			return nil, fmt.Errorf("%w: no %s address on %s", ErrInterfaceDown, map[bool]string{true: "IPv6", false: "IPv4"}[v6], b.Name)
		}
	}
	b.listens.Add(1)
	lc := net.ListenConfig{Control: b.Control}
	return lc.ListenPacket(context.Background(), network, net.JoinHostPort(host, port))
}

// Resolver returns a pure-Go resolver whose DNS queries leave through the bound interface.
func (b *Binder) Resolver() *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return b.dialNoResolve(ctx, network, address)
		},
	}
}

// dialNoResolve dials an IP literal (DNS server) with a pinned socket.
func (b *Binder) dialNoResolve(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, fmt.Errorf("dns server %q is not an IP literal", host)
	}
	d := b.Dialer(ip.To4() == nil)
	if d.LocalAddr != nil && strings.HasPrefix(network, "udp") {
		d.LocalAddr = &net.UDPAddr{IP: d.LocalAddr.(*net.TCPAddr).IP}
	}
	return d.DialContext(ctx, network, address)
}

// Install makes the process-wide default resolver go through the bound interface, so
// library code calling net.ResolveUDPAddr / net.LookupHost (UDP trackers, DHT bootstrap)
// cannot leak DNS. Code that must keep using the normal network uses SystemResolver.
func (b *Binder) Install() { net.DefaultResolver = b.Resolver() }

// Uninstall restores the system resolver.
func Uninstall() { net.DefaultResolver = SystemResolver }

// WatchFunc is called with the new status whenever up/down changes.
type WatchFunc func(Status)

// Watch polls the interface every interval until ctx is done, calling fn on the initial
// state and then on each change.
func (b *Binder) Watch(ctx context.Context, interval time.Duration, fn WatchFunc) {
	last := b.Status()
	fn(last)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cur := b.Status()
			if cur.Up != last.Up || (cur.Up && strings.Join(cur.Addresses, ",") != strings.Join(last.Addresses, ",")) {
				fn(cur)
			}
			last = cur
		}
	}
}

// PlainTransport is an HTTP transport for non-torrent traffic (Prowlarr, metadata): it keeps
// using the system resolver and default route even when the torrent interface is bound.
func PlainTransport() *http.Transport {
	d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Resolver: SystemResolver}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// Counters report how many sockets the binder has created (tests, diagnostics).
func (b *Binder) Counters() (dials, packetListens int64) {
	return b.dials.Load(), b.listens.Load()
}
