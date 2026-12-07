package engine

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/torrflix/torrflix/ent"
	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	enttorrentfile "github.com/torrflix/torrflix/ent/torrentfile"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/media"
)

// AddRequest describes a torrent to add.
type AddRequest struct {
	Magnet        string
	Mode          string // play | download
	IMDbID        string
	MetaType      string // movie | series | ""
	Season        *int
	Episode       *int
	Title         string
	SourceIndexer string
	SourceGUID    string
	Poster        string
	Background    string
}

// ParseMagnet validates a magnet URI (or bare 40-hex info hash) and returns the canonical magnet and hash.
func ParseMagnet(s string) (magnet, infoHash, name string, err error) {
	s = strings.TrimSpace(s)
	if len(s) == 40 && !strings.Contains(s, ":") {
		s = "magnet:?xt=urn:btih:" + s
	}
	m, err := metainfo.ParseMagnetUri(s)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid magnet link: %w", err)
	}
	return s, m.InfoHash.HexString(), m.DisplayName, nil
}

// Add registers a torrent (idempotent by info hash) and starts it. A download request for an
// existing play torrent promotes it.
func (e *Engine) Add(ctx context.Context, r AddRequest) (*ent.Torrent, error) {
	magnet, ih, dn, err := ParseMagnet(r.Magnet)
	if err != nil {
		return nil, err
	}
	if r.Mode != "play" && r.Mode != "download" {
		return nil, errors.New("mode must be play or download")
	}
	existing, err := e.db.Torrent.Query().Where(enttorrent.InfoHash(ih)).Only(ctx)
	if err == nil {
		switch {
		case r.Mode == "download" && existing.Mode == "play":
			if err := e.Promote(ctx, existing.ID); err != nil {
				return nil, err
			}
		case existing.Status == "removed" || existing.Status == "error" || existing.Status == "queued":
			upd := e.db.Torrent.UpdateOneID(existing.ID).SetStatus("resolving").SetError("")
			if existing.Status == "removed" {
				upd.SetBytesCompleted(0)
			}
			if err := upd.Exec(ctx); err != nil {
				return nil, err
			}
			if err := e.activate(ctx, existing.ID); err != nil && !errors.Is(err, ErrSuspended) {
				return nil, err
			}
		}
		_ = e.db.Torrent.UpdateOneID(existing.ID).SetLastAccessedAt(time.Now()).Exec(ctx)
		return e.db.Torrent.Get(ctx, existing.ID)
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}

	dir := e.cfg.DownloadsDir
	if r.Mode == "play" {
		dir = filepath.Join(e.playsDir(), ih)
	}
	name := dn
	if name == "" {
		name = r.Title
	}
	c := e.db.Torrent.Create().SetInfoHash(ih).SetName(name).SetMagnet(magnet).
		SetMode(enttorrent.Mode(r.Mode)).SetStatus("resolving").SetSaveDir(dir).
		SetSourceIndexer(r.SourceIndexer).SetSourceGUID(r.SourceGUID).SetSourceTitle(r.Title)
	if r.IMDbID != "" {
		c.SetImdbID(r.IMDbID)
	}
	if r.MetaType == "movie" || r.MetaType == "series" {
		c.SetMetaType(enttorrent.MetaType(r.MetaType))
	}
	if r.Season != nil {
		c.SetSeason(*r.Season)
	}
	if r.Episode != nil {
		c.SetEpisode(*r.Episode)
	}
	if r.Poster != "" {
		c.SetPoster(r.Poster)
	}
	if r.Background != "" {
		c.SetBackground(r.Background)
	}
	row, err := c.Save(ctx)
	if err != nil {
		return nil, err
	}
	if v, err := e.View(ctx, row.ID); err == nil {
		e.publish("torrent.added", v)
	}
	if err := e.activate(ctx, row.ID); err != nil {
		if errors.Is(err, ErrSuspended) {
			return e.db.Torrent.Get(ctx, row.ID)
		}
		_ = e.db.Torrent.UpdateOneID(row.ID).SetStatus("error").SetError(err.Error()).Exec(ctx)
		e.emitUpdated(ctx, row.ID)
	}
	return e.db.Torrent.Get(ctx, row.ID)
}

// specFor builds the client spec for a stored torrent (cached .torrent preferred).
func (e *Engine) specFor(row *ent.Torrent) (*torrent.TorrentSpec, error) {
	ms, err := torrent.TorrentSpecFromMagnetUri(row.Magnet)
	if err != nil {
		return nil, err
	}
	spec := ms
	if mi, err := metainfo.LoadFromFile(e.metaPath(row.InfoHash)); err == nil {
		if s2, err := torrent.TorrentSpecFromMetaInfoErr(mi); err == nil {
			s2.Trackers = append(s2.Trackers, ms.Trackers...)
			s2.PeerAddrs = ms.PeerAddrs
			spec = s2
		}
	}
	spec.Storage = e.storageFor(row.SaveDir)
	spec.DisableInitialPieceCheck = false
	return spec, nil
}

