// Package config loads torrflix.toml, environment overrides and defaults.
package config

import (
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
}

// Config is the full server configuration.
type Config struct {
	Listen         string   `toml:"listen"`
	PublicAddress  string   `toml:"public_address"`
	TrustedProxies []string `toml:"trusted_proxies"`
	DataDir        string   `toml:"data_dir"`
	Auth           Auth     `toml:"auth"`
	Torrent        Torrent  `toml:"torrent"`
	FFmpeg         FFmpeg   `toml:"ffmpeg"`

	// Path is the file the config was loaded from ("" when defaults).
	Path string `toml:"-"`
}

// Defaults returns the default configuration.
func Defaults() Config {
	return Config{
		Listen:         "0.0.0.0:8080",
		TrustedProxies: []string{"127.0.0.1/32", "::1/128"},
		Auth:           Auth{SessionTTL: "720h"},
		Torrent: Torrent{
			PlaysCacheMax:  "20GiB",
			MaxConnections: 200,
			DHT:            true,
			PEX:            true,
		},
	}
}

// Find resolves the config file path: flag, env, ./torrflix.toml, OS config dir.
// Returns "" if none exists.
func Find(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if p := os.Getenv("TORRFLIX_CONFIG"); p != "" {
		return p
	}
	if _, err := os.Stat("torrflix.toml"); err == nil {
		return "torrflix.toml"
	}
	if d, err := os.UserConfigDir(); err == nil {
		p := filepath.Join(d, "torrflix", "torrflix.toml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Load reads the config (if any), applies env overrides and resolves paths.
func Load(flagPath string) (Config, error) {
	cfg := Defaults()
	path := Find(flagPath)
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := toml.Unmarshal(b, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
		cfg.Path = path
	}
	applyEnv(&cfg)
	if err := cfg.resolve(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// applyEnv applies TORRFLIX_<SECTION>_<KEY> overrides using the toml tags.
func applyEnv(cfg *Config) {
	var walk func(v reflect.Value, prefix string)
	walk = func(v reflect.Value, prefix string) {
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			tag := t.Field(i).Tag.Get("toml")
			if tag == "" || tag == "-" {
				continue
			}
			name := prefix + strings.ToUpper(tag)
			f := v.Field(i)
			if f.Kind() == reflect.Struct {
				walk(f, name+"_")
				continue
			}
			val, ok := os.LookupEnv(name)
			if !ok {
				continue
			}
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
	walk(reflect.ValueOf(cfg).Elem(), "TORRFLIX_")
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
		home, err := os.UserHomeDir()
		if err != nil {
			home = "."
		}
		c.Torrent.DownloadsDir = filepath.Join(home, "Downloads", "TorrFlix")
	}
	if _, err := time.ParseDuration(c.Auth.SessionTTL); err != nil {
		return fmt.Errorf("auth.session_ttl: %w", err)
	}
	if _, err := ParseSize(c.Torrent.PlaysCacheMax); err != nil {
		return fmt.Errorf("torrent.plays_cache_max: %w", err)
	}
	if _, err := ParseSize(c.Torrent.DownloadRateLimit); err != nil {
		return fmt.Errorf("torrent.download_rate_limit: %w", err)
	}
	return nil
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

// ExampleTOML is written on first run when no config file exists.
const ExampleTOML = `# TorrFlix configuration. Every key can be overridden with TORRFLIX_<SECTION>_<KEY>
# environment variables, e.g. TORRFLIX_TORRENT_INTERFACE=wg0.

listen = "0.0.0.0:8080"
# Used for cast / external-player / m3u URLs, e.g. "https://flix.example.com".
# Empty: derived from the request (X-Forwarded-* honoured only from trusted_proxies).
public_address = ""
trusted_proxies = ["127.0.0.1/32", "::1/128"]
# Default: OS data dir/torrflix (database, plays cache, torrent metadata).
data_dir = ""

[auth]
# true ONLY behind an authenticating reverse proxy.
disabled = false
session_ttl = "720h"

[torrent]
# Bind ALL torrent traffic to this interface (VPN kill switch), e.g. "wg0", "tun0", "utun4".
# Traffic waits (fails closed) while the interface is down. Empty = default routing.
interface = ""
# Default: ~/Downloads/TorrFlix
downloads_dir = ""
plays_cache_max = "20GiB"
max_connections = 200
download_rate_limit = ""
dht = true
pex = true

[ffmpeg]
# Empty: look up "ffmpeg" on PATH; remux feature disabled if not found.
path = ""
`

// WriteExample writes the example config to path if it does not exist.
func WriteExample(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(ExampleTOML), 0o644)
}
