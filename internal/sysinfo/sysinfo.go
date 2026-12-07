// Package sysinfo answers first-run setup questions about the host: network interfaces
// (for the VPN binding) and folders (writable? free space?).
package sysinfo

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// Interface is a network interface torrent traffic could be bound to.
type Interface struct {
	Name      string
	Addresses []string
	Up        bool // up with a usable (non link-local) address
	VPN       bool // the name looks like a VPN tunnel
}

var vpnName = regexp.MustCompile(`(?i)^(wg|tun|tap|utun|ppp|ipsec|gpd|nordlynx)\d*|vpn|wireguard|wintun|tap-windows|openvpn|mullvad|proton|nordlynx|surfshark|windscribe|expressvpn|pia`)

// Interfaces lists the interfaces worth binding to: up ones, plus VPN-looking ones that are
// down (not connected yet). Likely VPNs first, loopback never.
func Interfaces() []Interface {
	ifs, _ := net.Interfaces()
	out := []Interface{}
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		it := Interface{Name: ifi.Name, Addresses: []string{}, VPN: vpnName.MatchString(ifi.Name)}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.IsLinkLocalUnicast() {
				continue
			}
			it.Addresses = append(it.Addresses, ipn.IP.String())
		}
		it.Up = ifi.Flags&net.FlagUp != 0 && len(it.Addresses) > 0
		if !it.Up && !it.VPN {
			continue // unplugged adapters and idle virtual ones; a VPN that's down still counts
		}
		// IPv4 first: easier to recognise than a list of temporary IPv6 addresses.
		sort.SliceStable(it.Addresses, func(i, j int) bool {
			return strings.Contains(it.Addresses[j], ":") && !strings.Contains(it.Addresses[i], ":")
		})
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.VPN != b.VPN {
			return a.VPN
		}
		if a.Up != b.Up {
			return a.Up
		}
		return a.Name < b.Name
	})
	return out
}

// Dir describes a folder TorrFlix would write to.
type Dir struct {
	Path      string // absolute, cleaned
	Exists    bool
	Writable  bool
	FreeBytes int64 // on the volume holding Path (or its nearest existing parent); -1 if unknown
	Problem   string
}

// CheckDir inspects path without creating it: a missing folder is fine as long as it can be
// created, so writability and free space come from the nearest existing parent.
func CheckDir(path string) Dir {
	d := Dir{FreeBytes: -1}
	if path == "" || !filepath.IsAbs(path) {
		d.Path = path
		d.Problem = "Use a full path, e.g. " + example()
		return d
	}
	d.Path = filepath.Clean(path)
	probe := d.Path
	for {
		st, err := os.Stat(probe)
		if err == nil {
			if !st.IsDir() {
				d.Problem = probe + " is a file, not a folder"
				return d
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			d.Problem = err.Error()
			return d
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			d.Problem = "No such drive or volume"
			return d
		}
		probe = parent
	}
	d.Exists = probe == d.Path
	if f, err := os.CreateTemp(probe, ".torrflix-write-test-*"); err == nil {
		f.Close()
		os.Remove(f.Name())
		d.Writable = true
	} else {
		d.Problem = "TorrFlix can't write to " + probe
	}
	if n, err := diskFree(probe); err == nil {
		d.FreeBytes = int64(n)
	}
	return d
}

func example() string {
	if runtime.GOOS == "windows" {
		return `D:\Movies`
	}
	return "/srv/movies"
}
