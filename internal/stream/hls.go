package stream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"
)

// HLS turns the ffmpeg remux into an on-demand (VOD) playlist: Safari, iOS and
// AirPlay receivers play it natively, with the whole timeline and seeking.
//
// The playlist is planned up front from the duration (and, to pass video through
// untouched, the keyframe times: segments have to start on one). Segments are cut
// from a running ffmpeg remux by the time stamp of each fragment. A request far
// from what ffmpeg is producing restarts it there; ffmpeg is paused when it gets
// too far ahead of playback, and sessions nobody asks for are stopped.
//
// Finished segments are also written to the streaming cache on disk, so going
// back (or watching again later) is served from there without ffmpeg.

const (
	hlsTarget = 6.0              // seconds per segment (cut on the keyframe nearest to it when copying)
	hlsAhead  = 8                // segments ffmpeg may run ahead of the newest request (no disk cache)
	hlsKeep   = 3                // segments kept in memory behind it
	hlsIdle   = 2 * time.Minute  // sessions idle this long are stopped…
	hlsFinish = 30 * time.Minute // …unless they are still copying the file into the cache
	hlsLook   = 100              // segments looked ahead for a hole to fill while serving from the cache
	hlsWait   = 90 * time.Second // longest a request waits for its segment
	hlsMax    = 6                // concurrent sessions
)

var (
	errHLSStale = errors.New("hls: request superseded by a seek")
	errHLSRange = errors.New("hls: no such segment")
)

// hlsPlan returns the start time of every segment. Copying video, segments
// start on keyframes, each as close to hlsTarget long as the keyframes allow;
// re-encoding (keyframes forced on the grid) they are exactly hlsTarget long.
func hlsPlan(duration float64, keyframes []float64, copyVideo bool) []float64 {
	b := []float64{0}
	if !copyVideo {
		for t := hlsTarget; t < duration-0.5; t += hlsTarget {
			b = append(b, t)
		}
		return b
	}
	last, prev := 0.0, -1.0 // current segment start; best keyframe seen since it
	for _, k := range keyframes {
		if k <= last+0.5 || k >= duration-0.5 {
			continue
		}
		for k >= last+hlsTarget {
			// Cut on whichever of this keyframe and the previous one is closer to the target.
			c := k
			if prev > last+1 && (last+hlsTarget)-prev < k-(last+hlsTarget) {
				c = prev
			}
			b, last, prev = append(b, c), c, -1
		}
		if k > last+0.5 {
			prev = k
		}
	}
	return b
}

