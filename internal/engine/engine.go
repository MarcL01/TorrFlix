// Package engine wraps anacrolix/torrent: lifecycle, never-seed policy, plays vs downloads,
// the plays cache, progress events and persistence.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/dialer"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/events"
	"github.com/torrflix/torrflix/internal/netbind"
	"github.com/torrflix/torrflix/internal/store"
)

// Config is the engine's slice of the server configuration.
type Config struct {
	DataDir           string
	DownloadsDir      string
	PlaysCacheMax     int64
	MaxConnections    int
	DownloadRateLimit int64 // bytes/s, 0 = unlimited
	DHT               bool
	PEX               bool
	UserAgent         string
	// MetadataTimeout bounds fetching torrent metadata (default 3 minutes).
	MetadataTimeout time.Duration
	// IdlePlayTimeout drops play torrents nobody reads (default 10 minutes).
	IdlePlayTimeout time.Duration
	// CacheDir holds streamed (not downloaded) torrents. Default: <DataDir>/plays.
	CacheDir string
	// Hold keeps the torrent client off and creates no download folders: the first-run
	// setup hasn't chosen them (or the VPN interface) yet.
	Hold bool
	// ListenHost pins the client's sockets to one address when no interface is bound (tests
	// use 127.0.0.1). Empty means all interfaces.
	ListenHost string
}

var (
	ErrNotFound  = errors.New("torrent not found")
	ErrBadFile   = errors.New("file not found in torrent")
	ErrSuspended = errors.New("torrent interface is down")
	// ErrMoving: the torrent's files are being moved to the downloads folder.
	ErrMoving = errors.New("the torrent's files are being moved to the downloads folder; try again in a moment")
	// ErrPartialDelete: some kept files could not be deleted (in use, or no
	// permission); the record lists the ones still on disk.
	ErrPartialDelete = errors.New("some files could not be deleted (in use, or no permission)")
	// ErrKeepMove: removing with "keep files" could not move the data out of the
	// streaming cache, so nothing was removed.
	ErrKeepMove = errors.New("could not move the files to the downloads folder to keep them")
	// ErrBadMagnet: the magnet link (or info hash) could not be parsed.
	ErrBadMagnet = errors.New("invalid magnet link")
	// ErrNoMetadata: the torrent's file list is not known yet.
	ErrNoMetadata = errors.New("torrent metadata is not available yet")
)

// Engine owns the single torrent client.
type Engine struct {
	cfg    Config
	db     *store.DB
	bus    *events.Broker
	binder *netbind.Binder
	log    *slog.Logger

	mu         sync.Mutex
	cl         *torrent.Client
	completion storage.PieceCompletion
	handles    map[int]*handle
	suspended  bool
	closed     bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	uploaded atomic.Int64 // bytes written to peers across the engine's lifetime (always 0)
	cacheUse usageCache
	dirSizes sizeCache // disk usage per cache folder, for eviction

	// diskReaders counts open files served straight from disk (no live
	// handle), by torrent ID: eviction and the sweep leave those torrents be.
	diskReaders map[int]int
	// moving holds the torrents whose files are being moved to the downloads
	// folder: nothing may start them meanwhile.
	moving map[int]bool
}

// New builds an engine; call Start to bring it up.
func New(cfg Config, db *store.DB, bus *events.Broker, binder *netbind.Binder, log *slog.Logger) *Engine {
	if cfg.MetadataTimeout == 0 {
		cfg.MetadataTimeout = 3 * time.Minute
	}
	if cfg.IdlePlayTimeout == 0 {
		cfg.IdlePlayTimeout = 10 * time.Minute
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "TorrFlix"
	}
	if log == nil {
		log = slog.Default()
	}
	return &Engine{cfg: cfg, db: db, bus: bus, binder: binder, log: log, handles: map[int]*handle{},
		diskReaders: map[int]int{}, moving: map[int]bool{}}
}

func (e *Engine) playsDir() string {
	if e.cfg.CacheDir != "" {
		return e.cfg.CacheDir
	}
	return filepath.Join(e.cfg.DataDir, "plays")
}
func (e *Engine) metaDir() string { return filepath.Join(e.cfg.DataDir, "torrents") }

// ConvertedDir holds video converted for the browser (HLS segments), one folder
// per info hash, inside the streaming cache. It goes with its torrent.
func (e *Engine) ConvertedDir() string { return filepath.Join(e.playsDir(), ".converted") }

func (e *Engine) dropConverted(infoHash string) {
	if infoHash != "" {
		removeAllRetry(filepath.Join(e.ConvertedDir(), infoHash))
	}
}
func (e *Engine) completionDir() string { return filepath.Join(e.cfg.DataDir, "completion") }

