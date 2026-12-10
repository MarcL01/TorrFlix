package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/gravity-zero/mkvgo/matroska"
)

func TestHLSPlanCopyCutsOnKeyframesNearTheTarget(t *testing.T) {
	got := hlsPlan(20, []float64{0, 2, 4, 5.9, 7, 13, 14}, true)
	if want := []float64{0, 5.9, 13}; !slices.Equal(got, want) {
		t.Fatalf("plan = %v; want %v", got, want)
	}
	// A long gap between keyframes makes one long segment: copying can't cut elsewhere.
	if got := hlsPlan(30, []float64{0, 20}, true); !slices.Equal(got, []float64{0, 20}) {
		t.Fatalf("long gap: %v", got)
	}
	// No cut in the last half second.
	if got := hlsPlan(12.2, []float64{0, 6, 12}, true); !slices.Equal(got, []float64{0, 6}) {
		t.Fatalf("tail: %v", got)
	}
}

func TestHLSPlanGrid(t *testing.T) {
	if got := hlsPlan(20, nil, false); !slices.Equal(got, []float64{0, 6, 12, 18}) {
		t.Fatalf("grid: %v", got)
	}
	if got := hlsPlan(18.3, nil, false); !slices.Equal(got, []float64{0, 6, 12}) {
		t.Fatalf("grid tail: %v", got)
	}
}

func TestHLSPlaylist(t *testing.T) {
	pl := hlsPlaylist([]float64{0, 5.9, 13}, 20)
	for _, want := range []string{"#EXT-X-TARGETDURATION:8\n", "#EXT-X-PLAYLIST-TYPE:VOD", `#EXT-X-MAP:URI="init.mp4"`,
		"#EXTINF:5.900,\n0.m4s\n", "#EXTINF:7.100,\n1.m4s\n", "#EXTINF:7.000,\n2.m4s\n", "#EXT-X-ENDLIST"} {
		if !strings.Contains(pl, want) {
			t.Errorf("missing %q in\n%s", want, pl)
		}
	}
}

func TestSegmentFor(t *testing.T) {
	b := []float64{0, 6, 12}
	for in, want := range map[float64]int{0: 0, 5.95: 1, 5.8: 0, 6: 1, 11.99: 2, 100: 2} {
		if got := segmentFor(b, in); got != want {
			t.Errorf("segmentFor(%v) = %d; want %d", in, got, want)
		}
	}
}

// fakeRemux is a fragmented MP4 like ffmpeg's: one video track (timescale
// 1000), a 2-second fragment per keyframe, time stamps kept at their place in
// the file, from `from` to `to` seconds.
func fakeRemux(t *testing.T, from, to float64) []byte {
	t.Helper()
	var buf bytes.Buffer
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")
	if err := init.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	for ts := from; ts < to; ts += 2 {
		f, err := mp4.CreateFragment(uint32(ts/2)+1, 1)
		if err != nil {
			t.Fatal(err)
		}
		f.AddFullSample(mp4.FullSample{Sample: mp4.Sample{Dur: 2000, Size: 4}, DecodeTime: uint64(ts * 1000), Data: []byte{1, 2, 3, 4}})
		if err := f.Encode(&buf); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

// fragmentTimes lists the decode times (seconds) of the fragments in a segment.
func fragmentTimes(t *testing.T, seg []byte) []float64 {
	t.Helper()
	var out []float64
	r := bytes.NewReader(seg)
	for {
		box, typ, err := readBox(r)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if typ == "moof" {
			dt, err := fragmentTime(box, 1)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, float64(dt)/1000)
		}
	}
}

type fakeLaunches struct {
	mu    sync.Mutex
	froms []int
}

func (f *fakeLaunches) record(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.froms = append(f.froms, n)
}

func (f *fakeLaunches) list() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.froms)
}

func newFakeSession(t *testing.T, duration float64) (*hlsSession, *fakeLaunches) {
	s := newHLSSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Duration: duration})
	var l fakeLaunches
	s.launch = func(ctx context.Context, p *hlsProducer) error {
		l.record(p.from)
		return s.consume(ctx, p, bytes.NewReader(fakeRemux(t, s.bounds[p.from], duration)))
	}
	t.Cleanup(s.stop)
	return s, &l
}