// hlsPlaylist renders the VOD media playlist for a plan.
func hlsPlaylist(bounds []float64, duration float64) string {
	durs := make([]float64, len(bounds))
	target := 1.0
	for i, s := range bounds {
		end := duration
		if i+1 < len(bounds) {
			end = bounds[i+1]
		}
		durs[i] = end - s
		target = max(target, math.Ceil(durs[i]))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"init.mp4\"\n", int(target))
	for i, d := range durs {
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n%d.m4s\n", d, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

// segmentFor finds the segment a time stamp falls in (with a little slack for
// encoder rounding at the boundaries).
func segmentFor(bounds []float64, t float64) int {
	lo, hi := 0, len(bounds)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if bounds[mid] <= t+0.1 {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// ---- sessions --------------------------------------------------------------

type hlsKey struct {
	tid, idx int
	mode     string
}

type hlsProducer struct {
	gen        int
	from, next int // first segment, and the next one not yet complete
	cancel     context.CancelFunc
	done       bool
	err        error
	cur        int // segment being assembled
	buf        []byte
}

type hlsSession struct {
	key      hlsKey
	info     ProbeInfo
	bounds   []float64
	input    string                                          // URL ffmpeg reads
	ffmpeg   string                                          // ffmpeg binary
	gpu      *GPU                                            // encode H.264 on this GPU (nil: the CPU)
	maxWidth int                                             // shrink converted video wider than this
	launch   func(ctx context.Context, p *hlsProducer) error // runs a producer (replaced in tests)
	onFailed func(err error, stderr string)
	dir      string       // on-disk segment cache ("" = none)
	unsaved  map[int]bool // segments still being written to dir (kept in memory until then)

	mu      sync.Mutex
	changed chan struct{}
	init    []byte
	segs    map[int][]byte
	want    int // newest requested segment
	gen     int
	prod    *hlsProducer
	lastUse time.Time
	stopped bool // reaped or evicted: never starts ffmpeg again
}

func newHLSSession(key hlsKey, info ProbeInfo) *hlsSession {
	s := &hlsSession{key: key, info: info, changed: make(chan struct{}), segs: map[int][]byte{}, unsaved: map[int]bool{}, lastUse: time.Now()}
	s.bounds = hlsPlan(info.Duration, info.Keyframes, key.mode != VideoH264)
	s.launch = s.runFFmpeg
	return s
}

// useDisk sets up the on-disk segment cache in dir. Segments of an older plan
// (another TorrFlix version, other keyframes) are thrown away.
func (s *hlsSession) useDisk(dir string) {
	plan := fmt.Sprintf("v1 %s aac=%v %v\n", s.key.mode, s.info.Audio != "aac", s.bounds)
	if old, err := os.ReadFile(filepath.Join(dir, "plan")); err != nil || string(old) != plan {
		_ = os.RemoveAll(dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, "plan"), []byte(plan), 0o644); err != nil {
		return
	}
	now := time.Now()
	_ = os.Chtimes(dir, now, now) // last used, for pruning
	s.dir = dir
}

func (s *hlsSession) diskName(n int) string {
	if n < 0 {
		return "init.mp4"
	}
	return strconv.Itoa(n) + ".m4s"
}

// fromDisk reads segment n (-1: the init segment) from the disk cache.
func (s *hlsSession) fromDisk(n int) ([]byte, bool) {
	if s.dir == "" {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(s.dir, s.diskName(n)))
	return b, err == nil && len(b) > 0
}

// onDisk reports whether segment n is in the disk cache.
func (s *hlsSession) onDisk(n int) bool {
	if s.dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.dir, s.diskName(n)))
	return err == nil
}

// writeSegment stores a segment file atomically (never half written).
func writeSegment(dir, name string, b []byte) {
	final := filepath.Join(dir, name)
	if _, err := os.Stat(final); err == nil {
		return
	}
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
	}
}

// toDisk writes a finished segment (-1: init) to the disk cache in the background.
func (s *hlsSession) toDisk(n int, b []byte) {
	if s.dir == "" {
		return
	}
	dir, name := s.dir, s.diskName(n)
	go writeSegment(dir, name, b)
}

// keep files a finished segment: in memory, and in the disk cache, where it
// stays in memory until written. Call with mu held.
func (s *hlsSession) keep(n int, b []byte) {
	s.segs[n] = b
	if s.dir == "" {
		return
	}
	s.unsaved[n] = true
	dir, name := s.dir, s.diskName(n)
	go func() {
		writeSegment(dir, name, b)
		s.mu.Lock()
		delete(s.unsaved, n)
		s.evict()
		s.mu.Unlock()
	}()
}

// broadcast wakes everyone waiting for a change. Call with mu held.
func (s *hlsSession) broadcast() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// start replaces the producer with one starting at segment n (not once the
// session is stopped). Call with mu held.
func (s *hlsSession) start(n int) {
	if s.stopped {
		return
	}
	if s.prod != nil {
		s.prod.cancel()
	}
	s.gen++
	ctx, cancel := context.WithCancel(context.Background())
	p := &hlsProducer{gen: s.gen, from: n, next: n, cur: n, cancel: cancel}
	s.prod = p
	go func() {
		err := s.launch(ctx, p)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.prod == p && p.buf != nil && (err == nil || errors.Is(err, io.EOF)) {
			s.keep(p.cur, p.buf) // the last segment ends with the stream
			p.next, p.buf = p.cur+1, nil
		}
		p.done = true
		if ctx.Err() == nil && err != nil && !errors.Is(err, io.EOF) {
			p.err = err
		}
		s.broadcast()
	}()
}

// await waits for data that get (called with mu held) can return, starting or
// restarting ffmpeg at segment n when needed.
func (s *hlsSession) await(ctx context.Context, n int, get func() ([]byte, bool)) ([]byte, error) {
	deadline := time.NewTimer(hlsWait)
	defer deadline.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastUse = time.Now()
	mine := -1 // the producer generation this request is relying on
	for {
		if b, ok := get(); ok {
			return b, nil
		}
		if s.stopped {
			// A session that was stopped (idle, or making room) while this
			// request held it: the player's retry gets a live one.
			return nil, errHLSStale
		}
		p := s.prod
		switch {
		case p != nil && p.gen == mine && p.done:
			if p.err != nil {
				return nil, p.err
			}
			return nil, errHLSRange // ffmpeg finished without producing it
		case p != nil && !p.done && n >= p.from && n <= p.next+2:
			mine = p.gen // on its way
		case mine >= 0 && (p == nil || p.gen != mine):
			return nil, errHLSStale // a seek elsewhere replaced our producer: this request is obsolete
		default:
			s.start(n)
			mine = s.gen
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			s.mu.Lock()
			return nil, ctx.Err()
		case <-deadline.C:
			s.mu.Lock()
			return nil, fmt.Errorf("hls: segment %d not ready in %s", n, hlsWait)
		}
		s.mu.Lock()
	}
}

func (s *hlsSession) segment(ctx context.Context, n int) ([]byte, error) {
	if n < 0 || n >= len(s.bounds) {
		return nil, errHLSRange
	}
	s.mu.Lock()
	s.want = n
	s.lastUse = time.Now()
	s.evict()
	s.broadcast() // let a paused producer continue
	b, ok := s.segs[n]
	if ok {
		s.fillAfter(n)
	}
	s.mu.Unlock()
	if ok {
		return b, nil
	}
	if b, ok := s.fromDisk(n); ok {
		s.mu.Lock()
		s.fillAfter(n)
		s.mu.Unlock()
		return b, nil // converted before: no ffmpeg needed
	}
	return s.await(ctx, n, func() ([]byte, bool) {
		if b, ok := s.segs[n]; ok {
			return b, true
		}
		return s.fromDisk(n) // made, and already moved out of memory
	})
}

func (s *hlsSession) initSegment(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	if s.init == nil {
		if b, ok := s.fromDisk(-1); ok {
			s.init = b
		}
	}
	want := s.want
	s.mu.Unlock()
	return s.await(ctx, want, func() ([]byte, bool) { return s.init, s.init != nil })
}

// fillAfter keeps the cache filling while the player is served from it: with
// ffmpeg idle, it starts at the first segment missing after n, so playback
// doesn't run into the hole. Call with mu held.
func (s *hlsSession) fillAfter(n int) {
	if s.dir == "" || (s.prod != nil && !s.prod.done) {
		return
	}
	for m := n + 1; m < len(s.bounds) && m <= n+hlsLook; m++ {
		if _, ok := s.segs[m]; ok || s.onDisk(m) {
			continue
		}
		if s.prod != nil && s.prod.err != nil && s.prod.from == m {
			return // that failed already; the player's own request will retry
		}
		s.start(m)
		return
	}
}

// evict drops segments far from the newest request. Call with mu held.
func (s *hlsSession) evict() {
	for n := range s.segs {
		if (n < s.want-hlsKeep || n > s.want+hlsAhead+2) && !s.unsaved[n] {
			delete(s.segs, n)
		}
	}
}

// stop kills ffmpeg for good and wakes the requests waiting on it.
func (s *hlsSession) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.prod != nil {
		s.prod.cancel()
	}
	s.broadcast()
}

