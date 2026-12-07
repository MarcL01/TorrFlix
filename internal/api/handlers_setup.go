package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/sysinfo"
)

// minCacheMax keeps the streaming cache big enough to buffer one film.
const minCacheMax = 1 << 30

// configPending reports whether first-run setup still has to write the config file.
func (s *Server) configPending() bool {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.FirstRun && !s.setupDone
}

// Setup-only endpoints answer only while first-run setup is pending; afterwards they would
// just reveal host details to anyone.
func (s *Server) requirePending() error {
	if !s.configPending() {
		return problem(http.StatusConflict, "setup-complete", "Setup has already been completed.")
	}
	return nil
}

var lockKeys = map[string]string{
	"authDisabled": "auth.disabled", "interface": "torrent.interface", "downloadsDir": "torrent.downloads_dir",
	"cacheDir": "torrent.cache_dir", "cacheMax": "torrent.plays_cache_max",
}

func (s *Server) locked(field string) bool { return s.Cfg.Env[lockKeys[field]] }

func (s *Server) getSetup(ctx context.Context, in *Empty) (*out[SetupStatus], error) {
	needsAccount, err := s.Auth.NeedsSetup(ctx)
	if err != nil {
		return nil, err
	}
	st := SetupStatus{NeedsAccount: needsAccount, AuthDisabled: s.Auth.Disabled()}
	if s.configPending() {
		c := s.Cfg
		sc := &SetupConfig{Path: c.NewPath, AuthDisabled: c.Auth.Disabled, Interface: c.Torrent.Interface,
			DownloadsDir: c.Torrent.DownloadsDir, CacheDir: c.Torrent.CacheDir, CacheMax: c.Torrent.PlaysCacheMax, Locked: []string{}}
		if abs, err := filepath.Abs(sc.Path); err == nil {
			sc.Path = abs
		}
		for _, f := range []string{"authDisabled", "interface", "downloadsDir", "cacheDir", "cacheMax"} {
			if s.locked(f) {
				sc.Locked = append(sc.Locked, f)
			}
		}
		st.Config = sc
	}
	st.NeedsSetup = st.NeedsAccount || st.Config != nil
	return &out[SetupStatus]{st}, nil
}

func (s *Server) getSetupInterfaces(ctx context.Context, in *Empty) (*out[NetInterfaces], error) {
	if err := s.requirePending(); err != nil {
		return nil, err
	}
	res := NetInterfaces{Interfaces: []NetInterface{}}
	for _, it := range sysinfo.Interfaces() {
		res.Interfaces = append(res.Interfaces, NetInterface{Name: it.Name, Addresses: it.Addresses, Up: it.Up, VPN: it.VPN})
	}
	return &out[NetInterfaces]{res}, nil
}

func (s *Server) checkSetupDir(ctx context.Context, in *bodyIn[DirCheckInput]) (*out[DirCheck], error) {
	if err := s.requirePending(); err != nil {
		return nil, err
	}
	return &out[DirCheck]{toDirCheck(sysinfo.CheckDir(config.ExpandHome(strings.TrimSpace(in.Body.Path))))}, nil
}

func toDirCheck(d sysinfo.Dir) DirCheck {
	return DirCheck{Path: d.Path, Exists: d.Exists, Writable: d.Writable, FreeBytes: d.FreeBytes, Problem: d.Problem}
}

type setupOut struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      SetupResult
}

func (s *Server) postSetup(ctx context.Context, in *bodyIn[SetupInput]) (*setupOut, error) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	b := in.Body
	pname := ""
	if b.ProfileName != nil {
		pname = *b.ProfileName
	}
	if !s.FirstRun || s.setupDone {
		// A config file exists: setup only creates the account.
		if err := checkAccount(b); err != nil {
			return nil, err
		}
		return s.createAccount(ctx, b, pname, false)
	}

	if b.Config == nil {
		return nil, problem(http.StatusUnprocessableEntity, "config-required", "First-run setup needs the server settings.")
	}
	file, authDisabled, err := s.setupFile(*b.Config)
	if err != nil {
		return nil, err
	}
	if !authDisabled {
		if err := checkAccount(b); err != nil {
			return nil, err
		}
		if n, err := s.DB.User.Query().Count(ctx); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, problem(http.StatusConflict, "setup-complete", "Setup has already been completed.")
		}
	}
	staged, err := config.Stage(s.Cfg.NewPath, config.Render(file))
	if err != nil {
		return nil, problem(http.StatusInternalServerError, "config-write", "Couldn't write the config file "+s.Cfg.NewPath+": "+err.Error())
	}
	var res *setupOut
	if authDisabled {
		if pname == "" {
			pname = "Owner"
		}
		if pname, err = auth.NormalizeName(pname); err == nil {
			_, err = s.Auth.EnsureOwnerProfile(ctx, pname)
		}
		if err != nil {
			staged.Abort()
			return nil, profileErr(err)
		}
		res = &setupOut{}
	} else if res, err = s.createAccount(ctx, b, pname, true); err != nil {
		staged.Abort()
		return nil, err
	}
	if err := staged.Commit(); err != nil {
		staged.Abort()
		return nil, problem(http.StatusInternalServerError, "config-write", "Couldn't write the config file "+s.Cfg.NewPath+": "+err.Error())
	}
	s.setupDone = true
	res.Body.Restarting = s.Restart != nil
	if s.Restart != nil {
		time.AfterFunc(300*time.Millisecond, s.Restart) // after this response is out
	}
	return res, nil
}

