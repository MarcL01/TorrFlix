package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gravity-zero/mkvgo/mkv"
	"github.com/gravity-zero/mkvgo/mp4"

	"github.com/torrflix/torrflix/internal/media"
)

// The packager turns a file whose codecs the device can decode, but whose
// container it can't play (MKV, mostly), into HLS without ffmpeg: mkvgo plans
// the presentation from the header and the Cues index, then builds each
// segment on request by copying that stretch of the file's samples into
// fragmented MP4. The original video, audio (5.1 included) and text subtitles
// pass through untouched, and every segment stands on its own: seeking is just
// asking for another one.

const (
	pkgMax       = 8                // plans kept (one per file being watched)
	pkgBuild     = 90 * time.Second // how long a plan may take to read a torrent's header and index
	pkgRetry     = time.Minute      // how long a failed plan is remembered before trying again
	pkgPlaybackW = 20 * time.Second // how long Playback waits for a plan before answering without it
)

// pkgContainers are the containers mkvgo can package.
var pkgContainers = map[string]bool{".mkv": true, ".webm": true, ".mp4": true, ".m4v": true, ".mov": true}

type pkgEntry struct {
	done chan struct{}
	plan *mp4.HLSPlan
	err  error
	at   time.Time // when the build finished
	used time.Time
}

type pkgCache struct {
	mu sync.Mutex
	m  map[[2]int]*pkgEntry
}