func (e *Engine) metaPath(ih string) string { return filepath.Join(e.metaDir(), ih+".torrent") }

// activate adds the torrent to the client (no-op when active).
func (e *Engine) activate(ctx context.Context, id int) error {
	row, err := e.db.Torrent.Get(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	e.mu.Lock()
	if e.suspended || e.cl == nil {
		e.mu.Unlock()
		_ = e.db.Torrent.UpdateOneID(id).SetStatus("waiting_interface").Exec(ctx)
		e.emitUpdated(ctx, id)
		return ErrSuspended
	}
	if _, ok := e.handles[id]; ok {
		e.mu.Unlock()
		return nil
	}
	cl := e.cl
	e.mu.Unlock()

	spec, err := e.specFor(row)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(row.SaveDir, 0o755); err != nil {
		return err
	}
	t, _, err := cl.AddTorrentSpec(spec)
	if err != nil {
		return err
	}
	h := newHandle(id, t, string(row.Mode))
	e.mu.Lock()
	if old, ok := e.handles[id]; ok { // lost a race
		e.mu.Unlock()
		_ = old
		return nil
	}
	e.handles[id] = h
	e.mu.Unlock()
	status := "fetching_metadata"
	if err := e.db.Torrent.UpdateOneID(id).SetStatus(enttorrent.Status(status)).SetError("").Exec(ctx); err != nil {
		return err
	}
	e.emitUpdated(ctx, id)
	e.wg.Add(1)
	go e.awaitInfo(h)
	return nil
}

func (e *Engine) awaitInfo(h *handle) {
	defer e.wg.Done()
	timer := time.NewTimer(e.cfg.MetadataTimeout)
	defer timer.Stop()
	select {
	case <-h.t.GotInfo():
		e.onInfo(h)
	case <-timer.C:
		e.fail(h, "No peers found: could not fetch torrent metadata. The torrent may be dead; try another release.")
	case <-h.stop:
	case <-e.ctx.Done():
	}
}

func (e *Engine) fail(h *handle, msg string) {
	e.dropHandle(h.id)
	ctx := e.ctx
	_ = e.db.Torrent.UpdateOneID(h.id).SetStatus("error").SetError(msg).Exec(ctx)
	e.emitUpdated(ctx, h.id)
}

// onInfo runs once metadata is known: persists files, applies priorities, saves the .torrent.
func (e *Engine) onInfo(h *handle) {
	ctx := e.ctx
	t := h.t
	info := t.Info()
	if info == nil {
		return
	}
	mi := t.Metainfo()
	if f, err := os.Create(e.metaPath(t.InfoHash().HexString())); err == nil {
		_ = mi.Write(f)
		f.Close()
	}
	row, err := e.db.Torrent.Get(ctx, h.id)
	if err != nil {
		return
	}
	existing, _ := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(h.id))).All(ctx)
	prio := map[int]int{}
	for _, f := range existing {
		prio[f.Index] = f.Priority
	}
	files := t.Files()
	if len(existing) == 0 {
		bulk := make([]*ent.TorrentFileCreate, 0, len(files))
		for i, f := range files {
			p := 0
			if row.Mode == "download" {
				p = 1
			}
			prio[i] = p
			bulk = append(bulk, e.db.TorrentFile.Create().SetTorrentID(h.id).SetIndex(i).SetPath(f.Path()).
				SetSize(f.Length()).SetPriority(p).SetIsVideo(media.IsVideo(f.Path())).SetMime(media.MIME(f.Path())))
		}
		if len(bulk) > 0 {
			if err := e.db.TorrentFile.CreateBulk(bulk...).Exec(ctx); err != nil {
				e.log.Error("save torrent files", "id", h.id, "err", err)
			}
		}
	}
	h.mu.Lock()
	h.haveInfo = true
	for i, f := range files {
		on := prio[i] > 0
		h.sel[i] = on
		if on {
			f.SetPriority(torrent.PiecePriorityNormal)
		} else {
			f.SetPriority(torrent.PiecePriorityNone)
		}
	}
	// Know the size now: the update below is the first one with files, and a magnet
	// link had no size until this point.
	h.size, h.done, _ = h.counts()
	h.mu.Unlock()
	name := info.BestName()
	_ = e.db.Torrent.UpdateOneID(h.id).SetName(name).SetStatus("downloading").Exec(ctx)
	if row.Mode == "play" && !anySelected(prio) {
		_ = e.db.Torrent.UpdateOneID(h.id).SetStatus("queued").Exec(ctx)
	}
	e.emitUpdated(ctx, h.id)
}

func anySelected(m map[int]int) bool {
	for _, p := range m {
		if p > 0 {
			return true
		}
	}
	return false
}