func TestHLSSessionServesSegmentsInOrder(t *testing.T) {
	s, launches := newFakeSession(t, 20)
	ctx := context.Background()
	init, err := s.initSegment(ctx)
	if err != nil || !bytes.Contains(init[:16], []byte("ftyp")) || !bytes.Contains(init, []byte("moov")) {
		t.Fatalf("init: %v %q", err, init[:min(16, len(init))])
	}
	want := [][]float64{{0, 2, 4}, {6, 8, 10}, {12, 14, 16}, {18}}
	for n, w := range want {
		seg, err := s.segment(ctx, n)
		if err != nil {
			t.Fatalf("segment %d: %v", n, err)
		}
		if got := fragmentTimes(t, seg); !slices.Equal(got, w) {
			t.Fatalf("segment %d holds fragments %v; want %v", n, got, w)
		}
	}
	if _, err := s.segment(ctx, 4); !errors.Is(err, errHLSRange) {
		t.Fatalf("past the end: %v", err)
	}
	if got := launches.list(); !slices.Equal(got, []int{0}) {
		t.Fatalf("ffmpeg runs %v; want one from segment 0", got)
	}
}

func TestHLSSessionRestartsForAJumpAndPausesWhenAhead(t *testing.T) {
	s, launches := newFakeSession(t, 600) // 100 segments
	ctx := context.Background()
	if _, err := s.segment(ctx, 0); err != nil {
		t.Fatal(err)
	}
	// ffmpeg must stop producing about hlsAhead segments past the newest request.
	time.Sleep(200 * time.Millisecond)
	s.mu.Lock()
	next, done := s.prod.next, s.prod.done
	s.mu.Unlock()
	if done || next > hlsAhead+1 {
		t.Fatalf("producer ran ahead to segment %d (done=%v); want it paused near %d", next, done, hlsAhead)
	}

	seg, err := s.segment(ctx, 50) // a seek far ahead: ffmpeg restarts there
	if err != nil {
		t.Fatal(err)
	}
	if got := fragmentTimes(t, seg); !slices.Equal(got, []float64{300, 302, 304}) {
		t.Fatalf("segment 50 holds %v", got)
	}
	if got := launches.list(); !slices.Equal(got, []int{0, 50}) {
		t.Fatalf("ffmpeg runs %v; want 0 then 50", got)
	}
	if _, err := s.segment(ctx, 51); err != nil { // the next one comes from the same run
		t.Fatal(err)
	}
	if got := launches.list(); len(got) != 2 {
		t.Fatalf("segment 51 restarted ffmpeg: %v", got)
	}
}

func TestHLSSessionDropsRequestsASeekMadeObsolete(t *testing.T) {
	s := newHLSSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Duration: 600})
	t.Cleanup(s.stop)
	s.launch = func(ctx context.Context, p *hlsProducer) error {
		if p.from == 5 { // a slow start: nothing until it is cancelled
			<-ctx.Done()
			return ctx.Err()
		}
		return s.consume(ctx, p, bytes.NewReader(fakeRemux(t, s.bounds[p.from], 600)))
	}
	errc := make(chan error, 1)
	go func() {
		_, err := s.segment(context.Background(), 5)
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := s.segment(context.Background(), 50); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, errHLSStale) {
			t.Fatalf("old request: %v; want errHLSStale", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the request for segment 5 kept waiting after the seek")
	}
}

func TestRemuxArgsKeepTime(t *testing.T) {
	a := RemuxArgs(RemuxOptions{Input: "in", Start: 754.01, Video: VideoHVC1, KeepTime: true})
	j := strings.Join(a, " ")
	if !strings.Contains(j, "-ss 754.010 -i in") || !strings.Contains(j, "-output_ts_offset 754.010") ||
		!strings.Contains(j, "-avoid_negative_ts make_non_negative") || strings.Contains(j, "make_zero") || !strings.Contains(j, "+frag_discont") {
		t.Fatalf("args: %s", j)
	}
}

