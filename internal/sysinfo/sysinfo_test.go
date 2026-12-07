package sysinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckDir(t *testing.T) {
	root := t.TempDir()
	d := CheckDir(filepath.Join(root, "a", "b"))
	if d.Exists || !d.Writable || d.Problem != "" || d.FreeBytes <= 0 {
		t.Fatalf("missing-but-creatable: %+v", d)
	}
	if d := CheckDir(root); !d.Exists || !d.Writable {
		t.Fatalf("existing: %+v", d)
	}
	f := filepath.Join(root, "file")
	os.WriteFile(f, nil, 0o644)
	if d := CheckDir(filepath.Join(f, "x")); d.Problem == "" || d.Writable {
		t.Fatalf("under a file: %+v", d)
	}
	if d := CheckDir("relative/dir"); d.Problem == "" {
		t.Fatalf("relative: %+v", d)
	}
}

func TestVPNNames(t *testing.T) {
	for _, n := range []string{"wg0", "tun0", "utun4", "ProtonVPN", "NordLynx", "Mullvad", "tap0", "WireGuard Tunnel"} {
		if !vpnName.MatchString(n) {
			t.Errorf("%s should look like a VPN", n)
		}
	}
	for _, n := range []string{"eth0", "Wi-Fi", "en0", "Ethernet 2", "enp3s0", "bridge0"} {
		if vpnName.MatchString(n) {
			t.Errorf("%s should not look like a VPN", n)
		}
	}
}
