// Package app wires every component together and runs the server.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/torrflix/torrflix/internal/api"
	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/events"
	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/netbind"
	"github.com/torrflix/torrflix/internal/search"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
	"github.com/torrflix/torrflix/internal/stream"
)

// App is a running TorrFlix server.
type App struct {
	Cfg     config.Config
	Version string
	Log     *slog.Logger
	DB      *store.DB
	Engine  *engine.Engine
	Server  *http.Server
	Addr    net.Addr
	Bus     *events.Broker
	Meta    *meta.Service
	Search  *search.Service
	Stream  *stream.Handler

	ln       net.Listener
	cancel   context.CancelFunc
	restart  chan struct{}
	firstRun bool
}

// ErrRestart is returned by Serve after a restart was requested (first-run setup wrote the
// config): build a new App from the reloaded config.
var ErrRestart = errors.New("restart requested")

// RequestRestart makes Serve shut down gracefully and return ErrRestart.
func (a *App) RequestRestart() {
	select {
	case a.restart <- struct{}{}:
	default:
	}
}

// New builds the app (opens DB, runs migrations, starts the engine) and binds the listener.
func New(ctx context.Context, cfg config.Config, version string, ui fs.FS, log *slog.Logger) (*App, error) {
	a := &App{Cfg: cfg, Version: version, Log: log, Bus: events.NewBroker(), restart: make(chan struct{}, 1)}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("data_dir: %w", err)
	}
	_, statErr := os.Stat(filepath.Join(cfg.DataDir, store.FileName))
	d, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	a.DB = d
	if os.IsNotExist(statErr) {
		if _, err := os.Stat(filepath.Join(cfg.DataDir, "torrflix.db")); err == nil {
			log.Warn("starting with a new, empty database: accounts, profiles, library and watch progress from the old SQLite torrflix.db are not imported (downloaded files on disk are untouched; add them again to see them in the library). The old file is no longer used and can be deleted.",
				"database", d.Path)
		}
	}

	st := settings.New(d)
	secret, err := st.Secret(ctx)
	if err != nil {
		d.Close()
		return nil, err
	}
	// First run: no config file and nobody has used this server yet. Setup then also picks the
	// folders and VPN interface, so the torrent client stays off until it has.
	firstRun := false
	if cfg.Path == "" && cfg.NewPath != "" {
		n, err := d.Users.Count(nil)
		if err != nil {
			d.Close()
			return nil, err
		}
		firstRun = n == 0
	}
	a.firstRun = firstRun
	if firstRun {
		log.Info("first run: finish setup in the browser to choose folders and network settings", "config", cfg.NewPath)
	}
	authSvc := auth.New(d, cfg.Auth.Disabled, cfg.SessionTTL())
	authSvc.SetSecret(secret)
	metaSvc := meta.New(d, st, version, filepath.Join(cfg.DataDir, "imgcache"))
	searchSvc := search.New(d, st, metaSvc, a.Bus, version)
	searchSvc.Cache = search.NewResultCache(filepath.Join(cfg.DataDir, "searches"))
	a.Meta, a.Search = metaSvc, searchSvc
	// Images Prowlarr serves itself: only under its configured base URL (scheme, host,
	// port and path), not anything else on that host.
	metaSvc.ExtraImageHost = func(ctx context.Context) string {
		if p, err := st.Prowlarr(ctx); err == nil {
			return p.URL
		}
		return ""
	}

	var binder *netbind.Binder
	if cfg.Torrent.Interface != "" && !firstRun {
		binder = netbind.New(cfg.Torrent.Interface)
	}
	eng := engine.New(engine.Config{
		DataDir: cfg.DataDir, DownloadsDir: cfg.Torrent.DownloadsDir, CacheDir: cfg.Torrent.CacheDir, Hold: firstRun,
		PlaysCacheMax:  cfg.PlaysCacheMax(),
		MaxConnections: cfg.Torrent.MaxConnections, DownloadRateLimit: cfg.DownloadRateLimit(),
		DHT: cfg.Torrent.DHT, PEX: cfg.Torrent.PEX, UserAgent: "TorrFlix/" + version,
		ListenHost: cfg.Torrent.ListenHost,
	}, d, a.Bus, binder, log)
	if err := eng.Start(ctx); err != nil {
		d.Close()
		return nil, err
	}
	a.Engine = eng

	ff := stream.DetectFFmpeg(cfg.FFmpeg.Path, cfg.FFmpeg.HWAccel)
	ff.MaxWidth, ff.MaxResolution = cfg.ConvertWidth(), cfg.FFmpeg.MaxResolution
	logEncoder(log, ff, cfg.FFmpeg.HWAccel)
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		eng.Close()
		d.Close()
		return nil, fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	a.ln, a.Addr = ln, ln.Addr()
	sh := &stream.Handler{Eng: eng, DB: d, Signer: stream.NewSigner(secret), FFmpeg: ff, Log: log,
		LocalBase: localBase(ln.Addr()), ConvertedMax: max(1<<30, cfg.PlaysCacheMax()/4)}
	a.Stream = sh
	srv := &api.Server{Version: version, Cfg: cfg, DB: d, Auth: authSvc, Settings: st, Search: searchSvc, Meta: metaSvc,
		Eng: eng, Bus: a.Bus, Stream: sh, FFmpeg: ff, BootID: newBootID(), FirstRun: firstRun, Restart: a.RequestRestart}
	srv.Init()

	mux := http.NewServeMux()
	humaAPI := api.NewHumaAPI(mux, version)
	srv.Register(humaAPI)
	var _ huma.API = humaAPI
	mux.Handle("GET /api/img", metaSvc.ImageHandler())
	sh.Register(mux)
	mux.Handle("/", api.SPAHandler(ui))

	a.Server = &http.Server{Handler: srv.Middleware(mux), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}

	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	a.cancel = cancel
	if binder != nil {
		go binder.Watch(bg, 2*time.Second, func(s netbind.Status) {
			a.Bus.Publish("interface.status", dto.InterfaceStatusEvent{Name: s.Name, Up: s.Up})
			if s.Up {
				if err := eng.ResumeClient(); err != nil {
					log.Error("resume torrent client", "err", err)
				}
			} else {
				eng.Suspend()
			}
		})
	}
	go func() { // initial indexer sync + periodic cache cleanup
		if searchSvc.Configured(bg) {
			if _, err := searchSvc.Sync(bg); err != nil {
				log.Warn("initial indexer sync failed", "err", err)
			}
		}
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			metaSvc.PurgeExpired(bg)
			select {
			case <-bg.Done():
				return
			case <-t.C:
			}
		}
	}()
	return a, nil
}

