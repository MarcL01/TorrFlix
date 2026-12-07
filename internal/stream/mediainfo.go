package stream

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/gravity-zero/mkvgo/matroska"

	"github.com/torrflix/torrflix/internal/media"
)

// infoCache remembers what was learnt about a file (the header doesn't change).
type infoCache struct {
	mu sync.Mutex
	m  map[[2]int]ProbeInfo
}

func (c *infoCache) get(tid, idx int) (ProbeInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pi, ok := c.m[[2]int{tid, idx}]
	return pi, ok
}

func (c *infoCache) put(tid, idx int, pi ProbeInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[[2]int]ProbeInfo{}
	}
	c.m[[2]int{tid, idx}] = pi
}

// mediaInfo describes a file's codecs, duration and (for MKV/WebM) keyframes.
// Matroska headers are read directly (a few hundred KB, even on a torrent that
// has barely started); anything else goes to ffprobe when it is installed.
func (h *Handler) mediaInfo(ctx context.Context, tid, idx int, name string) ProbeInfo {
	if pi, ok := h.info.get(tid, idx); ok {
		return pi
	}
	var pi ProbeInfo
	var err error
	switch media.Ext(name) {
	case ".mkv", ".webm", ".mka":
		pi, err = h.readMatroska(ctx, tid, idx, name)
	default:
		err = errNoProbe
	}
	if (err != nil || pi.Video == "") && h.FFmpeg != nil && h.FFmpeg.ProbePath != "" && h.LocalBase != "" {
		tok := h.Signer.Sign(Claims{TorrentID: tid, FileIndex: idx, Expires: time.Now().Add(time.Hour)})
		pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		pi, err = h.FFmpeg.Probe(pctx, fmt.Sprintf("%s/s/%s/%s", h.LocalBase, tok, url.PathEscape(name)))
		cancel()
	}
	if err != nil && err != errNoProbe {
		h.Log.Warn("media info", "torrent", tid, "file", idx, "err", err)
		return ProbeInfo{}
	}
	if pi.Video != "" || pi.Duration > 0 {
		h.info.put(tid, idx, pi)
	}
	return pi
}

var errNoProbe = fmt.Errorf("no way to probe this file")

func (h *Handler) readMatroska(ctx context.Context, tid, idx int, name string) (ProbeInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	m, err := h.Eng.OpenFile(ctx, tid, idx)
	if err != nil {
		return ProbeInfo{}, err
	}
	defer m.Close()
	if sc, ok := m.ReadSeekCloser.(interface{ SetContext(context.Context) }); ok {
		sc.SetContext(ctx)
	}
	c, err := matroska.ReadMeta(ctx, m, name, matroska.WithKeyframeIndex())
	if err != nil {
		return ProbeInfo{}, err
	}
	return fromContainer(c), nil
}

func fromContainer(c *matroska.Container) ProbeInfo {
	var pi ProbeInfo
	for _, t := range c.Tracks {
		switch {
		case t.Type == matroska.VideoTrack && pi.Video == "":
			pi.Video = matroska.FFprobeCodecName(t.Codec)
			if t.VideoBitDepth != nil {
				pi.Depth = int(*t.VideoBitDepth)
			}
		case t.Type == matroska.AudioTrack && pi.Audio == "":
			pi.Audio = matroska.FFprobeCodecName(t.Codec)
		}
	}
	pi.Duration = float64(c.DurationMs) / 1000
	if len(c.Keyframes) > 1 {
		pi.Keyframes = make([]float64, len(c.Keyframes))
		for i, k := range c.Keyframes {
			pi.Keyframes[i] = float64(k) / 1000
		}
	}
	return pi
}
