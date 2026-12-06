package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/torrflix/torrflix/ent"
	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	enttorrentfile "github.com/torrflix/torrflix/ent/torrentfile"
	"github.com/torrflix/torrflix/internal/media"
)

// WaitMetadata blocks until the torrent's file list is known.
func (e *Engine) WaitMetadata(ctx context.Context, id int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		n, err := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).Count(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		row, err := e.db.Torrent.Get(ctx, id)
		if err != nil {
			return ErrNotFound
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
	row, err := e.db.Torrent.Query().Where(enttorrent.ID(id)).WithFiles().Only(ctx)
	if err != nil {
		return ErrNotFound
	}
	var target *ent.TorrentFile
	for _, f := range row.Edges.Files {
		if f.Index == fileIdx {
			target = f
		}
	}
	if target == nil {
		return ErrBadFile
	}
	_ = e.db.Torrent.UpdateOneID(id).SetLastAccessedAt(time.Now()).Exec(ctx)
	// Selection: downloads keep their selection (plus this file); plays select only this file and
	// the small subtitle files next to it.
	want := map[int]bool{fileIdx: true}
	for _, f := range row.Edges.Files {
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
	for _, f := range row.Edges.Files {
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
		if err := e.db.Torrent.UpdateOneID(id).SetStatus("resolving").Exec(ctx); err != nil {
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

func (e *Engine) fileOnDisk(row *ent.Torrent, f *ent.TorrentFile) bool {
	if f.Size == 0 || f.BytesCompleted < f.Size {
		return false
	}
	_, err := os.Stat(e.filePath(row, f))
	return err == nil
}

func (e *Engine) filePath(row *ent.Torrent, f *ent.TorrentFile) string {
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
	row, err := e.db.Torrent.Query().Where(enttorrent.ID(id)).WithFiles().Only(ctx)
	if err != nil {
		return nil, ErrNotFound
	}
	var target *ent.TorrentFile
	for _, f := range row.Edges.Files {
		if f.Index == fileIdx {
			target = f
		}
	}
	if target == nil {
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
				m := &Media{ReadSeekCloser: f, Size: target.Size, Name: filepath.Base(target.Path), Mime: target.Mime}
				if st != nil {
					m.ModTime = st.ModTime()
				}
				_ = e.db.Torrent.UpdateOneID(id).SetLastAccessedAt(time.Now()).Exec(ctx)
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
	_ = e.db.Torrent.UpdateOneID(id).SetLastAccessedAt(time.Now()).Exec(ctx)
	return &Media{ReadSeekCloser: &countedReader{Reader: r, h: h}, Size: f.Length(), Name: filepath.Base(f.Path()),
		Mime: target.Mime, ModTime: row.AddedAt}, nil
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
	row, err := e.db.Torrent.Query().Where(enttorrent.ID(id)).WithFiles().Only(ctx)
	if err != nil {
		return FileStatus{}, ErrNotFound
	}
	var target *ent.TorrentFile
	for _, f := range row.Edges.Files {
		if f.Index == fileIdx {
			target = f
		}
	}
	if target == nil {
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