// TORRFLIX_TEST_FFMPEG=/path/to/ffmpeg TORRFLIX_TEST_MKV=/path/to/file.mkv runs the
// real pipeline: each segment must start where the playlist says it does.
func TestHLSWithRealFFmpeg(t *testing.T) {
	ff, path := os.Getenv("TORRFLIX_TEST_FFMPEG"), os.Getenv("TORRFLIX_TEST_MKV")
	if ff == "" || path == "" {
		t.Skip("set TORRFLIX_TEST_FFMPEG and TORRFLIX_TEST_MKV")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := matroska.ReadMeta(context.Background(), f, path, matroska.WithKeyframeIndex())
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	pi := fromContainer(c)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer srv.Close()
	out := t.TempDir()
	modes := []string{VideoHVC1, VideoH264}
	gpu, err := detectNVENC(ff)
	if err == nil {
		modes = append(modes, "gpu") // H.264 again, encoded with NVENC
	} else {
		t.Logf("no NVENC: %v", err)
	}
	for _, mode := range modes {
		key := hlsKey{1, 0, mode}
		if mode == "gpu" {
			key.mode = VideoH264
		}
		s := newHLSSession(key, pi)
		if mode == "gpu" {
			s.gpu = gpu
		}
		s.input, s.ffmpeg = srv.URL+"/media.mkv", ff
		s.onFailed = func(err error, stderr string) { t.Errorf("%s: ffmpeg: %v\n%s", mode, err, stderr) }
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		init, err := s.initSegment(ctx)
		if err != nil {
			t.Fatalf("%s init: %v", mode, err)
		}
		_, moov, _ := bytes.Cut(init, []byte("moov"))
		vid, scale, err := videoTrack(append(init[len(init)-len(moov)-8:len(init)-len(moov)], moov...))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{0, 1, 2, len(s.bounds) / 2, len(s.bounds)/2 + 1, 3} {
			t0 := time.Now()
			seg, err := s.segment(ctx, n)
			if err != nil {
				t.Fatalf("%s segment %d: %v", mode, n, err)
			}
			var first, last float64 = -1, 0
			r := bytes.NewReader(seg)
			for {
				box, typ, err := readBox(r)
				if err != nil {
					break
				}
				if typ == "moof" {
					dt, _ := fragmentTime(box, vid)
					ts := float64(dt) / float64(scale)
					if first < 0 {
						first = ts
					}
					last = ts
				}
			}
			end := pi.Duration
			if n+1 < len(s.bounds) {
				end = s.bounds[n+1]
			}
			t.Logf("%s segment %3d: plan %8.3f-%8.3f, fragments %8.3f..%8.3f, %5d KB, %v", mode, n, s.bounds[n], end, first, last, len(seg)>>10, time.Since(t0).Round(time.Millisecond))
			// Presentation times sit a few frames after the plan (B-frame delay, which
			// the edit list in init.mp4 takes back); never before it, never past its end.
			if first < s.bounds[n]-0.15 || first > s.bounds[n]+0.25 || last >= end {
				t.Errorf("%s segment %d does not match the plan", mode, n)
			}
			_ = os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-%d.m4s", mode, n)), seg, 0o644)
		}
		_ = os.WriteFile(filepath.Join(out, mode+"-init.mp4"), init, 0o644)
		cancel()
		s.stop()
	}
	t.Logf("segments written to %s", out)
}

// With the same variables, ffmpeg's own HLS reader must decode the playlist
// from the start and from the middle without errors.
func TestHLSPlaylistDecodesInFFmpeg(t *testing.T) {
	ff, path := os.Getenv("TORRFLIX_TEST_FFMPEG"), os.Getenv("TORRFLIX_TEST_MKV")
	if ff == "" || path == "" {
		t.Skip("set TORRFLIX_TEST_FFMPEG and TORRFLIX_TEST_MKV")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := matroska.ReadMeta(context.Background(), f, path, matroska.WithKeyframeIndex())
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	pi := fromContainer(c)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer src.Close()
	for _, mode := range []string{VideoHVC1, VideoH264} {
		s := newHLSSession(hlsKey{1, 0, mode}, pi)
		s.input, s.ffmpeg = src.URL+"/media.mkv", ff
		hls := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := strings.TrimPrefix(r.URL.Path, "/")
			var b []byte
			var err error
			switch {
			case name == "index.m3u8":
				_, _ = io.WriteString(w, hlsPlaylist(s.bounds, pi.Duration))
				return
			case name == "init.mp4":
				b, err = s.initSegment(r.Context())
			default:
				n, _ := strconv.Atoi(strings.TrimSuffix(name, ".m4s"))
				b, err = s.segment(r.Context(), n)
			}
			if err != nil {
				http.Error(w, err.Error(), 503)
				return
			}
			_, _ = w.Write(b)
		}))
		for _, at := range []string{"0", "1700"} {
			t0 := time.Now()
			cmd := exec.Command(ff, "-hide_banner", "-v", "error", "-ss", at, "-i", hls.URL+"/index.m3u8", "-t", "15", "-f", "null", "-")
			out, err := cmd.CombinedOutput()
			t.Logf("%s from %ss: %v in %v %s", mode, at, err, time.Since(t0).Round(time.Millisecond), strings.TrimSpace(string(out)))
			if err != nil || len(bytes.TrimSpace(out)) > 0 {
				t.Errorf("%s from %ss: ffmpeg reported problems", mode, at)
			}
		}
		hls.Close()
		s.stop()
	}
}