func checkAccount(b SetupInput) error {
	if strings.TrimSpace(b.Username) == "" {
		return problem(http.StatusUnprocessableEntity, "username-required", "Choose a username.")
	}
	if len(b.Password) < 8 {
		return problem(http.StatusUnprocessableEntity, "weak-password", "Password must be at least 8 characters.")
	}
	return nil
}

// createAccount creates the admin and owner profile, then signs them in.
func (s *Server) createAccount(ctx context.Context, b SetupInput, pname string, withConfig bool) (*setupOut, error) {
	if _, err := s.Auth.Setup(ctx, b.Username, b.Password, pname); err != nil {
		if errors.Is(err, auth.ErrNeedsNoSetup) {
			return nil, problem(http.StatusConflict, "setup-complete", "Setup has already been completed.")
		}
		return nil, profileErr(err)
	}
	lo, err := s.loginResponse(ctx, b.Username, b.Password, true)
	if err != nil {
		return nil, err
	}
	u := lo.Body
	return &setupOut{SetCookie: lo.SetCookie, Body: SetupResult{User: &u}}, nil
}

// setupFile validates the chosen settings, creates the folders and returns the config file to
// write. Fields set by environment variables keep their file default: the variable still wins.
func (s *Server) setupFile(in SetupConfigInput) (config.Config, bool, error) {
	f := config.Defaults()
	authDisabled := s.Cfg.Auth.Disabled
	if !s.locked("authDisabled") {
		f.Auth.Disabled, authDisabled = in.AuthDisabled, in.AuthDisabled
	}
	if !s.locked("interface") {
		name := strings.TrimSpace(in.Interface)
		if strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return f, false, fieldErr("interface", "That isn't a valid interface name.")
		}
		f.Torrent.Interface = name
	}
	if !s.locked("cacheMax") {
		n, err := config.ParseSize(in.CacheMax)
		if err != nil || n < minCacheMax {
			return f, false, fieldErr("cacheMax", "Use a size of at least 1 GiB, e.g. 20GiB.")
		}
		f.Torrent.PlaysCacheMax = strings.TrimSpace(in.CacheMax)
	}
	downloads, cache := s.Cfg.Torrent.DownloadsDir, s.Cfg.Torrent.CacheDir
	if !s.locked("downloadsDir") {
		downloads = config.ExpandHome(strings.TrimSpace(in.DownloadsDir))
	}
	if !s.locked("cacheDir") {
		cache = config.ExpandHome(strings.TrimSpace(in.CacheDir))
	}
	dirs := []struct{ field, path string }{{"downloadsDir", downloads}, {"cacheDir", cache}}
	for _, d := range dirs {
		if c := sysinfo.CheckDir(d.path); c.Problem != "" {
			return f, false, fieldErr(d.field, c.Problem)
		}
	}
	if within(downloads, cache) || within(cache, downloads) {
		return f, false, fieldErr("cacheDir", "Keep the streaming cache and downloads in separate folders (the cache is cleaned automatically).")
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d.path, 0o755); err != nil {
			return f, false, fieldErr(d.field, "Couldn't create the folder: "+err.Error())
		}
	}
	if !s.locked("downloadsDir") {
		f.Torrent.DownloadsDir = filepath.Clean(downloads)
	}
	if !s.locked("cacheDir") {
		f.Torrent.CacheDir = filepath.Clean(cache)
	}
	return f, authDisabled, nil
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func fieldErr(field, msg string) error {
	return problem(http.StatusUnprocessableEntity, "invalid-"+field, msg)
}
