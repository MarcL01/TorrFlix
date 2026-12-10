package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/torrflix/torrflix/internal/media"
	"github.com/torrflix/torrflix/internal/store"
)

// WaitMetadata blocks until the torrent's file list is known.
func (e *Engine) WaitMetadata(ctx context.Context, id int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		row, err := e.db.Torrents.Get(id)
		if err != nil {
			return ErrNotFound
		}
		if len(row.Files) > 0 {
			return nil
		}
		if row.Status == "error" {
			return errors.New(row.Error)
		}
		if row.Status == "waiting_interface" {
			return ErrSuspended
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("timed out waiting for torrent metadata")
		case <-tick.C:
		}
	}
}

// Play prepares a file for streaming: selects it (and, for plays, only it), activates the
// torrent if needed and prioritises the head and tail pieces.
func (e *Engine) Play(ctx context.Context, id, fileIdx int) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	target, ok := row.File(fileIdx)
	if !ok {
		return ErrBadFile
	}
	_ = e.set(id, func(t *store.Torrent) { t.LastAccessedAt = time.Now() })
	// Selection: downloads keep their selection (plus this file); plays select only this file and
	// the small subtitle files next to it.
	want := map[int]bool{fileIdx: true}
	for _, f := range row.Files {
		switch {
		case row.Mode == "download" && f.Priority > 0:
			want[f.Index] = true
		case row.Mode == "play" && media.IsSubtitle(f.Path) && f.Size < 5<<20:
			want[f.Index] = true
		case row.Mode == "play" && media.IsSubtitle(target.Path) && f.Priority > 0 && !media.IsSubtitle(f.Path):
			want[f.Index] = true // playing a subtitle: keep the selected video
		}
	}
	changed := false
	for _, f := range row.Files {
		if (f.Priority > 0) != want[f.Index] {
			changed = true
		}
	}
	if changed {
		sel := make([]int, 0, len(want))
		for i := range want {
			sel = append(sel, i)
		}
		if err := e.SetFiles(ctx, id, sel); err != nil {
			return err
		}
	}
	// Active unless the data is already fully on disk.
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h == nil && !e.fileOnDisk(row, target) {
		if err := e.setStatus(id, "resolving"); err != nil {
			return err
		}
		if err := e.activate(ctx, id); err != nil {
			return err
		}
		e.mu.Lock()
		h = e.handles[id]
		e.mu.Unlock()
	}
	if h != nil {
		h.touch()
		go e.prioritizeEnds(h, fileIdx)
	}
	return nil
}

// prioritizeEnds waits for metadata then gives the first/last pieces of the file high priority
// (container headers / indexes).
func (e *Engine) prioritizeEnds(h *handle, fileIdx int) {
	select {
	case <-h.t.GotInfo():
	case <-h.stop:
		return
	case <-e.ctx.Done():
		return
	}
	files := h.t.Files()
	if fileIdx >= len(files) {
		return
	}
	f := files[fileIdx]
	b, en := f.BeginPieceIndex(), f.EndPieceIndex()
	for i := b; i < en && i < b+2; i++ {
		h.t.Piece(i).SetPriority(torrent.PiecePriorityHigh)
	}
	for i := en - 1; i >= b && i >= en-2; i-- {
		h.t.Piece(i).SetPriority(torrent.PiecePriorityHigh)
	}
}

func (e *Engine) fileOnDisk(row *store.Torrent, f *store.TorrentFile) bool {
	if f.Size == 0 || f.BytesCompleted < f.Size {
		return false
	}
	_, err := os.Stat(e.filePath(row, f))
	return err == nil
}

func (e *Engine) filePath(row *store.Torrent, f *store.TorrentFile) string {
	return filepath.Join(row.SaveDir, filepath.FromSlash(f.Path))
}

// Media is an opened file ready to be served.
type Media struct {
	io.ReadSeekCloser
	Size    int64
	Name    string
	Mime    string
	ModTime time.Time
}

type countedReader struct {
	torrent.Reader
	h    *handle
	done bool
}

func (c *countedReader) Read(p []byte) (int, error) {
	c.h.touch()
	return c.Reader.Read(p)
}

func (c *countedReader) Close() error {
	if !c.done {
		c.done = true
		c.h.readers.Add(-1)
		c.h.touch()
	}
	return c.Reader.Close()
}

