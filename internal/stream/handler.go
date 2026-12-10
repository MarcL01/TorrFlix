package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/media"
	"github.com/torrflix/torrflix/internal/release"
	"github.com/torrflix/torrflix/internal/store"
)

// TokenTTL is the lifetime of signed cast / external-player URLs.
const TokenTTL = 12 * time.Hour

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// Handler serves /stream (including file and zip downloads), /s, /m3u and /sub.
type Handler struct {
	Eng    *engine.Engine
	DB     *store.DB
	Signer *Signer
	FFmpeg *FFmpeg
	Log    *slog.Logger
	// LocalBase is the loopback base URL (http://127.0.0.1:8470) used for ffprobe.
	LocalBase string
	// ConvertedMax caps the disk cache of converted (HLS) segments; 0 means
	// ConvertedMaxDefault.
	ConvertedMax int64

	info infoCache
	hls  hlsSessions
	pkg  pkgCache
}

// Register attaches the raw routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /stream/{tid}/{idx}/{name}", h.streamCookie)
	mux.HandleFunc("GET /stream/{tid}/zip/{name}", h.zipAll)
	mux.HandleFunc("GET /s/{token}/{name}", h.streamSigned)
	mux.HandleFunc("GET /m3u/{file}", h.m3u)
	mux.HandleFunc("GET /sub/{token}/{file}", h.subtitle)
	mux.HandleFunc("GET /hls/{token}/{mode}/{file}", h.hlsServe)
}

func (h *Handler) streamCookie(w http.ResponseWriter, r *http.Request) {
	tid, err1 := strconv.Atoi(r.PathValue("tid"))
	idx, err2 := strconv.Atoi(r.PathValue("idx"))
	if err1 != nil || err2 != nil {
		http.NotFound(w, r)
		return
	}
	if r.PathValue("name") == "remux.mp4" {
		h.remux(w, r, tid, idx)
		return
	}
	h.serve(w, r, tid, idx)
}

func (h *Handler) streamSigned(w http.ResponseWriter, r *http.Request) {
	c, err := h.Signer.Verify(r.PathValue("token"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if c.Scope == ScopeZip {
		h.zip(w, r, c.TorrentID)
		return
	}
	if r.PathValue("name") == "remux.mp4" {
		h.remux(w, r, c.TorrentID, c.FileIndex)
		return
	}
	h.serve(w, r, c.TorrentID, c.FileIndex)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, tid, idx int) {
	m, err := h.Eng.OpenFile(r.Context(), tid, idx)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer m.Close()
	if sc, ok := m.ReadSeekCloser.(interface{ SetContext(context.Context) }); ok {
		sc.SetContext(r.Context())
	}
	w.Header().Set("Content-Type", m.Mime)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, no-store")
	if r.URL.Query().Get("download") == "1" {
		serveDownload(w, r, m)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(m.Name)))
	http.ServeContent(w, r, m.Name, m.ModTime, m.ReadSeekCloser)
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, engine.ErrNotFound), errors.Is(err, engine.ErrBadFile):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, engine.ErrSuspended):
		http.Error(w, "torrent interface is down", http.StatusServiceUnavailable)
	case errors.Is(err, engine.ErrMoving):
		http.Error(w, engine.ErrMoving.Error(), http.StatusConflict)
	default:
		// The details (paths, peers) stay in the log.
		h.Log.Warn("stream", "err", err)
		http.Error(w, "the file could not be streamed", http.StatusBadGateway)
	}
}