// Start opens storage, creates the client (unless the bound interface is down) and
// re-adds unfinished downloads.
func (e *Engine) Start(ctx context.Context) error {
	e.ctx, e.cancel = context.WithCancel(context.WithoutCancel(ctx))
	dirs := []string{e.metaDir(), e.completionDir()}
	if !e.cfg.Hold {
		dirs = append(dirs, e.playsDir(), e.cfg.DownloadsDir)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	pc, err := storage.NewBoltPieceCompletion(e.completionDir())
	if err != nil {
		return fmt.Errorf("piece completion store: %w", err)
	}
	e.completion = pc

	if e.cfg.Hold {
		e.suspended = true
		e.log.Info("torrent client waits for first-run setup")
	} else if e.binder != nil {
		e.binder.Install()
		if st := e.binder.Status(); !st.Up {
			e.suspended = true
			e.log.Warn("torrent interface is down; torrents wait (fail closed)", "interface", e.binder.Name)
		}
	}
	if !e.suspended {
		if err := e.startClient(); err != nil {
			return err
		}
	}
	e.restore()
	e.wg.Add(1)
	go e.loop()
	return nil
}

// restore re-adds unfinished downloads from the DB after a (re)start.
func (e *Engine) restore() {
	ctx := e.ctx
	rows, err := e.db.Torrents.All()
	if err != nil {
		e.log.Error("load torrents", "err", err)
		return
	}
	for _, r := range rows {
		switch r.Status {
		case "resolving", "fetching_metadata", "queued", "downloading", "waiting_interface":
			if r.Mode != "download" && r.Status != "waiting_interface" {
				// Plays are re-added on demand.
				if r.Status != "completed" {
					_ = e.setStatus(r.ID, "queued")
				}
				continue
			}
			if r.Mode != "download" {
				continue
			}
			if e.suspended {
				_ = e.setStatus(r.ID, "waiting_interface")
				continue
			}
			if err := e.activate(ctx, r.ID); err != nil {
				e.log.Warn("re-add torrent", "id", r.ID, "err", err)
			}
		}
	}
}

// Suspended reports whether the client is down because the bound interface is.
func (e *Engine) Suspended() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.suspended }

// Interface returns the bound interface status (nil when torrent.interface is empty).
func (e *Engine) Interface() *netbind.Status {
	if e.binder == nil {
		return nil
	}
	st := e.binder.Status()
	return &st
}

// clientConfig builds the anacrolix config: never seed, no inbound, every socket via the binder.
func (e *Engine) clientConfig() (*torrent.ClientConfig, dialer.T) {
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = e.playsDir()
	cfg.DefaultStorage = e.storageFor(e.playsDir())

	// Never seed / never upload.
	cfg.Seed = false
	cfg.NoUpload = true
	cfg.DisableAggressiveUpload = true
	cfg.UploadRateLimiter = rate.NewLimiter(0, 0)

	// Download-only: ephemeral port, refuse every inbound peer connection, no TCP listener at
	// all (outbound TCP goes through an explicit dialer below), no port forwarding.
	cfg.ListenPort = 0
	cfg.AcceptPeerConnections = false
	cfg.DisableTCP = true // NOTE(plan): v1.64 only builds its TCP listener+dialer from one socket; we replace it with an explicit dialer.
	cfg.NoDefaultPortForwarding = true
	cfg.LocalServiceDiscovery = nil
	cfg.DisableWebtorrent = true // WebRTC would open sockets we cannot bind.

	cfg.NoDHT = !e.cfg.DHT
	cfg.DisablePEX = !e.cfg.PEX
	if e.cfg.MaxConnections > 0 {
		cfg.EstablishedConnsPerTorrent = e.cfg.MaxConnections
	}
	cfg.HTTPUserAgent = e.cfg.UserAgent
	if e.cfg.DownloadRateLimit > 0 {
		burst := int(e.cfg.DownloadRateLimit)
		if burst < 1<<20 {
			burst = 1 << 20
		}
		cfg.DownloadRateLimiter = rate.NewLimiter(rate.Limit(e.cfg.DownloadRateLimit), burst)
	}
	cfg.Slogger = e.log.With("component", "anacrolix")

	var tcp dialer.T
	if e.binder != nil {
		b := e.binder
		cfg.ListenPacket = b.ListenPacket
		cfg.TrackerListenPacket = b.ListenPacket
		cfg.TrackerDialContext = b.DialContext
		cfg.HTTPDialContext = b.DialContext
		cfg.DisableIPv6 = !b.HasIPv6()
		cfg.DhtStartingNodes = func(string) dht.StartingNodesGetter {
			return func() ([]dht.Addr, error) { return resolveBootstrap(e.ctx, b.Resolver()) }
		}
		tcp = dialer.WithNetwork{Network: "tcp", Dialer: dialFunc(b.DialContext)}
	} else {
		tcp = dialer.WithNetwork{Network: "tcp", Dialer: &net.Dialer{FallbackDelay: -1, KeepAlive: -1}}
		if h := e.cfg.ListenHost; h != "" {
			cfg.ListenHost = func(string) string { return h }
			if ip := net.ParseIP(h); ip != nil && ip.To4() != nil {
				cfg.DisableIPv6 = true
			}
		}
	}

	return cfg, tcp
}

