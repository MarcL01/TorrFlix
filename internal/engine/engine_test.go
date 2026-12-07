package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"

	"github.com/torrflix/torrflix/internal/db"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/events"
)

type fixture struct {
	eng      *Engine
	bus      *events.Broker
	seeder   *torrent.Client
	seedT    *torrent.Torrent
	hash     string
	content  []byte
	magnet   string
	dl       string
	tcpPort  int
	seedPath string
}

func newFixture(t *testing.T, seedFile string, withSeeder bool) *fixture {
	t.Helper()
	f := &fixture{}
	root := t.TempDir()
	if withSeeder {
		seedDir := filepath.Join(root, "seed")
		os.MkdirAll(seedDir, 0o755)
		f.content = make([]byte, 3<<20)
		rand.Read(f.content)
		f.seedPath = filepath.Join(seedDir, seedFile)
		if err := os.WriteFile(f.seedPath, f.content, 0o644); err != nil {
			t.Fatal(err)
		}
		info := metainfo.Info{PieceLength: 256 << 10}
		if err := info.BuildFromFilePath(f.seedPath); err != nil {
			t.Fatal(err)
		}
		ib, _ := bencode.Marshal(info)
		mi := &metainfo.MetaInfo{InfoBytes: ib}
		scfg := torrent.NewDefaultClientConfig()
		scfg.DataDir = seedDir
		scfg.NoDHT = true
		scfg.Seed = true
		scfg.DisableUTP = true
		scfg.DisableIPv6 = true
		scfg.NoDefaultPortForwarding = true
		scfg.ListenHost = func(string) string { return "127.0.0.1" }
		scfg.ListenPort = 0
		scfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: seedDir, PieceCompletion: storage.NewMapPieceCompletion(), UsePartFiles: someFalse()})
		cl, err := torrent.NewClient(scfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.Close() })
		tt, err := cl.AddTorrent(mi)
		if err != nil {
			t.Fatal(err)
		}
		<-tt.GotInfo()
		tt.VerifyData()
		f.seeder, f.seedT = cl, tt
		for _, a := range cl.ListenAddrs() {
			if a.Network() == "tcp" {
				f.tcpPort = a.(*net.TCPAddr).Port
			}
		}
		f.hash = mi.HashInfoBytes().HexString()
		f.magnet = fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s&x.pe=127.0.0.1:%d", f.hash, seedFile, f.tcpPort)
	}
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	f.bus = events.NewBroker()
	f.dl = filepath.Join(root, "downloads")
	f.eng = New(Config{DataDir: filepath.Join(root, "data"), DownloadsDir: f.dl, PlaysCacheMax: 1 << 30, MaxConnections: 50,
		DHT: false, PEX: false, MetadataTimeout: 20 * time.Second, ListenHost: "127.0.0.1"}, d.Client, f.bus, nil, nil)
	if err := f.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.eng.Close() })
	return f
}

