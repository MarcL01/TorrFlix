// Package config loads torrflix.toml, environment overrides and defaults.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	toml "github.com/pelletier/go-toml/v2"
)

type Auth struct {
	Disabled   bool   `toml:"disabled"`
	SessionTTL string `toml:"session_ttl"`
}

type Torrent struct {
	Interface         string `toml:"interface"`
	DownloadsDir      string `toml:"downloads_dir"`
	CacheDir          string `toml:"cache_dir"`
	PlaysCacheMax     string `toml:"plays_cache_max"`
	MaxConnections    int    `toml:"max_connections"`
	DownloadRateLimit string `toml:"download_rate_limit"`
	DHT               bool   `toml:"dht"`
	PEX               bool   `toml:"pex"`
	// ListenHost pins the torrent client's sockets to one address when no interface is bound.
	// Not configurable: tests set it to 127.0.0.1 so they never open sockets on the network
	// (on Windows every fresh test binary that does triggers a firewall prompt).
	ListenHost string `toml:"-"`
}

type FFmpeg struct {
	Path string `toml:"path"`
	// HWAccel picks the H.264 encoder for converted video: "auto" (an NVIDIA GPU's
	// NVENC when it works, else the CPU), "nvenc" (same, but say so loudly when
	// the GPU can't be used) or "none" (always the CPU).
	HWAccel string `toml:"hwaccel"`
	// MaxResolution caps video converted to H.264: "720p", "1080p", "1440p" or
	// "2160p" ("4k"). Lower is faster to convert and lighter to stream.
	MaxResolution string `toml:"max_resolution"`
}

// resolutions maps max_resolution to the widest converted video it allows
// (a width cap keeps widescreen films at full width: 1920x800 is "1080p").
var resolutions = map[string]int{"720p": 1280, "1080p": 1920, "1440p": 2560, "2160p": 3840}

// ConvertWidth is the widest video conversion may produce.
func (c *Config) ConvertWidth() int {
	if w, ok := resolutions[c.FFmpeg.MaxResolution]; ok {
		return w
	}
	return 1920
}

// HWAccel values.
const (
	HWAccelAuto  = "auto"
	HWAccelNVENC = "nvenc"
	HWAccelNone  = "none"
)

// Config is the full server configuration.
type Config struct {
	Listen         string   `toml:"listen"`
	PublicAddress  string   `toml:"public_address"`
	TrustedProxies []string `toml:"trusted_proxies"`
	// AllowedHosts are extra host names the server answers to while authentication is
	// disabled or first-run setup is pending ("*.example.com" matches subdomains).
	AllowedHosts []string `toml:"allowed_hosts"`
	DataDir      string   `toml:"data_dir"`
	Auth         Auth     `toml:"auth"`
	Torrent      Torrent  `toml:"torrent"`
	FFmpeg       FFmpeg   `toml:"ffmpeg"`

	// Path is the file the config was loaded from ("" when there is none).
	Path string `toml:"-"`
	// NewPath is where first-run setup writes the config when no file exists yet.
	NewPath string `toml:"-"`
	// Env holds the keys (e.g. "torrent.interface") set by TORRFLIX_* environment variables.
	Env map[string]bool `toml:"-"`
}

// Defaults returns the default configuration.
func Defaults() Config {
	return Config{
		Listen:         "0.0.0.0:8470",
		TrustedProxies: []string{"127.0.0.1/32", "::1/128"},
		Auth:           Auth{SessionTTL: "720h"},
		Torrent: Torrent{
			PlaysCacheMax:  "20GiB",
			MaxConnections: 200,
			DHT:            true,
			PEX:            true,
		},
		FFmpeg: FFmpeg{HWAccel: HWAccelAuto, MaxResolution: "1080p"},
	}
}

// DefaultPath is where TorrFlix keeps its config when none is given: <OS config dir>/torrflix/torrflix.toml.
func DefaultPath() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "torrflix", "torrflix.toml")
	}
	return "torrflix.toml"
}

// Find resolves the config file path: flag, TORRFLIX_CONFIG, ./torrflix.toml, OS config dir.
// exists is false when there is no file yet; path is then where one should be created.
func Find(flagPath string) (path string, exists bool) {
	for _, p := range []string{flagPath, os.Getenv("TORRFLIX_CONFIG")} {
		if p != "" {
			_, err := os.Stat(p)
			return p, err == nil
		}
	}
	if _, err := os.Stat("torrflix.toml"); err == nil {
		return "torrflix.toml", true
	}
	p := DefaultPath()
	_, err := os.Stat(p)
	return p, err == nil
}