// remux streams the file as fragmented MP4 through ffmpeg. Query parameters:
// v (copy | hvc1 | h264, see RemuxOptions), audio (aac | copy) and t, the
// position in seconds to start from (how the player seeks: a new request).
func (h *Handler) remux(w http.ResponseWriter, r *http.Request, tid, idx int) {
	if h.FFmpeg == nil || !h.FFmpeg.Available {
		http.Error(w, "ffmpeg is not available on this server", http.StatusNotImplemented)
		return
	}
	q := r.URL.Query()
	o := RemuxOptions{Video: VideoCopy, AudioAAC: q.Get("audio") != "copy"}
	switch v := q.Get("v"); v {
	case VideoHVC1, VideoH264:
		o.Video = v
	}
	if t, err := strconv.ParseFloat(q.Get("t"), 64); err == nil && t > 0 && t < 1e6 {
		o.Start = t
	}
	if r.Method == http.MethodHead { // no ffmpeg run for headers
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}
	m, err := h.Eng.OpenFile(r.Context(), tid, idx)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer m.Close()
	pipe := h.LocalBase == ""
	if !pipe {
		// Read over our own range-capable HTTP stream, so ffmpeg can jump straight
		// to the start position (and to the index at the end of an MP4).
		tok := h.Signer.Sign(Claims{TorrentID: tid, FileIndex: idx, Expires: time.Now().Add(TokenTTL)})
		o.Input = fmt.Sprintf("%s/s/%s/%s", h.LocalBase, tok, url.PathEscape(m.Name))
	} else if sc, ok := m.ReadSeekCloser.(interface{ SetContext(context.Context) }); ok {
		sc.SetContext(r.Context())
	}
	start := func(o RemuxOptions) (*exec.Cmd, io.ReadCloser, *strings.Builder, error) {
		cmd := exec.CommandContext(r.Context(), h.FFmpeg.Path, RemuxArgs(o)...)
		if pipe {
			cmd.Stdin = io.NewSectionReader(readerAt{m}, 0, m.Size)
		}
		stderr := &strings.Builder{}
		cmd.Stderr = stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, nil, err
		}
		return cmd, stdout, stderr, cmd.Start()
	}
	o.GPU, o.MaxWidth = h.FFmpeg.gpuFor(o.Video), h.FFmpeg.maxWidth()
	cmd, stdout, stderr, err := start(o)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	buf := make([]byte, 64<<10)
	n, rerr := stdout.Read(buf)
	for n == 0 && o.GPU != nil && r.Context().Err() == nil {
		// The GPU couldn't take it (a source NVDEC can't decode, every NVENC
		// session busy): nothing has been sent yet, so step down and start over.
		werr := cmd.Wait()
		o.GPU = o.GPU.fallback()
		h.Log.Warn("remux: GPU conversion failed, retrying", "torrent", tid, "file", idx, "on", gpuMode(o.GPU), "err", werr,
			"ffmpeg", strings.TrimSpace(stderr.String()))
		if cmd, stdout, stderr, err = start(o); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		n, rerr = stdout.Read(buf)
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	fl, _ := w.(http.Flusher)
	for {
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if rerr != nil {
			break
		}
		n, rerr = stdout.Read(buf)
	}
	if err := cmd.Wait(); err != nil && r.Context().Err() == nil {
		h.Log.Warn("remux", "torrent", tid, "file", idx, "video", o.Video, "gpu", o.GPU != nil, "start", o.Start, "err", err,
			"ffmpeg", strings.TrimSpace(stderr.String()))
	}
}

// readerAt adapts a sequential ReadSeeker to ReaderAt for io.SectionReader.
type readerAt struct{ m *engine.Media }

func (r readerAt) ReadAt(p []byte, off int64) (int, error) {
	if _, err := r.m.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.m, p)
}

// m3u serves an EXTM3U playlist for one signed file.
func (h *Handler) m3u(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSuffix(r.PathValue("file"), ".m3u")
	c, err := h.Signer.VerifyScope(token, ScopePlay)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	v, err := h.Eng.View(r.Context(), c.TorrentID)
	if err != nil || c.FileIndex >= len(v.Files) {
		http.NotFound(w, r)
		return
	}
	var f dto.TorrentFile
	for _, x := range v.Files {
		if x.Index == c.FileIndex {
			f = x
		}
	}
	title := h.title(r.Context(), c.TorrentID, v.Name)
	w.Header().Set("Content-Type", "audio/x-mpegurl")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.m3u"`, safeName(title)))
	fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1,%s\n%s/s/%s/%s\n", strings.ReplaceAll(title, "\n", " "), origin(r), token, url.PathEscape(f.Name))
}

// Origin is overridden by the API layer's trusted-proxy aware derivation via context.
type originKey struct{}

// WithOrigin stores the externally visible origin for m3u URL generation.
func WithOrigin(ctx context.Context, o string) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

var originFn = func(r *http.Request) string {
	if o, ok := r.Context().Value(originKey{}).(string); ok && o != "" {
		return o
	}
	sch := "http"
	if r.TLS != nil {
		sch = "https"
	}
	return sch + "://" + r.Host
}

func origin(r *http.Request) string { return strings.TrimRight(originFn(r), "/") }

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
}

func (h *Handler) title(ctx context.Context, tid int, fallback string) string {
	row, err := h.DB.Torrents.Get(tid)
	if err != nil {
		return fallback
	}
	return TitleOf(row)
}

// TitleOf builds a display title for a torrent.
func TitleOf(row *store.Torrent) string {
	t := row.SourceTitle
	if t == "" {
		t = row.Name
	}
	if row.MetaType != nil && *row.MetaType == "series" && row.Season != nil && row.Episode != nil {
		return fmt.Sprintf("%s S%02dE%02d", release.Parse(t).Title, *row.Season, *row.Episode)
	}
	return t
}