// TORRFLIX_TEST_SERVE=127.0.0.1:8097 (plus the two variables above) serves the
// file as HLS at /<mode>/index.m3u8 for a few minutes, to try in a browser.
func TestHLSServeForBrowser(t *testing.T) {
	addr, ff, path := os.Getenv("TORRFLIX_TEST_SERVE"), os.Getenv("TORRFLIX_TEST_FFMPEG"), os.Getenv("TORRFLIX_TEST_MKV")
	if addr == "" || ff == "" || path == "" {
		t.Skip("set TORRFLIX_TEST_SERVE, TORRFLIX_TEST_FFMPEG and TORRFLIX_TEST_MKV")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := matroska.ReadMeta(context.Background(), f, path, matroska.WithKeyframeIndex())
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	pi := fromContainer(c)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer src.Close()
	sessions := map[string]*hlsSession{}
	for _, mode := range []string{VideoHVC1, VideoH264} {
		s := newHLSSession(hlsKey{1, 0, mode}, pi)
		s.input, s.ffmpeg = src.URL+"/media.mkv", ff
		s.onFailed = func(err error, stderr string) { t.Logf("%s ffmpeg: %v %s", mode, err, stderr) }
		sessions[mode] = s
		defer s.stop()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<!doctype html><video id=v controls muted playsinline style="width:640px"></video>`)
	})
	mux.HandleFunc("GET /{mode}/{file}", func(w http.ResponseWriter, r *http.Request) {
		s := sessions[r.PathValue("mode")]
		if s == nil {
			http.NotFound(w, r)
			return
		}
		name := r.PathValue("file")
		var b []byte
		var err error
		switch {
		case name == "index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, hlsPlaylist(s.bounds, pi.Duration))
			return
		case name == "init.mp4":
			b, err = s.initSegment(r.Context())
		default:
			n, _ := strconv.Atoi(strings.TrimSuffix(name, ".m4s"))
			b, err = s.segment(r.Context(), n)
		}
		t.Logf("%s %s -> %d bytes %v", r.PathValue("mode"), name, len(b), err)
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(b)
	})
	srv := &http.Server{Addr: addr, Handler: mux}
	go func() { time.Sleep(4 * time.Minute); _ = srv.Close() }()
	t.Logf("serving on http://%s/", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

func TestHLSDiskCacheServesWithoutFFmpeg(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ih", "0-h264")
	s, _ := newFakeSession(t, 20)
	s.useDisk(dir)
	ctx := context.Background()
	init, err := s.initSegment(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var segs [][]byte
	for n := range 4 {
		b, err := s.segment(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		segs = append(segs, b)
	}
	// Writes happen in the background.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "3.m4s")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("segments never reached the disk")
		}
	}
	time.Sleep(50 * time.Millisecond) // let the other writers finish their renames

	// A new session (after a restart, or for a later visit) reads them back.
	again := newHLSSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Duration: 20})
	again.launch = func(context.Context, *hlsProducer) error {
		t.Error("ffmpeg started although every segment was on disk")
		return nil
	}
	t.Cleanup(again.stop)
	again.useDisk(dir)
	if b, err := again.initSegment(ctx); err != nil || !bytes.Equal(b, init) {
		t.Fatalf("init from disk: %v", err)
	}
	for n := range 4 {
		if b, err := again.segment(ctx, n); err != nil || !bytes.Equal(b, segs[n]) {
			t.Fatalf("segment %d from disk: %v", n, err)
		}
	}

	// Another plan (other duration, so other cuts) must not reuse those files.
	other := newHLSSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Duration: 30})
	other.useDisk(dir)
	if _, ok := other.fromDisk(0); ok {
		t.Fatal("segments of an old plan were reused")
	}
}

func TestPruneConvertedDropsLeastRecentlyUsed(t *testing.T) {
	root := t.TempDir()
	mk := func(name string, age time.Duration) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "0.m4s"), make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		_ = os.Chtimes(dir, at, at)
		return dir
	}
	oldest := mk("a/0-h264", 3*time.Hour)
	playing := mk("b/0-copy", 2*time.Hour) // old, but being watched
	recent := mk("c/1-copy", time.Minute)
	pruneConverted(root, 2500, map[string]bool{playing: true}) // must free 500: the oldest idle one goes
	for dir, want := range map[string]bool{oldest: false, playing: true, recent: true} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s kept=%v, want %v", dir, err == nil, want)
		}
	}
	pruneConverted(root, 1500, nil)
	if _, err := os.Stat(filepath.Join(root, "a")); err == nil {
		t.Error("empty torrent folder kept")
	}
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never written", filepath.Base(path))
		}
	}
}

// waitSettled waits until the session's ffmpeg run has ended and every segment
// it made is on disk. The writes run in the background in no particular
// order: the last segment's file can appear before earlier ones.
func waitSettled(t *testing.T, s *hlsSession) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		settled := s.prod != nil && s.prod.done && len(s.unsaved) == 0
		s.mu.Unlock()
		if settled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("conversion never settled")
		}
	}
}

func TestHLSDiskCacheFillsTheWholeFileAndSkipsWhatIsThere(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ih", "0-h264")
	// 600 s: 100 segments. One request at the start converts all of them into
	// the cache, not just the few ahead of the player.
	s, launches := newFakeSession(t, 600)
	s.useDisk(dir)
	if _, err := s.segment(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, s)
	waitFile(t, filepath.Join(dir, "99.m4s"))
	if got := launches.list(); !slices.Equal(got, []int{0}) {
		t.Fatalf("ffmpeg runs %v; want one from 0", got)
	}
	s.stop()

	// Another session finds 0..39 missing and 40..99 cached: it converts
	// 0..39 and stops at the cached rest instead of converting it again.
	for n := 0; n < 40; n++ {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(n)+".m4s"))
	}
	again, launches2 := newFakeSession(t, 600)
	again.useDisk(dir)
	if _, err := again.segment(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, again) // ends at 40, where the cached rest begins
	waitFile(t, filepath.Join(dir, "39.m4s"))
	if got := launches2.list(); !slices.Equal(got, []int{0}) {
		t.Fatalf("ffmpeg runs %v; want one from 0", got)
	}

	// With a hole in the middle, the run jumps from the first cached segment
	// to the next missing one.
	for _, n := range []int{50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60} {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(n)+".m4s"))
	}
	third, launches3 := newFakeSession(t, 600)
	third.useDisk(dir)
	if _, err := third.segment(context.Background(), 45); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, third)
	waitFile(t, filepath.Join(dir, "60.m4s"))
	// 45 comes from the cache, and ffmpeg starts on the hole right after it.
	if got := launches3.list(); !slices.Equal(got, []int{50}) {
		t.Fatalf("ffmpeg runs %v; want one from 50, the hole", got)
	}
}

func TestHandlerCloseStopsSessionsForGood(t *testing.T) {
	h := &Handler{Signer: NewSigner([]byte("secret")), FFmpeg: &FFmpeg{Path: "ffmpeg"}, LocalBase: "http://127.0.0.1:1"}
	s, err := h.hlsSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Duration: 600}, "")
	if err != nil {
		t.Fatal(err)
	}
	var launches fakeLaunches
	killed := make(chan struct{})
	s.launch = func(ctx context.Context, p *hlsProducer) error {
		launches.record(p.from)
		<-ctx.Done() // ffmpeg that never answers: killed through its context
		close(killed)
		return ctx.Err()
	}
	errc := make(chan error, 1)
	go func() {
		_, err := s.segment(context.Background(), 3)
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() { h.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close hangs")
	}
	select {
	case <-killed:
	case <-time.After(2 * time.Second):
		t.Fatal("ffmpeg not stopped")
	}
	select {
	case err := <-errc:
		if !errors.Is(err, errHLSStale) {
			t.Fatalf("waiting request: %v; want errHLSStale", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a request kept waiting on a stopped session")
	}
	// A request still holding the stopped session can't start ffmpeg again.
	if _, err := s.segment(context.Background(), 40); !errors.Is(err, errHLSStale) {
		t.Fatalf("stopped session: %v", err)
	}
	if got := launches.list(); !slices.Equal(got, []int{3}) {
		t.Fatalf("ffmpeg runs %v; want only the first", got)
	}
	if _, err := h.hlsSession(hlsKey{2, 0, VideoH264}, ProbeInfo{Duration: 600}, ""); !errors.Is(err, errHLSClosed) {
		t.Fatalf("new session after Close: %v", err)
	}
}