func waitStatus(t *testing.T, f *fixture, id int, want string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	var last string
	for time.Now().Before(deadline) {
		v, err := f.eng.View(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		last = v.Status + " " + v.Error
		if v.Status == want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("status never became %q (last %q)", want, last)
}

func TestDownloadCompletesDropsAndNeverUploads(t *testing.T) {
	f := newFixture(t, "movie.mp4", true)
	ch, cancel := f.bus.Subscribe()
	defer cancel()
	row, err := f.eng.Add(context.Background(), AddRequest{Magnet: f.magnet, Mode: "download", Title: "Test Movie"})
	if err != nil {
		t.Fatal(err)
	}
	// Idempotent by info hash.
	again, err := f.eng.Add(context.Background(), AddRequest{Magnet: f.magnet, Mode: "download"})
	if err != nil || again.ID != row.ID {
		t.Fatalf("not idempotent: %v %v", again, err)
	}
	waitStatus(t, f, row.ID, "completed", 30*time.Second)

	got, err := os.ReadFile(filepath.Join(f.dl, "movie.mp4"))
	if err != nil || !bytes.Equal(got, f.content) {
		t.Fatalf("downloaded file wrong: %v", err)
	}
	// Dropped from the swarm shortly after completion (never seed).
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.eng.mu.Lock()
		n := len(f.eng.handles)
		f.eng.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("torrent still in client after completion")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if up := f.eng.Uploaded(); up != 0 {
		t.Fatalf("engine uploaded %d bytes", up)
	}
	// The seeder never received a data chunk from us.
	st := f.seedT.Stats()
	if st.BytesReadData.Int64() != 0 {
		t.Fatalf("seeder read %d data bytes from the engine", st.BytesReadData.Int64())
	}
	// Events: progress/updated were published and the final state is completed. The
	// magnet carried no size, yet every update with files and every progress event
	// reports the real total (the UI showed "359 MB / 0 B" when it didn't).
	var sawCompleted, sawFiles bool
	want := int64(len(f.content))
drain:
	for {
		select {
		case ev := <-ch:
			switch d := ev.Data.(type) {
			case dto.Torrent:
				sawCompleted = true
				if len(d.Files) > 0 {
					sawFiles = true
					if d.Size != want {
						t.Fatalf("torrent.updated with files has size %d, want %d", d.Size, want)
					}
				}
			case dto.TorrentProgressEvent:
				if d.Size != want {
					t.Fatalf("torrent.progress size %d, want %d", d.Size, want)
				}
			}
		default:
			break drain
		}
	}
	if !sawCompleted || !sawFiles {
		t.Fatalf("torrent.updated events: any=%v withFiles=%v", sawCompleted, sawFiles)
	}
	v, _ := f.eng.View(context.Background(), row.ID)
	if v.Progress != 1 || len(v.Files) != 1 || !v.Files[0].IsVideo || v.Files[0].Size != int64(len(f.content)) {
		t.Fatalf("bad view: %+v", v)
	}
	// Served from disk after completion.
	m, err := f.eng.OpenFile(context.Background(), row.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	// closed below before deleting (Windows cannot delete open files)
	buf := make([]byte, 16)
	if _, err := m.Read(buf); err != nil || !bytes.Equal(buf, f.content[:16]) {
		t.Fatalf("read from disk: %v", err)
	}
	m.Close()
	// Delete with files.
	if err := f.eng.Delete(context.Background(), row.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.dl, "movie.mp4")); !os.IsNotExist(err) {
		t.Fatal("file not deleted")
	}
}

func TestPlayStreamsWhileDownloading(t *testing.T) {
	f := newFixture(t, "clip.mkv", true)
	row, err := f.eng.Add(context.Background(), AddRequest{Magnet: f.magnet, Mode: "play"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := f.eng.WaitMetadata(ctx, row.ID, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Play(ctx, row.ID, 0); err != nil {
		t.Fatal(err)
	}
	m, err := f.eng.OpenFile(ctx, row.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Seek into the middle and read through the torrent reader.
	if _, err := m.Seek(1<<20, 0); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	n, err := readFull(m, buf)
	if err != nil || n != len(buf) || !bytes.Equal(buf, f.content[1<<20:1<<20+4096]) {
		t.Fatalf("stream read mismatch (n=%d err=%v)", n, err)
	}
	m.Close()
	if f.eng.Uploaded() != 0 {
		t.Fatal("uploaded bytes")
	}
	// Plays live under data_dir/plays, promotion moves them to downloads.
	v, _ := f.eng.View(ctx, row.ID)
	if v.Mode != "play" {
		t.Fatal(v.Mode)
	}
	if err := f.eng.Promote(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f, row.ID, "completed", 30*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(filepath.Join(f.dl, "clip.mkv")); err == nil && bytes.Equal(b, f.content) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("promoted download not moved to downloads dir")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readFull(r interface{ Read([]byte) (int, error) }, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// TestInboundConnectionsRefused: the engine opens no TCP listener and its uTP socket refuses
// every incoming peer connection.
func TestInboundConnectionsRefused(t *testing.T) {
	f := newFixture(t, "x.mp4", true)
	ctx := context.Background()
	// A torrent we want but cannot get (no peers): the seeder knows our address and dials us.
	row, err := f.eng.Add(ctx, AddRequest{Magnet: "magnet:?xt=urn:btih:" + f.hash, Mode: "download"})
	if err != nil {
		t.Fatal(err)
	}
	_ = row
	addrs := f.eng.ListenAddrs()
	if len(addrs) == 0 {
		t.Fatal("no sockets")
	}
	var udpPort int
	for _, a := range addrs {
		if strings.Contains(a.Network(), "tcp") {
			t.Fatalf("engine listens on TCP: %v", a)
		}
		if ua, ok := a.(*net.UDPAddr); ok {
			if !ua.IP.IsLoopback() {
				t.Fatalf("test engine socket not on loopback: %v", ua)
			}
			udpPort = ua.Port
		}
	}
	if udpPort == 0 {
		t.Fatalf("no udp socket in %v", addrs)
	}
	// Nothing accepts TCP on the engine's port number.
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", udpPort), time.Second); err == nil {
		c.Close()
		t.Fatal("TCP connection to engine port succeeded")
	}
	// Now let the seeder dial the engine's uTP socket directly (it also has uTP disabled, so use
	// a second uTP-capable client).
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = t.TempDir()
	cfg.NoDHT, cfg.ListenPort, cfg.NoDefaultPortForwarding = true, 0, true
	cfg.DisableTCP = true
	cfg.DisableIPv6 = true
	cfg.Seed = true
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cl2, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer cl2.Close()
	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(f.seedPath); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	t2, err := cl2.AddTorrent(&metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	t2.AddPeers([]torrent.PeerInfo{{Addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: udpPort}, Trusted: true}})
	time.Sleep(4 * time.Second)
	if n := t2.Stats().ActivePeers; n != 0 {
		t.Fatalf("engine accepted an inbound uTP connection (%d active peers on the dialer)", n)
	}
}
