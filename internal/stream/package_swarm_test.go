package stream

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"

	"github.com/torrflix/torrflix/internal/db"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/events"
)

// TORRFLIX_TEST_MKV=/path/to/file.mkv streams the file over a local swarm and
// serves it through the packaged-HLS route while it downloads. With
// TORRFLIX_TEST_FFMPEG=/path/to/ffmpeg the segments are also decoded.
func TestPackagedHLSOverASwarm(t *testing.T) {
	src := os.Getenv("TORRFLIX_TEST_MKV")
	if src == "" {
		t.Skip("set TORRFLIX_TEST_MKV to an .mkv file")
	}
	ctx := context.Background()

	// Seed the file from where it lies.
	t0 := time.Now()
	info := metainfo.Info{PieceLength: 4 << 20}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := &metainfo.MetaInfo{InfoBytes: ib}
	seedDir := filepath.Dir(src)
	scfg := torrent.NewDefaultClientConfig()
	scfg.DataDir = seedDir
	scfg.NoDHT, scfg.Seed, scfg.DisableUTP, scfg.DisableIPv6, scfg.NoDefaultPortForwarding = true, true, true, true, true
	scfg.ListenHost = func(string) string { return "127.0.0.1" }
	scfg.ListenPort = 0
	scfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: seedDir,
		PieceCompletion: storage.NewMapPieceCompletion(), UsePartFiles: g.Some(false)})
	seeder, err := torrent.NewClient(scfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seeder.Close() })
	st, err := seeder.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	if err := st.VerifyDataContext(ctx); err != nil {
		t.Fatal(err)
	}
	port := 0
	for _, a := range seeder.ListenAddrs() {
		if a.Network() == "tcp" {
			port = a.(*net.TCPAddr).Port
		}
	}
	t.Logf("seeding %s (%d MB) after %v", info.Name, info.TotalLength()>>20, time.Since(t0))

	// A fresh engine that has none of it.
	root := t.TempDir()
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(engine.Config{DataDir: filepath.Join(root, "data"), DownloadsDir: filepath.Join(root, "dl"), PlaysCacheMax: 8 << 30,
		MaxConnections: 50, MetadataTimeout: 20 * time.Second, ListenHost: "127.0.0.1"}, d.Client, events.NewBroker(), nil, nil)
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	magnet := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=x&x.pe=127.0.0.1:%d", mi.HashInfoBytes().HexString(), port)
	row, err := eng.Add(ctx, engine.AddRequest{Magnet: magnet, Mode: "play"})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.WaitMetadata(ctx, row.ID, 20*time.Second); err != nil {
		t.Fatal(err)
	}

	h := &Handler{Eng: eng, DB: d.Client, Signer: NewSigner([]byte("0123456789abcdef0123456789abcdef")),
		Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	t1 := time.Now()
	pb, err := h.Playback(ctx, 1, 0, row.ID, 0, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Playback in %v: browserPlayable=%v package=%q codecs=%v", time.Since(t1), pb.BrowserPlayable, pb.PackageURL, pb.PackageCodecs)
	if pb.PackageURL == "" || len(pb.PackageCodecs) < 2 {
		t.Fatal("no package offered")
	}
	base := srv.URL + strings.TrimSuffix(pb.PackageURL, "master.m3u8")
	get := func(name string) []byte {
		t.Helper()
		t2 := time.Now()
		res, err := http.Get(base + name)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %d %v %s", name, res.StatusCode, err, b)
		}
		t.Logf("%-22s %9d bytes in %v (%s)", name, len(b), time.Since(t2), res.Header.Get("Content-Type"))
		return b
	}
	master := string(get("master.m3u8"))
	if strings.Contains(master, "I-FRAME") {
		t.Fatal("master still names the I-frame playlist")
	}
	t.Logf("subtitle renditions kept: %d", strings.Count(master, "TYPE=SUBTITLES"))
	segs := regexp.MustCompile(`(?m)^seg\d+\.m4s$`).FindAllString(string(get("playlist.m3u8")), -1)
	asegs := regexp.MustCompile(`(?m)^seg_a1_\d+\.m4s$`).FindAllString(string(get("audio1.m3u8")), -1)
	if len(segs) < 10 || len(asegs) != len(segs) {
		t.Fatalf("%d video and %d audio segments", len(segs), len(asegs))
	}
	out := t.TempDir()
	write := func(file string, parts ...[]byte) string {
		p := filepath.Join(out, file)
		f, _ := os.Create(p)
		for _, b := range parts {
			f.Write(b)
		}
		f.Close()
		return p
	}
	vinit, ainit := get("init.mp4"), get("init_a1.mp4")
	mid := len(segs) / 2
	v := write("start.mp4", vinit, get(segs[0]), get(segs[1]))
	vm := write("mid.mp4", vinit, get(segs[mid]))
	a := write("audio.mp4", ainit, get(asegs[mid]))
	if strings.Contains(master, "TYPE=SUBTITLES") {
		sub := regexp.MustCompile(`(?m)^sub1_\d+\.vtt$`).FindAllString(string(get("sub1.m3u8")), -1)
		if len(sub) > mid {
			get(sub[mid])
		}
	}

	if ff := os.Getenv("TORRFLIX_TEST_FFMPEG"); ff != "" {
		for _, p := range []string{v, vm, a} {
			b, err := exec.Command(ff, "-v", "error", "-i", p, "-f", "null", "-").CombinedOutput()
			if err != nil || len(b) > 0 {
				t.Fatalf("ffmpeg can't decode %s: %v %s", filepath.Base(p), err, b)
			}
		}
		t.Log("ffmpeg decodes the start, the middle and the audio")
	}
}
