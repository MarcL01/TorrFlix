package stream

import (
	"archive/zip"
	"compress/flate"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
)

// attachment builds a Content-Disposition that makes browsers save the response
// as name (non-ASCII names are RFC 2231 encoded).
func attachment(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return "attachment"
}

// zipPath turns a torrent file path into a safe, relative zip entry name: no
// leading slash, no "..", forward slashes only (no zip-slip when extracted).
func zipPath(p string) string {
	p = path.Clean("/" + strings.ReplaceAll(p, `\`, "/"))
	return strings.TrimPrefix(p, "/")
}

// zippable returns the files that can go in a zip right now: selected and fully downloaded.
func zippable(t dto.Torrent) []dto.TorrentFile {
	var out []dto.TorrentFile
	for _, f := range t.Files {
		if f.Selected && f.BytesCompleted >= f.Size {
			out = append(out, f)
		}
	}
	return out
}

// Already-compressed media: deflating it saves well under 1% for a lot of CPU.
var storeExt = setOf(".mkv", ".mp4", ".m4v", ".avi", ".webm", ".mov", ".wmv", ".ts", ".m2ts", ".mts", ".mpg", ".mpeg", ".flv", ".3gp",
	".mp3", ".m4a", ".m4b", ".aac", ".flac", ".ogg", ".oga", ".opus", ".wma", ".ac3", ".eac3", ".dts",
	".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".heic",
	".zip", ".rar", ".7z", ".gz", ".tgz", ".xz", ".bz2", ".zst", ".lz4", ".cbz", ".cbr", ".epub")

// Text-like files compress very well.
var deflateExt = setOf(".srt", ".ass", ".ssa", ".vtt", ".sub", ".idx", ".smi", ".nfo", ".txt", ".md", ".json", ".xml", ".html", ".htm",
	".log", ".cue", ".m3u", ".m3u8", ".sfv", ".md5", ".sha1", ".sha256", ".csv", ".ini", ".yml", ".yaml", ".toml")

func setOf(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

const sampleSize = 1 << 20

type countWriter int64

func (c *countWriter) Write(p []byte) (int, error) { *c += countWriter(len(p)); return len(p), nil }

// compressible reports whether deflating r is worth the CPU: known types decide
// by extension; anything else is decided by fast-compressing a 1 MiB sample
// (worth it if that saves at least 10%). r is rewound afterwards.
func compressible(r io.ReadSeeker, name string) (bool, error) {
	ext := strings.ToLower(path.Ext(name))
	if storeExt[ext] {
		return false, nil
	}
	if deflateExt[ext] {
		return true, nil
	}
	var out countWriter
	fw, _ := flate.NewWriter(&out, flate.BestSpeed)
	n, err := io.CopyN(fw, r, sampleSize)
	if err != nil && err != io.EOF {
		return false, err
	}
	_ = fw.Close()
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	return n > 0 && float64(out) < 0.9*float64(n), nil
}

// serveDownload sends one file as an attachment. Compressible files go out
// gzip'd at the best level when the client accepts it; range requests (resumed
// downloads) and media get the bytes as they are.
func serveDownload(w http.ResponseWriter, r *http.Request, m *engine.Media) {
	w.Header().Set("Content-Disposition", attachment(m.Name))
	w.Header().Set("Vary", "Accept-Encoding")
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	if r.Header.Get("Range") == "" && acceptsGzip(r) {
		if ok, err := compressible(m, m.Name); err == nil && ok {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Del("Accept-Ranges")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodHead {
				return
			}
			gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
			if _, err := io.Copy(gz, m); err == nil {
				_ = gz.Close()
			}
			return
		}
	}
	http.ServeContent(w, r, m.Name, m.ModTime, m)
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(enc), "gzip") || strings.TrimSpace(enc) == "*" {
			q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}

type fileOpener interface {
	OpenFile(ctx context.Context, id, fileIdx int) (*engine.Media, error)
}

// writeZip streams files into a zip with no temp file. Each entry is deflated
// at the best level when that pays off and stored as is otherwise (video and
// other media are already compressed). Go's writer switches to zip64 on its own
// for files over 4 GiB.
func writeZip(ctx context.Context, w io.Writer, src fileOpener, tid int, files []dto.TorrentFile) error {
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, f := range files {
		m, err := src.OpenFile(ctx, tid, f.Index)
		if err != nil {
			return err
		}
		method := zip.Store
		if ok, err := compressible(m, f.Path); err != nil {
			m.Close()
			return err
		} else if ok {
			method = zip.Deflate
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: zipPath(f.Path), Method: method, Modified: m.ModTime})
		if err == nil {
			_, err = io.Copy(fw, m)
		}
		m.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// zipAll serves every finished file of a torrent as one .zip.
func (h *Handler) zipAll(w http.ResponseWriter, r *http.Request) {
	tid, err := strconv.Atoi(r.PathValue("tid"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.zip(w, r, tid)
}

// ZipAll is the file index of a signed link to every finished file as a zip.
const ZipAll = -1

// DownloadLink is a signed URL (no session cookie needed) that saves one file,
// or with ZipAll every finished file as a zip. An iOS home-screen app has to
// hand downloads to Safari, which does not share the app's login.
func (h *Handler) DownloadLink(ctx context.Context, userID, tid, idx int, base string) (string, error) {
	v, err := h.Eng.View(ctx, tid)
	if err != nil {
		return "", err
	}
	name, query := v.Name+".zip", ""
	if idx == ZipAll {
		if len(zippable(v)) == 0 {
			return "", engine.ErrBadFile
		}
	} else {
		name, query = "", "?download=1"
		for _, f := range v.Files {
			if f.Index == idx {
				name = f.Name
			}
		}
		if name == "" {
			return "", engine.ErrBadFile
		}
	}
	tok := h.Signer.Sign(Claims{TorrentID: tid, FileIndex: idx, UserID: userID, Expires: time.Now().Add(TokenTTL)})
	return fmt.Sprintf("%s/s/%s/%s%s", strings.TrimRight(base, "/"), tok, url.PathEscape(name), query), nil
}

func (h *Handler) zip(w http.ResponseWriter, r *http.Request, tid int) {
	t, err := h.Eng.View(r.Context(), tid)
	if err != nil {
		h.fail(w, err)
		return
	}
	files := zippable(t)
	if len(files) == 0 {
		http.Error(w, "no finished files to download yet", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", attachment(t.Name+".zip"))
	if r.Method == http.MethodHead {
		// The zip is built while it is sent (its size isn't known up front):
		// a HEAD gets the headers without reading every file.
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := writeZip(r.Context(), w, h.Eng, tid, files); err != nil && r.Context().Err() == nil {
		// Headers are already sent; a truncated zip is how the browser learns it failed.
		h.Log.Warn("zip download", "torrent", tid, "err", err)
	}
}
