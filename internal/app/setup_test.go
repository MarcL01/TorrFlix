package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/config"
)

// firstRun is a server with no config file yet: setup writes it, then the server restarts.
func firstRun(t *testing.T, mod func(*config.Config)) (*env, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "conf", "torrflix.toml")
	e := setupWith(t, func(c *config.Config) {
		c.NewPath = path
		if mod != nil {
			mod(c)
		}
	})
	return e, path
}

type setupState struct {
	NeedsSetup, NeedsAccount, AuthDisabled bool
	Config                                 *struct {
		Path, Interface, DownloadsDir, CacheDir, CacheMax string
		Locked                                            []string
	}
}

func TestFirstRunSetupWritesConfigAndRestarts(t *testing.T) {
	e, path := firstRun(t, nil)
	var st setupState
	e.json(t, "GET", "/api/setup", nil, 200, &st)
	if !st.NeedsSetup || !st.NeedsAccount || st.Config == nil || st.Config.Path != path || st.Config.CacheMax != "20GiB" {
		t.Fatalf("setup state: %+v %+v", st, st.Config)
	}
	if !e.app.Engine.Suspended() {
		t.Fatal("torrent client must stay off until first-run setup is done")
	}
	var ifs struct{ Interfaces []struct{ Name string } }
	e.json(t, "GET", "/api/setup/interfaces", nil, 200, &ifs)

	root := t.TempDir()
	var dc struct {
		Path      string
		Writable  bool
		FreeBytes int64
	}
	e.json(t, "POST", "/api/setup/check-dir", map[string]string{"path": filepath.Join(root, "new", "dl")}, 200, &dc)
	if !dc.Writable || dc.FreeBytes <= 0 {
		t.Fatalf("check-dir: %+v", dc)
	}

	cfg := map[string]any{"interface": "wg-test", "downloadsDir": filepath.Join(root, "dl"), "cacheDir": filepath.Join(root, "cache"), "cacheMax": "5GiB"}
	account := map[string]any{"username": "admin", "password": "pw-long-enough", "config": cfg}
	e.problemType(t, "POST", "/api/setup", map[string]any{"username": "admin", "password": "pw-long-enough"}, 422, "config-required")
	bad := map[string]any{"username": "admin", "password": "pw-long-enough",
		"config": map[string]any{"downloadsDir": filepath.Join(root, "x"), "cacheDir": filepath.Join(root, "x", "c"), "cacheMax": "5GiB"}}
	e.problemType(t, "POST", "/api/setup", bad, 422, "invalid-cacheDir")
	small := map[string]any{"username": "admin", "password": "pw-long-enough",
		"config": map[string]any{"downloadsDir": filepath.Join(root, "a"), "cacheDir": filepath.Join(root, "b"), "cacheMax": "10MiB"}}
	e.problemType(t, "POST", "/api/setup", small, 422, "invalid-cacheMax")
	if _, err := os.Stat(path); err == nil {
		t.Fatal("config written by a rejected setup")
	}

	var res struct {
		User       *struct{ Username string }
		Restarting bool
	}
	e.json(t, "POST", "/api/setup", account, 200, &res)
	if res.User == nil || res.User.Username != "admin" || !res.Restarting {
		t.Fatalf("setup result: %+v", res)
	}
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Torrent.Interface != "wg-test" || got.Torrent.CacheDir != filepath.Join(root, "cache") ||
		got.Torrent.DownloadsDir != filepath.Join(root, "dl") || got.PlaysCacheMax() != 5<<30 || got.Auth.Disabled {
		t.Fatalf("written config: %+v", got.Torrent)
	}
	for _, d := range []string{"dl", "cache"} {
		if st, err := os.Stat(filepath.Join(root, d)); err != nil || !st.IsDir() {
			t.Fatalf("%s not created", d)
		}
	}
	select {
	case <-e.served:
		if !errors.Is(e.serveErr, ErrRestart) {
			t.Fatalf("Serve returned %v, want ErrRestart", e.serveErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not restart")
	}
}

func TestFirstRunSetupWithoutSignIn(t *testing.T) {
	e, path := firstRun(t, nil)
	root := t.TempDir()
	body := map[string]any{"profileName": "Living room", "config": map[string]any{"authDisabled": true,
		"downloadsDir": filepath.Join(root, "dl"), "cacheDir": filepath.Join(root, "cache"), "cacheMax": "20GiB"}}
	var res struct {
		User       *struct{ Username string }
		Restarting bool
	}
	e.json(t, "POST", "/api/setup", body, 200, &res)
	if res.User != nil || !res.Restarting {
		t.Fatalf("setup result: %+v", res)
	}
	got, err := config.Load(path)
	if err != nil || !got.Auth.Disabled {
		t.Fatalf("auth.disabled not written: %v", err)
	}
	// Setup can't run twice, and the setup-only endpoints close.
	e.problemType(t, "GET", "/api/setup/interfaces", nil, 409, "setup-complete")
	var list []profileJSON
	if n, _ := e.app.DB.Client.Profile.Query().Count(t.Context()); n != 1 {
		t.Fatalf("owner profile not created: %d %v", n, list)
	}
}

func TestEnvLockedFieldsAreNotWritten(t *testing.T) {
	e, path := firstRun(t, func(c *config.Config) {
		c.Torrent.Interface = "tun-env"
		c.Env = map[string]bool{"torrent.interface": true}
	})
	var st setupState
	e.json(t, "GET", "/api/setup", nil, 200, &st)
	if len(st.Config.Locked) != 1 || st.Config.Locked[0] != "interface" || st.Config.Interface != "tun-env" {
		t.Fatalf("locked: %+v", st.Config)
	}
	root := t.TempDir()
	e.json(t, "POST", "/api/setup", map[string]any{"username": "admin", "password": "pw-long-enough", "config": map[string]any{
		"interface": "ignored", "downloadsDir": filepath.Join(root, "dl"), "cacheDir": filepath.Join(root, "cache"), "cacheMax": "20GiB"}}, 200, nil)
	b, _ := os.ReadFile(path)
	got, err := config.Load(path)
	if err != nil || got.Torrent.Interface != "" {
		t.Fatalf("env-locked interface written to the file: %q\n%s", got.Torrent.Interface, b)
	}
}

func TestNoFirstRunWhenAConfigExists(t *testing.T) {
	e := setup(t) // NewPath empty: as if a config file was loaded
	var st setupState
	e.json(t, "GET", "/api/setup", nil, 200, &st)
	if st.Config != nil || !st.NeedsAccount {
		t.Fatalf("%+v", st)
	}
	e.problemType(t, "POST", "/api/setup/check-dir", map[string]string{"path": t.TempDir()}, 409, "setup-complete")
}