// OpenFile opens a torrent file for streaming: straight from disk when completed, otherwise
// through a responsive anacrolix reader with readahead.
func (e *Engine) OpenFile(ctx context.Context, id, fileIdx int) (*Media, error) {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return nil, ErrNotFound
	}
	target, ok := row.File(fileIdx)
	if !ok {
		return nil, ErrBadFile
	}
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h == nil {
		if e.fileOnDisk(row, target) {
			f, err := os.Open(e.filePath(row, target))
			if err == nil {
				st, _ := f.Stat()
				m := &Media{ReadSeekCloser: e.diskReader(id, f), Size: target.Size, Name: filepath.Base(target.Path), Mime: target.Mime}
				if st != nil {
					m.ModTime = st.ModTime()
				}
				_ = e.set(id, func(t *store.Torrent) { t.LastAccessedAt = time.Now() })
				return m, nil
			}
		}
		if err := e.Play(ctx, id, fileIdx); err != nil {
			return nil, err
		}
		e.mu.Lock()
		h = e.handles[id]
		e.mu.Unlock()
		if h == nil {
			return nil, ErrSuspended
		}
	}
	select {
	case <-h.t.GotInfo():
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(e.cfg.MetadataTimeout):
		return nil, errors.New("timed out waiting for torrent metadata")
	}
	files := h.t.Files()
	if fileIdx >= len(files) {
		return nil, ErrBadFile
	}
	f := files[fileIdx]
	h.readers.Add(1)
	h.touch()
	r := f.NewReader()
	r.SetResponsive()
	r.SetReadahead(readahead(f.Length()))
	_ = e.set(id, func(t *store.Torrent) { t.LastAccessedAt = time.Now() })
	return &Media{ReadSeekCloser: &countedReader{Reader: r, h: h}, Size: f.Length(), Name: filepath.Base(f.Path()),
		Mime: target.Mime, ModTime: row.AddedAt}, nil
}

// diskFile is a torrent file served straight from disk. While it is open the
// torrent counts as in use (eviction and the cache sweep leave it alone), and
// reading it now and then (and closing it) counts as watching it.
type diskFile struct {
	*os.File
	e      *Engine
	id     int
	closed atomic.Bool
	last   atomic.Int64 // unix nano of the last LastAccessedAt update
}

// diskTouchEvery is how often reading a file from disk refreshes its torrent's
// LastAccessedAt.
const diskTouchEvery = 30 * time.Second

func (e *Engine) diskReader(id int, f *os.File) *diskFile {
	e.mu.Lock()
	e.diskReaders[id]++
	e.mu.Unlock()
	d := &diskFile{File: f, e: e, id: id}
	d.last.Store(time.Now().UnixNano())
	return d
}

func (d *diskFile) Read(p []byte) (int, error) {
	if now := time.Now().UnixNano(); now-d.last.Load() > int64(diskTouchEvery) {
		d.last.Store(now)
		d.e.touchRow(d.id)
	}
	return d.File.Read(p)
}

func (d *diskFile) Close() error {
	if d.closed.CompareAndSwap(false, true) {
		d.e.mu.Lock()
		if d.e.diskReaders[d.id]--; d.e.diskReaders[d.id] <= 0 {
			delete(d.e.diskReaders, d.id)
		}
		d.e.mu.Unlock()
		d.e.touchRow(d.id)
	}
	return d.File.Close()
}

// touchRow records that a torrent was just used (for the cache's LRU order).
func (e *Engine) touchRow(id int) {
	_ = e.set(id, func(t *store.Torrent) { t.LastAccessedAt = time.Now() })
}

// inUse reports whether anything reads a torrent now: a stream through its
// live handle, or a file of it served from disk.
func (e *Engine) inUse(id int) bool {
	e.mu.Lock()
	h, n := e.handles[id], e.diskReaders[id]
	e.mu.Unlock()
	return n > 0 || (h != nil && h.readers.Load() > 0)
}

// readahead is ~30 s of media assuming a ~2 h runtime, clamped to [16 MiB, 128 MiB].
func readahead(size int64) int64 {
	n := size / 240
	if n < 16<<20 {
		n = 16 << 20
	}
	if n > 128<<20 {
		n = 128 << 20
	}
	return n
}

// FileStatus describes buffering progress for the player.
type FileStatus struct {
	Ready         bool
	BufferedBytes int64
	DownRate      int64
	Peers         int
}

// Status reports how much of the head of a file is contiguous and playable.
func (e *Engine) Status(ctx context.Context, id, fileIdx int) (FileStatus, error) {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return FileStatus{}, ErrNotFound
	}
	target, ok := row.File(fileIdx)
	if !ok {
		return FileStatus{}, ErrBadFile
	}
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h == nil {
		ok := e.fileOnDisk(row, target)
		return FileStatus{Ready: ok, BufferedBytes: target.BytesCompleted}, nil
	}
	st := FileStatus{}
	h.mu.Lock()
	st.DownRate, st.Peers = int64(h.rate), h.peers
	have := h.haveInfo
	h.mu.Unlock()
	if !have || fileIdx >= len(h.t.Files()) {
		return st, nil
	}
	f := h.t.Files()[fileIdx]
	st.BufferedBytes = f.BytesCompleted()
	need := int64(8 << 20)
	if f.Length() < need {
		need = f.Length()
	}
	var contiguous int64
	for i := f.BeginPieceIndex(); i < f.EndPieceIndex(); i++ {
		p := h.t.Piece(i)
		if !p.State().Complete {
			break
		}
		contiguous += p.Info().Length()
		if contiguous >= need {
			break
		}
	}
	st.Ready = contiguous >= need || st.BufferedBytes >= f.Length()
	return st, nil
}