// Load reads the config (if any), applies env overrides and resolves paths.
func Load(flagPath string) (Config, error) {
	cfg := Defaults()
	path, exists := Find(flagPath)
	if exists {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := toml.Unmarshal(b, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
		cfg.Path = path
	} else {
		cfg.NewPath = path
	}
	applyEnv(&cfg)
	if err := cfg.resolve(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// applyEnv applies TORRFLIX_<SECTION>_<KEY> overrides using the toml tags.
func applyEnv(cfg *Config) {
	cfg.Env = map[string]bool{}
	var walk func(v reflect.Value, prefix, key string)
	walk = func(v reflect.Value, prefix, key string) {
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			tag := t.Field(i).Tag.Get("toml")
			if tag == "" || tag == "-" {
				continue
			}
			name := prefix + strings.ToUpper(tag)
			f := v.Field(i)
			if f.Kind() == reflect.Struct {
				walk(f, name+"_", key+tag+".")
				continue
			}
			val, ok := os.LookupEnv(name)
			if !ok {
				continue
			}
			cfg.Env[key+tag] = true
			switch f.Kind() {
			case reflect.String:
				f.SetString(val)
			case reflect.Bool:
				b, _ := strconv.ParseBool(val)
				f.SetBool(b)
			case reflect.Int:
				n, _ := strconv.Atoi(val)
				f.SetInt(int64(n))
			case reflect.Slice:
				var parts []string
				for _, p := range strings.Split(val, ",") {
					if p = strings.TrimSpace(p); p != "" {
						parts = append(parts, p)
					}
				}
				f.Set(reflect.ValueOf(parts))
			}
		}
	}
	walk(reflect.ValueOf(cfg).Elem(), "TORRFLIX_", "")
}

func (c *Config) resolve() error {
	if c.DataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			base = "."
		}
		// OS data dir: use config dir parent semantics per platform via UserConfigDir fallback.
		c.DataDir = filepath.Join(dataBase(base), "torrflix")
	}
	if c.Torrent.DownloadsDir == "" {
		c.Torrent.DownloadsDir = DefaultDownloadsDir()
	}
	if c.Torrent.CacheDir == "" {
		c.Torrent.CacheDir = filepath.Join(c.DataDir, "plays")
	}
	c.DataDir = ExpandHome(c.DataDir)
	c.Torrent.DownloadsDir = ExpandHome(c.Torrent.DownloadsDir)
	c.Torrent.CacheDir = ExpandHome(c.Torrent.CacheDir)
	if _, err := time.ParseDuration(c.Auth.SessionTTL); err != nil {
		return fmt.Errorf("auth.session_ttl: %w", err)
	}
	if _, err := ParseSize(c.Torrent.PlaysCacheMax); err != nil {
		return fmt.Errorf("torrent.plays_cache_max: %w", err)
	}
	if _, err := ParseSize(c.Torrent.DownloadRateLimit); err != nil {
		return fmt.Errorf("torrent.download_rate_limit: %w", err)
	}
	switch c.FFmpeg.HWAccel = strings.ToLower(strings.TrimSpace(c.FFmpeg.HWAccel)); c.FFmpeg.HWAccel {
	case "":
		c.FFmpeg.HWAccel = HWAccelAuto
	case HWAccelAuto, HWAccelNVENC, HWAccelNone:
	default:
		return fmt.Errorf("ffmpeg.hwaccel: %q is not auto, nvenc or none", c.FFmpeg.HWAccel)
	}
	switch r := strings.ToLower(strings.TrimSpace(c.FFmpeg.MaxResolution)); r {
	case "":
		c.FFmpeg.MaxResolution = "1080p"
	case "4k", "uhd":
		c.FFmpeg.MaxResolution = "2160p"
	case "2k", "qhd":
		c.FFmpeg.MaxResolution = "1440p"
	default:
		if _, ok := resolutions[r]; !ok {
			return fmt.Errorf("ffmpeg.max_resolution: %q is not 720p, 1080p, 1440p or 2160p", c.FFmpeg.MaxResolution)
		}
		c.FFmpeg.MaxResolution = r
	}
	return nil
}

// DefaultDownloadsDir is ~/Downloads/TorrFlix.
func DefaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "Downloads", "TorrFlix")
}

// ExpandHome turns a leading "~" into the user's home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

func dataBase(configDir string) string {
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	if strings.Contains(configDir, "Application Support") {
		return configDir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share")
	}
	return configDir
}

// SessionTTL returns the parsed session TTL.
func (c Config) SessionTTL() time.Duration {
	d, _ := time.ParseDuration(c.Auth.SessionTTL)
	if d <= 0 {
		d = 720 * time.Hour
	}
	return d
}

// PlaysCacheMax returns the parsed cache cap in bytes.
func (c Config) PlaysCacheMax() int64 { n, _ := ParseSize(c.Torrent.PlaysCacheMax); return n }

// DownloadRateLimit returns bytes/sec (0 = unlimited).
func (c Config) DownloadRateLimit() int64 { n, _ := ParseSize(c.Torrent.DownloadRateLimit); return n }