// ---- producing segments ------------------------------------------------------

func (s *hlsSession) runFFmpeg(ctx context.Context, p *hlsProducer) error {
	o := RemuxOptions{Input: s.input, Video: s.key.mode, AudioAAC: s.info.Audio != "aac", KeepTime: true, MaxWidth: s.maxWidth}
	if p.from > 0 {
		o.Start = s.bounds[p.from]
		if s.key.mode != VideoH264 {
			// Copying, ffmpeg starts at the last keyframe before -ss, and for
			// formats like MKV it looks about 0.13 s earlier still (to allow for
			// B-frames): aim far enough past the segment's keyframe to land on it.
			o.Start += 0.25
		}
	}
	s.mu.Lock()
	o.GPU = s.gpu
	s.mu.Unlock()
	stderr, produced, err, werr := s.ffmpegOnce(ctx, p, o)
	for !produced && werr != nil && o.GPU != nil && o.Video == VideoH264 && ctx.Err() == nil {
		// The GPU couldn't take it (a source NVDEC can't decode, every NVENC
		// session busy) before a single segment came out: step down, and stay
		// there for the rest of this session so seeks don't try again.
		o.GPU = o.GPU.fallback()
		s.mu.Lock()
		s.gpu = o.GPU
		s.mu.Unlock()
		if s.onFailed != nil {
			s.onFailed(fmt.Errorf("GPU conversion failed, retrying on %s: %w", gpuMode(o.GPU), werr), stderr)
		}
		stderr, produced, err, werr = s.ffmpegOnce(ctx, p, o)
	}
	if ctx.Err() == nil && werr != nil && s.onFailed != nil {
		s.onFailed(werr, stderr)
	}
	if err == nil {
		err = werr
	}
	return err
}