// pkgPlan returns the file's packaging plan, building it once (in the
// background, so a client giving up doesn't waste the work for the next one).
func (h *Handler) pkgPlan(ctx context.Context, tid, idx int, name string) (*mp4.HLSPlan, error) {
	key := [2]int{tid, idx}
	c := &h.pkg
	c.mu.Lock()
	e := c.m[key]
	if e != nil {
		select {
		case <-e.done:
			if e.err != nil && time.Since(e.at) > pkgRetry {
				e = nil // try again: the torrent may have found peers since
			}
		default:
		}
	}
	if e == nil {
		if c.m == nil {
			c.m = map[[2]int]*pkgEntry{}
		}
		if len(c.m) >= pkgMax {
			var oldK [2]int
			var old *pkgEntry
			for k, x := range c.m {
				if old == nil || x.used.Before(old.used) {
					oldK, old = k, x
				}
			}
			delete(c.m, oldK)
		}
		e = &pkgEntry{done: make(chan struct{})}
		c.m[key] = e
		go func() {
			bctx, cancel := context.WithTimeout(context.Background(), pkgBuild)
			defer cancel()
			e.plan, e.err = mp4.PlanHLS(bctx, name, mp4.Options{
				FS:              h.torrentFS(tid, idx),
				StreamFromFS:    true,
				SourceAccess:    mp4.SourceNetwork, // reads may wait on peers: no read-ahead, batched audio
				SkipUnsupported: true,
				SegmentMs:       6000,
			})
			if e.err != nil {
				h.Log.Info("hls packaging unavailable", "torrent", tid, "file", idx, "err", e.err)
			}
			c.mu.Lock()
			e.at = time.Now()
			c.mu.Unlock()
			close(e.done)
		}()
	}
	e.used = time.Now()
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.plan, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// torrentFS lets mkvgo read one torrent file (whatever path it asks for)
// through the engine: from disk once complete, otherwise piece by piece,
// prioritised around what is being read.
func (h *Handler) torrentFS(tid, idx int) *mkv.FS {
	open := func(ctx context.Context) (mkv.ReadSeekCloser, error) {
		m, err := h.Eng.OpenFile(ctx, tid, idx)
		if err != nil {
			return nil, err
		}
		if sc, ok := m.ReadSeekCloser.(interface{ SetContext(context.Context) }); ok {
			sc.SetContext(ctx)
		}
		return m.ReadSeekCloser, nil
	}
	return &mkv.FS{
		Open:        func(string) (mkv.ReadSeekCloser, error) { return open(context.Background()) },
		OpenContext: func(ctx context.Context, _ string) (mkv.ReadSeekCloser, error) { return open(ctx) },
		Stat: func(string) (fs.FileInfo, error) {
			v, err := h.Eng.View(context.Background(), tid)
			if err != nil {
				return nil, err
			}
			for _, f := range v.Files {
				if f.Index == idx {
					return fileInfo{name: f.Name, size: f.Size}, nil
				}
			}
			return nil, fs.ErrNotExist
		},
	}
}

// fileInfo describes a torrent file to mkvgo. The modification time is fixed:
// a torrent's content never changes, and the file moving from the swarm to
// disk mid-playback mustn't look like a different source.
type fileInfo struct {
	name string
	size int64
}

func (f fileInfo) Name() string       { return f.name }
func (f fileInfo) Size() int64        { return f.size }
func (f fileInfo) Mode() fs.FileMode  { return 0o444 }
func (f fileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f fileInfo) IsDir() bool        { return false }
func (f fileInfo) Sys() any           { return nil }

// pkgOffer fills in Playback's packaged-HLS fields when the file can be
// packaged: its URL and the codec strings of the video and audio renditions
// (video first, the default audio next), which the player checks against what
// the device decodes.
func (h *Handler) pkgOffer(ctx context.Context, tid, idx int, name, tok string, pi ProbeInfo) (url string, codecs []string) {
	if !pkgContainers[media.Ext(name)] {
		return "", nil
	}
	wctx, cancel := context.WithTimeout(ctx, pkgPlaybackW)
	defer cancel()
	plan, err := h.pkgPlan(wctx, tid, idx, name)
	if err != nil {
		return "", nil
	}
	var video string
	var audio []string
	for _, c := range plan.Codecs() {
		switch {
		case !c.Known:
			return "", nil // the playlist can't name it, so a player can't check it
		case c.Type == mkv.VideoTrack && video == "":
			video = c.RFC6381
		case c.Type == mkv.AudioTrack:
			audio = append(audio, c.RFC6381)
		}
	}
	if video == "" || (pi.Audio != "" && len(audio) == 0) {
		return "", nil // no video, or the only audio has no MP4 form (TrueHD)
	}
	return fmt.Sprintf("/hls/%s/pkg/master.m3u8", tok), append([]string{video}, audio...)
}

var (
	reWholeSub   = regexp.MustCompile(`^sub\d+\.vtt$`)
	reIFrameLine = regexp.MustCompile(`(?m)^#EXT-X-I-FRAME-STREAM-INF:.*\n?`)
	reSubLine    = regexp.MustCompile(`(?m)^#EXT-X-MEDIA:TYPE=SUBTITLES,.*\n?`)
	reSubAttr    = regexp.MustCompile(`,SUBTITLES="[^"]*"`)
)

// pkgMaster adapts mkvgo's master playlist to a torrent. The I-frame playlist
// goes: a player fetches it for scrub thumbnails, which would ask the swarm for
// keyframes all over the file. Subtitle renditions stay only when the file's
// Cues index them; without that a subtitle segment deep into the file is found
// by scanning the file from the start.
func pkgMaster(master []byte, keepSubs bool) []byte {
	out := reIFrameLine.ReplaceAll(master, nil)
	if !keepSubs {
		out = reSubLine.ReplaceAll(out, nil)
		out = reSubAttr.ReplaceAll(out, nil)
	}
	return out
}

// pkgSubsIndexed reports whether every subtitle rendition of the plan can be
// served from the Cues index.
func pkgSubsIndexed(plan *mp4.HLSPlan) bool {
	n := bytes.Count(plan.MasterPlaylist(), []byte("#EXT-X-MEDIA:TYPE=SUBTITLES,"))
	return n == 0 || int(plan.Stats().SubtitleCueIndexed) >= n
}

// pkgServe answers /hls/{token}/pkg/{name}: the playlists, init segments and
// media segments of the packaged presentation.
func (h *Handler) pkgServe(w http.ResponseWriter, r *http.Request, tid, idx int, name string) {
	if name == "manifest.mpd" || reWholeSub.MatchString(name) || strings.HasPrefix(name, "iframe") {
		http.NotFound(w, r) // not linked from what we serve (see pkgMaster)
		return
	}
	v, err := h.Eng.View(r.Context(), tid)
	if err != nil {
		h.fail(w, err)
		return
	}
	file := ""
	for _, f := range v.Files {
		if f.Index == idx {
			file = f.Name
		}
	}
	plan, err := h.pkgPlan(r.Context(), tid, idx, file)
	if err != nil {
		if r.Context().Err() == nil {
			http.Error(w, "this file can't be packaged for HLS", http.StatusConflict)
		}
		return
	}
	if name == "master.m3u8" {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(pkgMaster(plan.MasterPlaylist(), pkgSubsIndexed(plan)))
		return
	}
	rh, err := plan.Open(r.Context(), name)
	if errors.Is(err, mp4.ErrNoResource) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			h.Log.Warn("hls package", "torrent", tid, "file", idx, "resource", name, "err", err)
			http.Error(w, "segment unavailable", http.StatusBadGateway)
		}
		return
	}
	defer rh.Close()
	w.Header().Set("Content-Type", rh.ContentType())
	w.Header().Set("Content-Length", strconv.FormatInt(rh.Size(), 10))
	w.Header().Set("ETag", rh.ETag())
	if strings.HasSuffix(name, ".m3u8") {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	if r.Method == http.MethodHead {
		return
	}
	// A segment is copied from the torrent as it is written: if that fails
	// midway the connection must break rather than end in a short, clean body.
	if _, err := rh.WriteTo(r.Context(), w); err != nil {
		if r.Context().Err() == nil && !errors.Is(err, io.ErrClosedPipe) {
			h.Log.Warn("hls package", "torrent", tid, "file", idx, "resource", name, "err", err)
		}
		panic(http.ErrAbortHandler)
	}
}