// ParseSize parses "20GiB", "20MiB", "500M", "1024". Empty returns 0.
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	units := []struct {
		suf string
		m   float64
	}{
		{"tib", 1 << 40}, {"gib", 1 << 30}, {"mib", 1 << 20}, {"kib", 1 << 10},
		{"tb", 1e12}, {"gb", 1e9}, {"mb", 1e6}, {"kb", 1e3},
		{"t", 1 << 40}, {"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}, {"b", 1},
	}
	ls := strings.ToLower(s)
	mult := 1.0
	for _, u := range units {
		if strings.HasSuffix(ls, u.suf) {
			mult = u.m
			ls = strings.TrimSpace(strings.TrimSuffix(ls, u.suf))
			break
		}
	}
	f, err := strconv.ParseFloat(ls, 64)
	if err != nil || f < 0 {
		return 0, errors.New("invalid size " + strconv.Quote(s))
	}
	return int64(f * mult), nil
}

// Render returns c as a commented torrflix.toml. Empty values keep their documented defaults.
func Render(c Config) []byte {
	q := func(v string) string { b, _ := json.Marshal(v); return string(b) } // JSON strings are valid TOML basic strings
	qlist := func(l []string) string {
		out := make([]string, len(l))
		for i, p := range l {
			out[i] = q(p)
		}
		return strings.Join(out, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, `# TorrFlix configuration. Every key can be overridden with TORRFLIX_<SECTION>_<KEY>
# environment variables, e.g. TORRFLIX_TORRENT_INTERFACE=wg0. Restart TorrFlix after editing.

listen = %s
# Used for cast / external-player / m3u URLs, e.g. "https://flix.example.com".
# Empty: derived from the request (X-Forwarded-* honoured only from trusted_proxies).
public_address = %s
trusted_proxies = [%s]
# While auth is disabled (or first-run setup is pending) TorrFlix only answers to IP addresses,
# localhost, single-label and local names (*.local, *.lan, *.home.arpa, *.internal, *.ts.net),
# this machine's host name and public_address: that stops DNS-rebinding attacks from web pages.
# Add any other host name you open it by, e.g. ["flix.example.com", "*.example.net"].
allowed_hosts = [%s]
# Database, torrent metadata and (by default) the streaming cache. Empty: OS data dir/torrflix.
data_dir = %s

[auth]
# true ONLY behind an authenticating reverse proxy: anyone who can reach TorrFlix gets full access.
disabled = %t
session_ttl = %s

[torrent]
# Bind ALL torrent traffic to this interface (VPN kill switch), e.g. "wg0", "tun0", "utun4".
# Traffic waits (fails closed) while the interface is down. Empty = default routing.
interface = %s
# Finished downloads. Empty: ~/Downloads/TorrFlix
downloads_dir = %s
# Streaming cache: what you watch without downloading, evicted oldest first above plays_cache_max.
# Empty: <data_dir>/plays
cache_dir = %s
plays_cache_max = %s
max_connections = %d
# Empty or "0": unlimited, e.g. "5MiB" (per second).
download_rate_limit = %s
dht = %t
pex = %t

[ffmpeg]
# Empty: look up "ffmpeg" on PATH; remux feature disabled if not found.
path = %s
# Encoder for video converted to H.264: "auto" uses an NVIDIA GPU (NVENC) when one
# works and the CPU otherwise; "nvenc" is the same but warns when the GPU can't be
# used; "none" always uses the CPU.
hwaccel = %s
# Largest video TorrFlix converts to: "720p", "1080p", "1440p" or "2160p". Lower
# converts faster and streams lighter; higher needs a fast CPU or a GPU.
max_resolution = %s
`, q(c.Listen), q(c.PublicAddress), qlist(c.TrustedProxies), qlist(c.AllowedHosts), q(c.DataDir),
		c.Auth.Disabled, q(c.Auth.SessionTTL),
		q(c.Torrent.Interface), q(c.Torrent.DownloadsDir), q(c.Torrent.CacheDir), q(c.Torrent.PlaysCacheMax),
		c.Torrent.MaxConnections, q(c.Torrent.DownloadRateLimit), c.Torrent.DHT, c.Torrent.PEX,
		q(c.FFmpeg.Path), q(c.FFmpeg.HWAccel), q(c.FFmpeg.MaxResolution))
	return []byte(b.String())
}

// Staged is a config file written next to its destination, not yet in place.
type Staged struct{ tmp, path string }

// Stage writes data to a temporary file beside path (creating the directory), so a later
// Commit is a rename that can't fail halfway.
func Stage(path string, data []byte) (*Staged, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".torrflix-*.toml")
	if err != nil {
		return nil, err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	return &Staged{tmp: f.Name(), path: path}, nil
}

// Commit moves the staged file into place.
func (s *Staged) Commit() error { return os.Rename(s.tmp, s.path) }

// Abort removes the staged file.
func (s *Staged) Abort() { os.Remove(s.tmp) }