// ffmpegOnce runs ffmpeg once, filing what it writes: err is from reading its
// output, werr how ffmpeg exited, produced whether it wrote anything at all.
func (s *hlsSession) ffmpegOnce(ctx context.Context, p *hlsProducer, o RemuxOptions) (stderr string, produced bool, err, werr error) {
	cmd := exec.CommandContext(ctx, s.ffmpeg, RemuxArgs(o)...)
	var eb bytes.Buffer
	cmd.Stderr = &eb
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err, nil
	}
	if err := cmd.Start(); err != nil {
		return "", false, err, nil
	}
	cr := &countReader{r: out}
	err = s.consume(ctx, p, cr)
	werr = cmd.Wait()
	return eb.String(), cr.n > 0, err, werr
}

// countReader counts the bytes read through it.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// consume reads fragmented MP4 from r: the init segment (ftyp+moov) and then
// moof+mdat fragments, each filed under the segment its time stamp falls in.
func (s *hlsSession) consume(ctx context.Context, p *hlsProducer, r io.Reader) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var initBuf, moof []byte
	videoID, timescale := uint32(0), uint32(0)
	for {
		box, typ, err := readBox(br)
		if err != nil {
			return err
		}
		switch typ {
		case "ftyp":
			initBuf = append(initBuf[:0], box...)
		case "moov":
			initBuf = append(initBuf, box...)
			videoID, timescale, err = videoTrack(box)
			if err != nil {
				return err
			}
			s.mu.Lock()
			if s.init == nil {
				s.init = initBuf
				s.toDisk(-1, initBuf)
				s.broadcast()
			}
			s.mu.Unlock()
		case "moof":
			moof = box
		case "mdat":
			if moof == nil || timescale == 0 {
				continue
			}
			t, err := fragmentTime(moof, videoID)
			if err != nil {
				return err
			}
			frag := append(moof, box...)
			moof = nil
			if err := s.add(ctx, p, segmentFor(s.bounds, float64(t)/float64(timescale)), frag); err != nil {
				return err
			}
		}
	}
}

