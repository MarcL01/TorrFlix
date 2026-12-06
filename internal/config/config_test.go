package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSize(t *testing.T) {
	cases := map[string]int64{"": 0, "1024": 1024, "20GiB": 20 << 30, "500M": 500 << 20, "1.5KiB": 1536, "2MB": 2e6}
	for in, want := range cases {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ParseSize("abc"); err == nil {
		t.Error("expected error")
	}
}

func TestDefaultsAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.toml")
	if err := os.WriteFile(p, []byte("listen = \"1.2.3.4:9\"\n[torrent]\ninterface = \"wg0\"\ndht = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TORRFLIX_TORRENT_INTERFACE", "tun9")
	t.Setenv("TORRFLIX_AUTH_DISABLED", "true")
	t.Setenv("TORRFLIX_TRUSTED_PROXIES", "10.0.0.0/8, 192.168.0.0/16")
	t.Setenv("TORRFLIX_DATA_DIR", filepath.Join(dir, "data"))
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "1.2.3.4:9" || cfg.Torrent.Interface != "tun9" || !cfg.Auth.Disabled || cfg.Torrent.DHT {
		t.Fatalf("%+v", cfg)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.Torrent.MaxConnections != 200 || cfg.PlaysCacheMax() != 20<<30 {
		t.Fatalf("%+v", cfg)
	}
}

func TestExampleParsesAndHasNoListenPort(t *testing.T) {
	if strings.Contains(ExampleTOML, "listen_port") {
		t.Fatal("listen_port was removed from the plan")
	}
	p := filepath.Join(t.TempDir(), "x.toml")
	if err := WriteExample(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TORRFLIX_DATA_DIR", t.TempDir())
	if _, err := Load(p); err != nil {
		t.Fatal(err)
	}
}