// dropHandle removes the live handle (never leaves the torrent seeding).
func (e *Engine) dropHandle(id int) {
	e.mu.Lock()
	h := e.handles[id]
	delete(e.handles, id)
	e.mu.Unlock()
	if h == nil {
		return
	}
	h.closeStop()
	up := h.uploadedNow()
	e.uploaded.Add(up)
	e.log.Info("torrent dropped from swarm", "id", id, "uploaded_bytes", up)
	h.t.Drop()
}

// Pause drops the torrent from the swarm but keeps data and state.
func (e *Engine) Pause(ctx context.Context, id int) error {
	if _, err := e.db.Torrent.Get(ctx, id); err != nil {
		return ErrNotFound
	}
	e.persistOne(ctx, id)
	e.dropHandle(id)
	if err := e.db.Torrent.UpdateOneID(id).SetStatus("paused").Exec(ctx); err != nil {
		return err
	}
	e.emitUpdated(ctx, id)
	return nil
}

// Resume re-adds a paused/errored/completed-but-extended torrent.
func (e *Engine) Resume(ctx context.Context, id int) error {
	row, err := e.db.Torrent.Get(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	if row.Status == "completed" && e.allSelectedDone(ctx, id) {
		return nil
	}
	if err := e.db.Torrent.UpdateOneID(id).SetStatus("resolving").SetError("").Exec(ctx); err != nil {
		return err
	}
	if err := e.activate(ctx, id); err != nil && !errors.Is(err, ErrSuspended) {
		_ = e.db.Torrent.UpdateOneID(id).SetStatus("error").SetError(err.Error()).Exec(ctx)
		e.emitUpdated(ctx, id)
		return err
	}
	return nil
}

// Promote turns a play into a download of every file and moves its data to the downloads dir.
func (e *Engine) Promote(ctx context.Context, id int) error {
	row, err := e.db.Torrent.Get(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	if row.Mode == "download" {
		return nil
	}
	if err := e.db.Torrent.UpdateOneID(id).SetMode("download").Exec(ctx); err != nil {
		return err
	}
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h != nil {
		h.mu.Lock()
		h.mode = "download"
		h.mu.Unlock()
	}
	// Select everything.
	files, _ := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).All(ctx)
	idx := make([]int, 0, len(files))
	for _, f := range files {
		idx = append(idx, f.Index)
	}
	if len(idx) > 0 {
		if err := e.SetFiles(ctx, id, idx); err != nil {
			return err
		}
	}
	if h == nil || h.readers.Load() == 0 {
		if err := e.relocate(ctx, id); err != nil {
			e.log.Warn("move promoted torrent", "id", id, "err", err)
		}
	}
	if row.Status == "removed" || row.Status == "queued" || row.Status == "paused" || row.Status == "completed" {
		_ = e.Resume(ctx, id)
	}
	e.emitUpdated(ctx, id)
	return nil
}

// relocate moves a play's data (from plays/<hash>) to the downloads dir and re-adds it.
func (e *Engine) relocate(ctx context.Context, id int) error {
	row, err := e.db.Torrent.Get(ctx, id)
	if err != nil || row.Mode != "download" || row.SaveDir == e.cfg.DownloadsDir {
		return err
	}
	if !strings.HasPrefix(filepath.Clean(row.SaveDir), filepath.Clean(e.playsDir())) {
		return nil
	}
	wasActive := false
	e.mu.Lock()
	_, wasActive = e.handles[id]
	e.mu.Unlock()
	e.dropHandle(id)
	entries, _ := os.ReadDir(row.SaveDir)
	for _, ent := range entries {
		if err := moveTree(filepath.Join(row.SaveDir, ent.Name()), filepath.Join(e.cfg.DownloadsDir, ent.Name())); err != nil {
			return err
		}
	}
	_ = os.Remove(row.SaveDir)
	if err := e.db.Torrent.UpdateOneID(id).SetSaveDir(e.cfg.DownloadsDir).Exec(ctx); err != nil {
		return err
	}
	if wasActive {
		return e.activate(ctx, id)
	}
	return nil
}

// SetFiles selects which files to download (by index).
func (e *Engine) SetFiles(ctx context.Context, id int, selected []int) error {
	row, err := e.db.Torrent.Get(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	files, err := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).All(ctx)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("torrent metadata is not available yet")
	}
	want := map[int]bool{}
	for _, i := range selected {
		want[i] = true
	}
	for i := range want {
		found := false
		for _, f := range files {
			if f.Index == i {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%w: %d", ErrBadFile, i)
		}
	}
	for _, f := range files {
		p := 0
		if want[f.Index] {
			p = 1
		}
		if f.Priority != p {
			if err := e.db.TorrentFile.UpdateOneID(f.ID).SetPriority(p).Exec(ctx); err != nil {
				return err
			}
		}
	}
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h != nil {
		h.mu.Lock()
		tf := h.t.Files()
		for i, f := range tf {
			h.sel[i] = want[i]
			if want[i] {
				f.SetPriority(torrent.PiecePriorityNormal)
			} else {
				f.SetPriority(torrent.PiecePriorityNone)
			}
		}
		h.completed = false
		h.mu.Unlock()
	} else if row.Status == "completed" && !e.allSelectedDone(ctx, id) {
		return e.Resume(ctx, id)
	}
	e.emitUpdated(ctx, id)
	return nil
}

func (e *Engine) allSelectedDone(ctx context.Context, id int) bool {
	files, err := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).All(ctx)
	if err != nil {
		return false
	}
	any := false
	for _, f := range files {
		if f.Priority > 0 {
			any = true
			if f.BytesCompleted < f.Size {
				return false
			}
		}
	}
	return any
}