// add files a fragment and pauses while ffmpeg is far ahead of playback.
func (s *hlsSession) add(ctx context.Context, p *hlsProducer, seg int, frag []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prod != p {
		return context.Canceled
	}
	if seg < p.from {
		return nil // before where this run was asked to start (a seek landing early)
	}
	if seg > p.cur {
		if p.buf != nil {
			s.keep(p.cur, p.buf)
			s.evict()
			s.broadcast()
		}
		p.cur, p.next, p.buf = seg, seg, nil
		// Reached what an earlier run already converted: carry on after it
		// instead of converting it again.
		if s.onDisk(seg) {
			m := seg
			for m < len(s.bounds) && s.onDisk(m) {
				m++
			}
			if m >= len(s.bounds) {
				p.cancel() // the rest of the file is cached
				return context.Canceled
			}
			if m-seg >= 2 {
				s.start(m)
				return context.Canceled
			}
		}
	}
	p.buf = append(p.buf, frag...)
	// Without a disk cache, ffmpeg waits when it is far enough ahead of the
	// player (memory). With one, it converts the whole file into the cache as
	// fast as the torrent delivers, so the player finds segments ready and
	// seeking around is served from disk.
	for s.prod == p && s.dir == "" && p.next > s.want+hlsAhead {
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// readBox reads one whole top-level MP4 box.
func readBox(r io.Reader) ([]byte, string, error) {
	var hdr [16]byte
	if _, err := io.ReadFull(r, hdr[:8]); err != nil {
		return nil, "", err
	}
	size := uint64(binary.BigEndian.Uint32(hdr[:4]))
	typ := string(hdr[4:8])
	n := 8
	if size == 1 {
		if _, err := io.ReadFull(r, hdr[8:16]); err != nil {
			return nil, "", err
		}
		size, n = binary.BigEndian.Uint64(hdr[8:16]), 16
	}
	if size < uint64(n) || size > 1<<30 {
		return nil, "", fmt.Errorf("hls: bad %q box size %d", typ, size)
	}
	box := make([]byte, size)
	copy(box, hdr[:n])
	_, err := io.ReadFull(r, box[n:])
	return box, typ, err
}

// videoTrack finds the video track and its timescale in a moov box (the first
// track when there is no video).
func videoTrack(moov []byte) (uint32, uint32, error) {
	b, err := mp4.DecodeBox(0, bytes.NewReader(moov))
	if err != nil {
		return 0, 0, err
	}
	m, ok := b.(*mp4.MoovBox)
	if !ok || len(m.Traks) == 0 {
		return 0, 0, errors.New("hls: no tracks in the remux")
	}
	pick := m.Traks[0]
	for _, t := range m.Traks {
		if t.Mdia != nil && t.Mdia.Hdlr != nil && t.Mdia.Hdlr.HandlerType == "vide" {
			pick = t
			break
		}
	}
	if pick.Tkhd == nil || pick.Mdia == nil || pick.Mdia.Mdhd == nil {
		return 0, 0, errors.New("hls: incomplete track header")
	}
	return pick.Tkhd.TrackID, pick.Mdia.Mdhd.Timescale, nil
}

// fragmentTime is when a fragment's video (or first) track starts showing, in
// track timescale units: its decode time plus the first sample's composition
// offset (with B-frames a keyframe is decoded a few frames before it is shown,
// and the keyframe index and the playlist are in presentation time).
func fragmentTime(moof []byte, trackID uint32) (int64, error) {
	b, err := mp4.DecodeBox(0, bytes.NewReader(moof))
	if err != nil {
		return 0, err
	}
	m, ok := b.(*mp4.MoofBox)
	if !ok || len(m.Trafs) == 0 {
		return 0, errors.New("hls: empty fragment")
	}
	pick := m.Trafs[0]
	for _, t := range m.Trafs {
		if t.Tfhd != nil && t.Tfhd.TrackID == trackID {
			pick = t
		}
	}
	if pick.Tfdt == nil {
		return 0, errors.New("hls: fragment without a decode time")
	}
	t := int64(pick.Tfdt.BaseMediaDecodeTime())
	if pick.Trun != nil && len(pick.Trun.Samples) > 0 {
		t += int64(pick.Trun.Samples[0].CompositionTimeOffset)
	}
	return t, nil
}

// ---- HTTP -----------------------------------------------------------------------

// hlsSessions holds the running sessions.
type hlsSessions struct {
	mu     sync.Mutex
	m      map[hlsKey]*hlsSession
	reap   sync.Once
	closed bool
	done   chan struct{} // closed by Close: stops the reaper
	reaper sync.WaitGroup
}

// errHLSClosed: the server is shutting down.
var errHLSClosed = errors.New("hls: the server is shutting down")

// Close stops every HLS session (killing its ffmpeg) and the reaper, and
// refuses new sessions. Call it when the server shuts down.
func (h *Handler) Close() {
	hs := &h.hls
	hs.mu.Lock()
	if hs.closed {
		hs.mu.Unlock()
		return
	}
	hs.closed = true
	for k, s := range hs.m {
		s.stop()
		delete(hs.m, k)
	}
	if hs.done != nil {
		close(hs.done)
	}
	hs.mu.Unlock()
	hs.reaper.Wait()
}

func (h *Handler) hlsSession(key hlsKey, info ProbeInfo, infoHash string) (*hlsSession, error) {
	hs := &h.hls
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if hs.closed {
		return nil, errHLSClosed
	}
	hs.reap.Do(func() {
		hs.done = make(chan struct{})
		hs.reaper.Add(1)
		go h.reapHLS(hs.done)
	})
	if s, ok := hs.m[key]; ok {
		return s, nil
	}
	if hs.m == nil {
		hs.m = map[hlsKey]*hlsSession{}
	}
	if len(hs.m) >= hlsMax { // make room: stop the least recently used
		var oldest *hlsSession
		var oldestUse time.Time
		for _, s := range hs.m {
			s.mu.Lock()
			used := s.lastUse
			s.mu.Unlock()
			if oldest == nil || used.Before(oldestUse) {
				oldest, oldestUse = s, used
			}
		}
		oldest.stop()
		delete(hs.m, oldest.key)
	}
	s := newHLSSession(key, info)
	if root := h.convertedRoot(); root != "" && infoHash != "" {
		name := fmt.Sprintf("%d-%s", key.idx, key.mode)
		if w := h.FFmpeg.maxWidth(); key.mode == VideoH264 && w != DefaultMaxWidth {
			name += "-" + strconv.Itoa(w) // converted at another size: don't mix their segments
		}
		s.useDisk(filepath.Join(root, infoHash, name))
	}
	tok := h.Signer.Sign(Claims{TorrentID: key.tid, FileIndex: key.idx, Expires: time.Now().Add(TokenTTL)})
	s.input = fmt.Sprintf("%s/s/%s/media", h.LocalBase, tok)
	s.ffmpeg = h.FFmpeg.Path
	s.gpu, s.maxWidth = h.FFmpeg.gpuFor(key.mode), h.FFmpeg.maxWidth()
	s.onFailed = func(err error, stderr string) {
		h.Log.Warn("hls ffmpeg", "torrent", key.tid, "file", key.idx, "mode", key.mode, "err", err, "ffmpeg", strings.TrimSpace(stderr))
	}
	hs.m[key] = s
	return s, nil
}

func (h *Handler) reapHLS(done <-chan struct{}) {
	defer h.hls.reaper.Done()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-done:
			return
		case <-t.C:
		}
		h.hls.mu.Lock()
		active := map[string]bool{}
		for k, s := range h.hls.m {
			s.mu.Lock()
			since := time.Since(s.lastUse)
			// Copying into the cache is cheap: let it finish the file (for a
			// while) after the player went away. Converting to H.264 isn't.
			copying := s.dir != "" && s.key.mode != VideoH264 && s.prod != nil && !s.prod.done
			idle := since > hlsIdle && !(copying && since < hlsFinish)
			s.mu.Unlock()
			if idle {
				s.stop()
				delete(h.hls.m, k)
			}
			if s.dir != "" {
				now := time.Now()
				_ = os.Chtimes(s.dir, now, now)
				if !idle {
					active[s.dir] = true
				}
			}
		}
		h.hls.mu.Unlock()
		if n%10 == 0 {
			pruneConverted(h.convertedRoot(), h.convertedMax(), active)
		}
	}
}

