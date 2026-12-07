package engine

import (
	"context"
	"path"
	"sort"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/media"
	"github.com/torrflix/torrflix/internal/store"
)

// View returns the API representation of a torrent (DB row plus live stats).
func (e *Engine) View(ctx context.Context, id int) (dto.Torrent, error) {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return dto.Torrent{}, ErrNotFound
	}
	return e.toDTO(row), nil
}

// List returns torrents (excluding evicted ones), newest first; mode "" = all.
func (e *Engine) List(ctx context.Context, mode string) ([]dto.Torrent, error) {
	all := mode != store.ModePlay && mode != store.ModeDownload
	rows, err := e.db.Torrents.Filter(func(t *store.Torrent) bool {
		return t.Status != store.StatusRemoved && (all || t.Mode == mode)
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].AddedAt.Equal(rows[j].AddedAt) {
			return rows[i].AddedAt.After(rows[j].AddedAt)
		}
		return rows[i].ID > rows[j].ID
	})
	out := make([]dto.Torrent, 0, len(rows))
	for _, r := range rows {
		out = append(out, e.toDTO(r))
	}
	return out, nil
}

func (e *Engine) toDTO(r *store.Torrent) dto.Torrent {
	t := dto.Torrent{
		ID: r.ID, InfoHash: r.InfoHash, Name: r.Name, Mode: string(r.Mode), Status: string(r.Status),
		Size: r.Size, BytesCompleted: r.BytesCompleted, Error: r.Error, AddedAt: r.AddedAt, CompletedAt: r.CompletedAt,
		Files: []dto.TorrentFile{},
	}
	if r.ImdbID != nil {
		t.IMDbID = *r.ImdbID
	}
	if r.MetaType != nil {
		t.MetaType = string(*r.MetaType)
	}
	if r.Poster != nil {
		t.Poster = dto.ProxyImg(*r.Poster)
	}
	if r.Background != nil {
		t.Background = dto.ProxyImg(*r.Background)
	}
	files := append([]store.TorrentFile(nil), r.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Index < files[j].Index })
	var selSize, selDone int64
	anySel := false
	for _, f := range files {
		t.Files = append(t.Files, dto.TorrentFile{Index: f.Index, Path: f.Path, Name: path.Base(f.Path), Size: f.Size,
			BytesCompleted: f.BytesCompleted, Selected: f.Priority > 0, IsVideo: f.IsVideo, IsSubtitle: media.IsSubtitle(f.Path)})
		if f.Priority > 0 {
			anySel = true
			selSize += f.Size
			selDone += f.BytesCompleted
		}
	}
	e.mu.Lock()
	h := e.handles[r.ID]
	e.mu.Unlock()
	if h != nil {
		h.mu.Lock()
		if h.haveInfo {
			t.DownRate = int64(h.rate)
			t.Peers = h.peers
			if h.size > 0 {
				t.Size, t.BytesCompleted = h.size, h.done
			}
			if t.DownRate > 0 && t.Size > t.BytesCompleted {
				eta := (t.Size - t.BytesCompleted) / t.DownRate
				t.ETA = &eta
			}
			for i := range t.Files {
				if i < len(h.t.Files()) {
					t.Files[i].BytesCompleted = h.t.Files()[t.Files[i].Index].BytesCompleted()
				}
			}
		}
		h.mu.Unlock()
		t.Uploaded = h.uploadedNow()
	} else if anySel {
		t.Size, t.BytesCompleted = selSize, selDone
	}
	if t.Size > 0 {
		t.Progress = float64(t.BytesCompleted) / float64(t.Size)
		if t.Progress > 1 {
			t.Progress = 1
		}
	}
	if t.Status == "completed" {
		t.Progress = 1
	}
	return t
}