// Delete removes the torrent (and, optionally, its files and watch progress).
func (e *Engine) Delete(ctx context.Context, id int, deleteFiles bool) error {
	row, err := e.db.Torrent.Query().Where(enttorrent.ID(id)).WithFiles().Only(ctx)
	if err != nil {
		return ErrNotFound
	}
	e.dropHandle(id)
	if deleteFiles {
		e.removeData(row)
	}
	e.clearCompletion(row.InfoHash)
	_ = os.Remove(e.metaPath(row.InfoHash))
	tx, err := e.db.Tx(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.WatchProgress.Delete().Where(watchprogressHasTorrent(id)).Exec(ctx); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.TorrentFile.Delete().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).Exec(ctx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Torrent.DeleteOneID(id).Exec(ctx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	e.publish("torrent.removed", dto.TorrentRemovedEvent{ID: id})
	return nil
}

// removeData deletes the files of a torrent from disk (only paths known from its file list).
func (e *Engine) removeData(row *ent.Torrent) {
	if row.Mode == "play" || strings.HasPrefix(filepath.Clean(row.SaveDir), filepath.Clean(e.playsDir())) {
		if strings.HasPrefix(filepath.Clean(row.SaveDir), filepath.Clean(e.playsDir())+string(filepath.Separator)) {
			removeAllRetry(row.SaveDir)
			return
		}
	}
	for _, f := range row.Edges.Files {
		p := filepath.Join(row.SaveDir, filepath.FromSlash(f.Path))
		removeRetry(p)
		removeRetry(p + ".part")
		pruneEmptyDirs(filepath.Dir(p), row.SaveDir)
	}
}

func pruneEmptyDirs(dir, stop string) {
	stop = filepath.Clean(stop)
	for dir = filepath.Clean(dir); dir != stop && strings.HasPrefix(dir, stop); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			return
		}
	}
}

func (e *Engine) clearCompletion(ih string) {
	mi, err := metainfo.LoadFromFile(e.metaPath(ih))
	if err != nil {
		return
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return
	}
	var h metainfo.Hash
	if h.FromHexString(ih) != nil {
		return
	}
	for i := 0; i < info.NumPieces(); i++ {
		_ = e.completion.Set(metainfo.PieceKey{InfoHash: h, Index: i}, g.None[bool]())
	}
}

// finalizePartFiles gives complete files their final name. The storage renames name.part to name
// as a file's last piece completes, but on Windows that fails while another handle still has the
// file open, and a finished torrent is dropped at once, so the storage never retries. A leftover
// .part would also make the next start download the file again. Call after dropping the handle.
func (e *Engine) finalizePartFiles(ctx context.Context, id int) {
	row, err := e.db.Torrent.Query().Where(enttorrent.ID(id)).WithFiles().Only(ctx)
	if err != nil {
		return
	}
	for _, f := range row.Edges.Files {
		if f.BytesCompleted < f.Size {
			continue
		}
		p := filepath.Join(row.SaveDir, filepath.FromSlash(f.Path))
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := renameRetry(p+".part", p); err != nil && !os.IsNotExist(err) {
			e.log.Warn("finalize file", "id", id, "file", f.Path, "err", err)
		}
	}
}

// moveTree renames src to dst, falling back to copy+delete across volumes.
func moveTree(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		// Already exists (e.g. same folder name): merge directories, keep existing files.
		st, _ := os.Stat(src)
		if st != nil && st.IsDir() {
			entries, _ := os.ReadDir(src)
			for _, e := range entries {
				if err := moveTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
					return err
				}
			}
			return os.Remove(src)
		}
		dst = dst + ".moved"
	}
	if err := renameRetry(src, dst); err == nil {
		return nil
	}
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if st.IsDir() {
		entries, _ := os.ReadDir(src)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		for _, e := range entries {
			if err := moveTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Remove(src)
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := ioCopy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

var _ = url.QueryEscape