// ConvertedMaxDefault caps the on-disk cache of converted segments when
// Handler.ConvertedMax is unset.
const ConvertedMaxDefault = 4 << 30

func (h *Handler) convertedRoot() string {
	if h.Eng == nil {
		return ""
	}
	return h.Eng.ConvertedDir()
}

func (h *Handler) convertedMax() int64 {
	if h.ConvertedMax > 0 {
		return h.ConvertedMax
	}
	return ConvertedMaxDefault
}

// pruneConverted deletes the least recently used converted files (one
// <infohash>/<file>-<mode> folder at a time) until the cache fits in max.
func pruneConverted(root string, max int64, active map[string]bool) {
	if root == "" {
		return
	}
	type entry struct {
		dir  string
		size int64
		used time.Time
	}
	var all []entry
	var total int64
	torrents, _ := os.ReadDir(root)
	for _, t := range torrents {
		files, _ := os.ReadDir(filepath.Join(root, t.Name()))
		if len(files) == 0 {
			_ = os.Remove(filepath.Join(root, t.Name()))
		}
		for _, f := range files {
			dir := filepath.Join(root, t.Name(), f.Name())
			st, err := os.Stat(dir)
			if err != nil || !st.IsDir() {
				continue
			}
			e := entry{dir: dir, used: st.ModTime()}
			segs, _ := os.ReadDir(dir)
			for _, sg := range segs {
				if i, err := sg.Info(); err == nil {
					e.size += i.Size()
				}
			}
			all = append(all, e)
			total += e.size
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].used.Before(all[j].used) })
	for _, e := range all {
		if total <= max {
			return
		}
		if active[e.dir] {
			continue
		}
		if os.RemoveAll(e.dir) == nil {
			total -= e.size
		}
	}
}