// Banner returns the startup message with the URLs to open.
func (a *App) Banner() string {
	_, port, _ := net.SplitHostPort(a.Addr.String())
	var b strings.Builder
	fmt.Fprintf(&b, "TorrFlix %s is running\n  Local:   http://localhost:%s\n", a.Version, port)
	if host, _, _ := net.SplitHostPort(a.Addr.String()); host == "" || host == "0.0.0.0" || host == "::" {
		for _, ip := range lanIPs() {
			fmt.Fprintf(&b, "  Network: http://%s:%s\n", ip, port)
		}
	}
	if a.Cfg.PublicAddress != "" {
		fmt.Fprintf(&b, "  Public:  %s\n", a.Cfg.PublicAddress)
	}
	if a.firstRun {
		fmt.Fprintf(&b, "  First run: open a URL above to finish setup (it writes %s)", a.Cfg.NewPath)
		return b.String()
	}
	fmt.Fprintf(&b, "  Data:    %s\n  Downloads: %s\n  Cache:   %s", a.Cfg.DataDir, a.Cfg.Torrent.DownloadsDir, a.Cfg.Torrent.CacheDir)
	if a.Cfg.Torrent.Interface != "" {
		fmt.Fprintf(&b, "\n  Torrent traffic bound to interface %q (fails closed while it is down)", a.Cfg.Torrent.Interface)
	}
	if a.Cfg.Auth.Disabled {
		b.WriteString("\n  WARNING: authentication is disabled (auth.disabled = true)")
	}
	return b.String()
}

func lanIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
			out = append(out, ipn.IP.String())
		}
	}
	return out
}

// Serve blocks serving HTTP until ctx is cancelled, then shuts down gracefully.
func (a *App) Serve(ctx context.Context) error {
	errc := make(chan error, 1)
	go func() { errc <- a.Server.Serve(a.ln) }()
	select {
	case err := <-errc:
		a.Close()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	case <-a.restart:
		a.Log.Info("restarting to apply the new configuration")
		a.shutdown()
		return ErrRestart
	}
	a.Log.Info("shutting down")
	a.shutdown()
	return nil
}

func (a *App) shutdown() {
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Server.Shutdown(sctx); err != nil {
		a.Server.Close() // drain window elapsed: cut remaining streams
	}
	a.Close()
}

// Close stops the engine, background jobs and the database.
func (a *App) Close() {
	if a.cancel != nil {
		a.cancel()
	}
	if a.Stream != nil {
		a.Stream.Close() // stop HLS sessions (and their ffmpeg) before the files go away
	}
	if a.Engine != nil {
		_ = a.Engine.Close()
	}
	if a.DB != nil {
		_ = a.DB.Close()
	}
}

func newBootID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// localBase is the URL ffmpeg/ffprobe use to read streams from this server:
// loopback when listening on all interfaces, else the one address we listen on.
func localBase(a net.Addr) string {
	host, port, _ := net.SplitHostPort(a.String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// logEncoder says how video converted to H.264 will be encoded.
func logEncoder(log *slog.Logger, ff *stream.FFmpeg, hwaccel string) {
	switch {
	case !ff.Available:
	case ff.GPU != nil:
		log.Info("converting video on the GPU", "encoder", stream.EncoderNVENC, "gpu", ff.GPU.Name, "gpu_decode", ff.GPU.Decode,
			"all_on_gpu", ff.GPU.Scale, "max_resolution", ff.MaxResolution)
	case hwaccel == config.HWAccelNVENC:
		log.Warn("ffmpeg.hwaccel is nvenc but the GPU can't be used; converting video on the CPU", "reason", ff.GPUError)
	case hwaccel == config.HWAccelNone:
		log.Info("converting video on the CPU (ffmpeg.hwaccel = none)", "encoder", stream.EncoderCPU, "max_resolution", ff.MaxResolution)
	default:
		log.Info("converting video on the CPU", "encoder", stream.EncoderCPU, "max_resolution", ff.MaxResolution, "no_gpu", ff.GPUError)
	}
}
