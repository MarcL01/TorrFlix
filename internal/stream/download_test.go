package stream

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/store"
)

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

type fakeFiles map[int]string

func (f fakeFiles) OpenFile(_ context.Context, _, idx int) (*engine.Media, error) {
	return &engine.Media{ReadSeekCloser: nopCloser{strings.NewReader(f[idx])}, Size: int64(len(f[idx]))}, nil
}

func TestZipPath(t *testing.T) {
	cases := map[string]string{
		"Show/S01/e1.mkv":        "Show/S01/e1.mkv",
		"/etc/passwd":            "etc/passwd",
		"../../evil.sh":          "evil.sh",
		"Show/../../../x":        "x",
		`Show\Sub\file.srt`:      "Show/Sub/file.srt",
		"Show/./a//b.mkv":        "Show/a/b.mkv",
		"Film (2020)/Film.mkv":   "Film (2020)/Film.mkv",
		"Ünïcode/ファイル.mkv":       "Ünïcode/ファイル.mkv",
		"Show/S01/../S02/e1.mkv": "Show/S02/e1.mkv",
	}
	for in, want := range cases {
		if got := zipPath(in); got != want {
			t.Errorf("zipPath(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestWriteZipOnlyFinishedSelectedFiles(t *testing.T) {
	src := fakeFiles{0: "video bytes", 1: "1\n00:00:01,000 --> 00:00:02,000\nhi\n", 2: "partial", 3: "skipped"}
	tor := dto.Torrent{Files: []dto.TorrentFile{
		{Index: 0, Path: "Film/Film.mkv", Size: 11, BytesCompleted: 11, Selected: true},
		{Index: 1, Path: "Film/Subs/en.srt", Size: int64(len(src[1])), BytesCompleted: int64(len(src[1])), Selected: true},
		{Index: 2, Path: "Film/part.mkv", Size: 100, BytesCompleted: 7, Selected: true},
		{Index: 3, Path: "../Film/sample.mkv", Size: 7, BytesCompleted: 7, Selected: false},
	}}
	files := zippable(tor)
	if len(files) != 2 {
		t.Fatalf("zippable = %+v", files)
	}
	var buf bytes.Buffer
	if err := writeZip(context.Background(), &buf, src, 1, files); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		want := map[string]uint16{"Film/Film.mkv": zip.Store, "Film/Subs/en.srt": zip.Deflate}[f.Name]
		if f.Method != want {
			t.Errorf("%s: method %d, want %d", f.Name, f.Method, want)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	if len(got) != 2 || got["Film/Film.mkv"] != src[0] || got["Film/Subs/en.srt"] != src[1] {
		t.Fatalf("zip contents: %v", got)
	}
}

func TestAttachmentHeader(t *testing.T) {
	if got := attachment("Film.mkv"); got != "attachment; filename=Film.mkv" {
		t.Errorf("ascii: %q", got)
	}
	if got := attachment("Amélie (2001).zip"); !strings.HasPrefix(got, "attachment; filename*=utf-8''Am%C3%A9lie") {
		t.Errorf("utf-8: %q", got)
	}
}

func TestCompressibleSamplesUnknownTypes(t *testing.T) {
	noise := make([]byte, 64<<10)
	_, _ = rand.Read(noise)
	cases := []struct {
		name, data string
		want       bool
	}{
		{"movie.mkv", strings.Repeat("a", 4096), false}, // known media: never deflated
		{"subs.srt", string(noise), true},               // known text: always deflated
		{"data.bin", strings.Repeat("compress me ", 4096), true},
		{"data.bin", string(noise), false},
		{"empty", "", false},
	}
	for _, c := range cases {
		r := strings.NewReader(c.data)
		got, err := compressible(r, c.name)
		if err != nil || got != c.want {
			t.Errorf("compressible(%s, %d bytes) = %v, %v; want %v", c.name, len(c.data), got, err, c.want)
		}
		if pos, _ := r.Seek(0, io.SeekCurrent); pos != 0 {
			t.Errorf("%s: reader not rewound (at %d)", c.name, pos)
		}
	}
}

func TestServeDownloadGzipsTextButNotRangesOrMedia(t *testing.T) {
	srt := strings.Repeat("1\n00:00:01,000 --> 00:00:02,000\nHello there\n\n", 500)
	get := func(name, body string, hdr map[string]string) *http.Response {
		r := httptest.NewRequest("GET", "/stream/1/0/x?download=1", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		serveDownload(w, r, &engine.Media{ReadSeekCloser: nopCloser{strings.NewReader(body)}, Name: name, Size: int64(len(body))})
		return w.Result()
	}

	res := get("en.srt", srt, map[string]string{"Accept-Encoding": "gzip, deflate, br, zstd"})
	if res.Header.Get("Content-Encoding") != "gzip" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("headers: %v", res.Header)
	}
	raw, _ := io.ReadAll(res.Body)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(zr)
	if string(plain) != srt || len(raw) > len(srt)/10 {
		t.Fatalf("gzip round trip: %d -> %d bytes, equal=%v", len(srt), len(raw), string(plain) == srt)
	}

	// A resumed download asks for a range: plain bytes, so offsets stay valid.
	res = get("en.srt", srt, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=10-19"})
	if res.Header.Get("Content-Encoding") != "" || res.StatusCode != http.StatusPartialContent {
		t.Fatalf("range: %d %v", res.StatusCode, res.Header)
	}
	// Media is sent as is, and so is anything to a client that refuses gzip.
	if res = get("film.mkv", srt, map[string]string{"Accept-Encoding": "gzip"}); res.Header.Get("Content-Encoding") != "" {
		t.Fatalf("media gzipped: %v", res.Header)
	}
	if res = get("en.srt", srt, map[string]string{"Accept-Encoding": "gzip;q=0, identity"}); res.Header.Get("Content-Encoding") != "" {
		t.Fatalf("gzip;q=0 ignored: %v", res.Header)
	}
}

func TestZipHeadSendsHeadersOnly(t *testing.T) {
	dir := t.TempDir()
	d, err := store.OpenTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	eng := engine.New(engine.Config{DataDir: filepath.Join(dir, "data"), DownloadsDir: filepath.Join(dir, "dl")}, d, nil, nil, nil)
	// Finished per its record, but the file isn't there: a GET would fail opening it.
	row := &store.Torrent{InfoHash: strings.Repeat("a", 40), Name: "Show", Mode: store.ModeDownload, Status: store.StatusCompleted,
		SaveDir: filepath.Join(dir, "dl"), Files: []store.TorrentFile{{Path: "Show/e1.mkv", Size: 10, BytesCompleted: 10, Priority: 1}}}
	if err := d.Torrents.Put(row); err != nil {
		t.Fatal(err)
	}
	h := &Handler{Eng: eng, DB: d}
	w := httptest.NewRecorder()
	h.zip(w, httptest.NewRequest(http.MethodHead, "/s/tok/Show.zip", nil), row.ID)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" || w.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %q, %d body bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
}

func TestZipTokenOnlyOpensTheZip(t *testing.T) {
	h := &Handler{Signer: NewSigner([]byte("secret"))}
	tok := h.Signer.Sign(Claims{TorrentID: 1, FileIndex: ZipAll, Expires: time.Now().Add(time.Hour)})
	for name, serve := range map[string]func(http.ResponseWriter, *http.Request){"m3u": h.m3u, "sub": h.subtitle, "hls": h.hlsServe} {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.SetPathValue("token", tok)
		r.SetPathValue("file", tok+".m3u")
		r.SetPathValue("mode", VideoCopy)
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s with a zip token: %d, want 403", name, w.Code)
		}
	}
}
