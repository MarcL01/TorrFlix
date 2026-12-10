package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite torrflix.example.toml")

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
	t.Setenv("TORRFLIX_ALLOWED_HOSTS", "flix.example.com, *.example.net")
	t.Setenv("TORRFLIX_DATA_DIR", filepath.Join(dir, "data"))
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AllowedHosts) != 2 || cfg.AllowedHosts[1] != "*.example.net" {
		t.Fatalf("allowed hosts %q", cfg.AllowedHosts)
	}
	if cfg.Listen != "1.2.3.4:9" || cfg.Torrent.Interface != "tun9" || !cfg.Auth.Disabled || cfg.Torrent.DHT {
		t.Fatalf("%+v", cfg)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.Torrent.MaxConnections != 200 || cfg.PlaysCacheMax() != 20<<30 {
		t.Fatalf("%+v", cfg)
	}
}

func TestRenderRoundTrips(t *testing.T) {
	c := Defaults()
	c.Auth.Disabled = true
	c.Torrent.Interface = "wg0"
	c.Torrent.DownloadsDir = `C:\Users\me\Movies "x"`
	c.Torrent.CacheDir = "/mnt/fast/cache"
	c.Torrent.PlaysCacheMax = "50GiB"
	c.AllowedHosts = []string{"flix.example.com", "*.example.net"}
	out := string(Render(c))
	if strings.Contains(out, "listen_port") {
		t.Fatal("listen_port was removed from the plan")
	}
	p := filepath.Join(t.TempDir(), "sub", "x.toml")
	st, err := Stage(p, []byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("staged file already in place")
	}
	if err := st.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TORRFLIX_DATA_DIR", t.TempDir())
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != p || got.NewPath != "" || !got.Auth.Disabled || got.Torrent.Interface != "wg0" ||
		got.Torrent.DownloadsDir != c.Torrent.DownloadsDir || got.Torrent.CacheDir != "/mnt/fast/cache" || got.PlaysCacheMax() != 50<<30 {
		t.Fatalf("%+v", got)
	}
	if len(got.AllowedHosts) != 2 || got.AllowedHosts[0] != "flix.example.com" || got.AllowedHosts[1] != "*.example.net" {
		t.Fatalf("allowed_hosts %q", got.AllowedHosts)
	}
	if !got.Env["data_dir"] || got.Env["torrent.interface"] || len(got.Env) != 1 {
		t.Fatalf("env keys: %v", got.Env)
	}
}

// The documented example is exactly what first-run setup writes with the defaults.
// Regenerate with: go test ./internal/config -run TestExampleFile -update
func TestExampleFile(t *testing.T) {
	want := Render(Defaults())
	p := filepath.Join("..", "..", "torrflix.example.toml")
	if *update {
		if err := os.WriteFile(p, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != string(want) {
		t.Fatal("torrflix.example.toml is out of date; run: go test ./internal/config -run TestExampleFile -update")
	}
}

func TestMissingConfigGivesNewPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TORRFLIX_DATA_DIR", dir)
	p := filepath.Join(dir, "nope.toml")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != "" || cfg.NewPath != p {
		t.Fatalf("path %q new %q", cfg.Path, cfg.NewPath)
	}
	if cfg.Torrent.CacheDir != filepath.Join(dir, "plays") {
		t.Fatalf("cache dir %q", cfg.Torrent.CacheDir)
	}
}

func TestHWAccel(t *testing.T) {
	t.Setenv("TORRFLIX_DATA_DIR", t.TempDir())
	p := filepath.Join(t.TempDir(), "torrflix.toml")
	for in, want := range map[string]string{"": HWAccelAuto, "auto": HWAccelAuto, " NVENC ": HWAccelNVENC, "none": HWAccelNone, "cuda": ""} {
		if err := os.WriteFile(p, []byte("[ffmpeg]\nhwaccel = \""+in+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Load(p)
		switch {
		case want == "" && err == nil:
			t.Errorf("hwaccel %q: accepted", in)
		case want != "" && (err != nil || got.FFmpeg.HWAccel != want):
			t.Errorf("hwaccel %q: got %q, %v; want %q", in, got.FFmpeg.HWAccel, err, want)
		}
	}
}

func TestMaxResolution(t *testing.T) {
	t.Setenv("TORRFLIX_DATA_DIR", t.TempDir())
	p := filepath.Join(t.TempDir(), "torrflix.toml")
	for in, want := range map[string]int{"": 1920, "720p": 1280, "1440P": 2560, "4k": 3840, "2k": 2560, "2160p": 3840, "480p": 0} {
		if err := os.WriteFile(p, []byte("[ffmpeg]\nmax_resolution = \""+in+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Load(p)
		switch {
		case want == 0 && err == nil:
			t.Errorf("max_resolution %q: accepted", in)
		case want != 0 && (err != nil || got.ConvertWidth() != want):
			t.Errorf("max_resolution %q: got %d, %v; want %d", in, got.ConvertWidth(), err, want)
		}
	}
}