func (e *Engine) startClient() error {
	cfg, tcp := e.clientConfig()
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return fmt.Errorf("start torrent client: %w", err)
	}
	cl.AddDialer(tcp)
	e.mu.Lock()
	e.cl = cl
	e.mu.Unlock()
	return nil
}

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return f(ctx, network, addr)
}

func resolveBootstrap(ctx context.Context, r *net.Resolver) ([]dht.Addr, error) {
	var out []dht.Addr
	for _, hp := range dht.DefaultGlobalBootstrapHostPorts {
		host, port, err := net.SplitHostPort(hp)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ips, err := r.LookupIPAddr(cctx, host)
		cancel()
		if err != nil {
			continue
		}
		p, _ := net.LookupPort("udp", port)
		for _, ip := range ips {
			out = append(out, dht.NewAddr(&net.UDPAddr{IP: ip.IP, Port: p}))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("nothing resolved")
	}
	return out, nil
}

// storageFor returns file storage rooted at base using the shared piece completion store.
func (e *Engine) storageFor(base string) storage.ClientImpl {
	return storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: base, PieceCompletion: sharedCompletion{e.completion}})
}

// sharedCompletion stops per-torrent storages from closing the shared store.
type sharedCompletion struct{ storage.PieceCompletion }

func (sharedCompletion) Close() error { return nil }

// Suspend closes the client (all sockets) and marks active torrents waiting_interface.
func (e *Engine) Suspend() {
	e.mu.Lock()
	if e.suspended || e.closed {
		e.mu.Unlock()
		return
	}
	e.suspended = true
	cl := e.cl
	e.cl = nil
	for _, h := range e.handles {
		// Stop what waits on the old handles (metadata timers above all): the
		// torrents get new handles when the client comes back.
		h.closeStop()
		e.uploaded.Add(h.uploadedNow())
	}
	e.handles = map[int]*handle{}
	e.mu.Unlock()
	if cl != nil {
		cl.Close()
	}
	e.log.Warn("torrent interface down: client closed, torrents waiting")
	ctx := e.ctx
	rows, _ := e.db.Torrents.All()
	for _, r := range rows {
		switch r.Status {
		case "resolving", "fetching_metadata", "queued", "downloading":
			_ = e.setStatus(r.ID, "waiting_interface")
			e.emitUpdated(ctx, r.ID)
		}
	}
}

// ResumeClient recreates the client after the interface came back and re-adds waiting torrents.
func (e *Engine) ResumeClient() error {
	e.mu.Lock()
	if !e.suspended || e.closed || e.cfg.Hold {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()
	if err := e.startClient(); err != nil {
		return err
	}
	e.mu.Lock()
	e.suspended = false
	e.mu.Unlock()
	ctx := e.ctx
	rows, _ := e.db.Torrents.All()
	for _, r := range rows {
		if r.Status != "waiting_interface" {
			continue
		}
		if r.Mode == "download" {
			if err := e.activate(ctx, r.ID); err != nil {
				e.log.Warn("resume torrent", "id", r.ID, "err", err)
			}
		} else {
			_ = e.setStatus(r.ID, "queued")
			e.emitUpdated(ctx, r.ID)
		}
	}
	e.log.Info("torrent interface up: client restarted")
	return nil
}

// Close stops everything. Persists state first.
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
	e.wg.Wait()
	e.persistAll(context.Background())
	e.mu.Lock()
	cl := e.cl
	e.cl = nil
	for _, h := range e.handles {
		h.closeStop()
		e.uploaded.Add(h.uploadedNow())
	}
	e.handles = map[int]*handle{}
	e.mu.Unlock()
	if cl != nil {
		cl.Close()
	}
	if e.completion != nil {
		e.completion.Close()
	}
	return nil
}

// Uploaded returns bytes of torrent data ever written to peers (must be 0).
func (e *Engine) Uploaded() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.uploaded.Load()
	for _, h := range e.handles {
		n += h.uploadedNow()
	}
	return n
}

// ListenAddrs lists the client's local sockets (diagnostics/tests).
func (e *Engine) ListenAddrs() []net.Addr {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cl == nil {
		return nil
	}
	return e.cl.ListenAddrs()
}

func (e *Engine) publish(name string, data any) {
	if e.bus != nil {
		e.bus.Publish(name, data)
	}
}

func (e *Engine) emitUpdated(ctx context.Context, id int) {
	if v, err := e.View(ctx, id); err == nil {
		e.publish("torrent.updated", v)
	}
}

// PlaysCacheUsed is what the streaming cache takes on disk: the data of what
// was watched and the video converted for the browser.
func (e *Engine) PlaysCacheUsed(ctx context.Context) int64 {
	return e.cacheUse.get(e.playsDir(), 10*time.Second)
}

var _ = strings.TrimSpace
var _ dto.Torrent