// subtitle serves WebVTT converted from a subtitle file of the token's torrent.
func (h *Handler) subtitle(w http.ResponseWriter, r *http.Request) {
	c, err := h.Signer.VerifyScope(r.PathValue("token"), ScopePlay)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	idx, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), ".vtt"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	v, err := h.Eng.View(r.Context(), c.TorrentID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var f *dto.TorrentFile
	for i := range v.Files {
		if v.Files[i].Index == idx && v.Files[i].IsSubtitle {
			f = &v.Files[i]
		}
	}
	if f == nil || f.Size > 8<<20 {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := h.Eng.Play(ctx, c.TorrentID, idx); err != nil {
		h.fail(w, err)
		return
	}
	m, err := h.Eng.OpenFile(ctx, c.TorrentID, idx)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer m.Close()
	if sc, ok := m.ReadSeekCloser.(interface{ SetContext(context.Context) }); ok {
		sc.SetContext(ctx)
	}
	data, err := io.ReadAll(io.LimitReader(m, 8<<20))
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	vtt := ToVTT(media.Ext(f.Name), data)
	if shift, err := strconv.ParseFloat(r.URL.Query().Get("shift"), 64); err == nil && shift > 0 && shift < 1e6 {
		vtt = ShiftVTT(vtt, shift) // the remuxed video was restarted this far in
	}
	_, _ = w.Write(vtt)
}

// ---- playback description ----------------------------------------------

// Playback builds the Playback DTO for a file. base is the externally visible origin.
func (h *Handler) Playback(ctx context.Context, userID, profileID, tid, idx int, base string) (dto.Playback, error) {
	base = strings.TrimRight(base, "/")
	v, err := h.Eng.View(ctx, tid)
	if err != nil {
		return dto.Playback{}, err
	}
	var f *dto.TorrentFile
	for i := range v.Files {
		if v.Files[i].Index == idx {
			f = &v.Files[i]
		}
	}
	if f == nil {
		return dto.Playback{}, engine.ErrBadFile
	}
	tok := h.Signer.Sign(Claims{TorrentID: tid, FileIndex: idx, UserID: userID, Expires: time.Now().Add(TokenTTL)})
	name := url.PathEscape(f.Name)
	pb := dto.Playback{
		StreamURL: fmt.Sprintf("/stream/%d/%d/%s", tid, idx, name),
		CastURL:   fmt.Sprintf("%s/s/%s/%s", base, tok, name),
		M3UURL:    fmt.Sprintf("%s/m3u/%s.m3u", base, tok),
		Mime:      media.MIME(f.Name),
		Subtitles: []dto.Subtitle{},
		Title:     h.title(ctx, tid, v.Name),
		Poster:    v.Poster, Background: v.Background,
	}
	pi := h.mediaInfo(ctx, tid, idx, f.Name)
	pb.VideoCodec, pb.VideoBitDepth, pb.DurationSec = pi.Video, pi.BitDepth(), pi.Duration
	pb.BrowserPlayable = browserPlayable(f.Name, pi)
	if !pb.BrowserPlayable && h.FFmpeg != nil && h.FFmpeg.Available {
		audio := "aac"
		if pi.Audio == "aac" || pi.Audio == "mp3" {
			audio = "copy" // already fine for every browser
		}
		pb.RemuxURL = fmt.Sprintf("/stream/%d/%d/remux.mp4?audio=%s", tid, idx, audio)
		if pi.Duration > 0 && h.LocalBase != "" {
			pb.HLSURL = fmt.Sprintf("/hls/%s/", tok)
			pb.HLSCopy = len(pi.Keyframes) > 1
		}
	}
	if !pb.BrowserPlayable {
		pb.PackageURL, pb.PackageCodecs = h.pkgOffer(ctx, tid, idx, f.Name, tok, pi)
	}
	for _, s := range v.Files {
		if !s.IsSubtitle {
			continue
		}
		label := strings.TrimSuffix(s.Name, path.Ext(s.Name))
		pb.Subtitles = append(pb.Subtitles, dto.Subtitle{Label: label, Lang: GuessLang(s.Name),
			URL: fmt.Sprintf("/sub/%s/%d.vtt", tok, s.Index)})
	}
	if profileID <= 0 {
		return pb, nil // no profile selected: no resume position
	}
	if wp, err := h.DB.Progress.First(func(w *store.WatchProgress) bool {
		return w.ProfileID == profileID && w.TorrentID == tid && w.FileIndex == idx
	}); err == nil {
		if p := wp.ResumeAt(); p > 0 {
			pb.ResumeAt = &p
		}
	}
	return pb, nil
}

// browserPlayable decides whether a file can be fed to <video> directly: by its
// probed codecs when ffprobe answered, else by container and release-name hints.
func browserPlayable(name string, pi ProbeInfo) bool {
	if !media.BrowserPlayableContainer(name) {
		return false
	}
	if pi.Video != "" {
		okV := (pi.Video == "h264" && pi.BitDepth() <= 8) || pi.Video == "vp8" || pi.Video == "vp9" || pi.Video == "av1"
		okA := pi.Audio == "" || pi.Audio == "aac" || pi.Audio == "mp3" || pi.Audio == "opus" || pi.Audio == "vorbis" || pi.Audio == "flac"
		return okV && okA
	}
	rel := release.Parse(name)
	switch rel.Audio {
	case "DD", "DD+", "DD 5.1", "DD+ 5.1", "DD 7.1", "DD+ 7.1", "AC3", "DTS", "DTS-HD", "DTS:X", "TrueHD", "Atmos":
		return false
	}
	return rel.Codec != "HEVC" && rel.Codec != "XVID"
}