// hlsServe answers GET /hls/{token}/{mode}/{file}: index.m3u8, init.mp4 or <n>.m4s.
func (h *Handler) hlsServe(w http.ResponseWriter, r *http.Request) {
	c, err := h.Signer.VerifyScope(r.PathValue("token"), ScopePlay)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	mode := r.PathValue("mode")
	if mode == "pkg" {
		h.pkgServe(w, r, c.TorrentID, c.FileIndex, r.PathValue("file"))
		return
	}
	if mode != VideoCopy && mode != VideoHVC1 && mode != VideoH264 {
		http.NotFound(w, r)
		return
	}
	if h.FFmpeg == nil || !h.FFmpeg.Available || h.LocalBase == "" {
		http.Error(w, "ffmpeg is not available on this server", http.StatusNotImplemented)
		return
	}
	v, err := h.Eng.View(r.Context(), c.TorrentID)
	if err != nil {
		h.fail(w, err)
		return
	}
	name := ""
	for _, f := range v.Files {
		if f.Index == c.FileIndex {
			name = f.Name
		}
	}
	info := h.mediaInfo(r.Context(), c.TorrentID, c.FileIndex, name)
	if info.Duration <= 0 || (mode != VideoH264 && len(info.Keyframes) < 2) {
		http.Error(w, "the file's duration or keyframes are unknown; HLS isn't available for it", http.StatusConflict)
		return
	}
	s, err := h.hlsSession(hlsKey{c.TorrentID, c.FileIndex, mode}, info, v.InfoHash)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	file := r.PathValue("file")
	switch {
	case file == "index.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = io.WriteString(w, hlsPlaylist(s.bounds, info.Duration))
		return
	case file == "init.mp4":
		b, err := s.initSegment(r.Context())
		h.hlsWrite(w, r, "video/mp4", b, err)
	case strings.HasSuffix(file, ".m4s"):
		n, perr := strconv.Atoi(strings.TrimSuffix(file, ".m4s"))
		if perr != nil {
			http.NotFound(w, r)
			return
		}
		b, err := s.segment(r.Context(), n)
		h.hlsWrite(w, r, "video/iso.segment", b, err)
	default:
		http.NotFound(w, r)
	}
}

func (h *Handler) hlsWrite(w http.ResponseWriter, r *http.Request, ctype string, b []byte, err error) {
	switch {
	case err == nil:
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Header().Set("Cache-Control", "private, max-age=3600")
		if r.Method != http.MethodHead {
			_, _ = w.Write(b)
		}
	case errors.Is(err, errHLSRange):
		http.NotFound(w, r)
	case errors.Is(err, errHLSStale), r.Context().Err() != nil:
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	default:
		h.Log.Warn("hls", "path", r.URL.Path, "err", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
}
