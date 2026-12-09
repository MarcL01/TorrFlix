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

	bolt "go.etcd.io/bbolt"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/media"
	"github.com/torrflix/torrflix/internal/store"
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
		return "", "", "", fmt.Errorf("%w: %w", ErrBadMagnet, err)
	}
	return s, m.InfoHash.HexString(), m.DisplayName, nil
}

// Add registers a torrent (idempotent by info hash) and starts it. A download request for an
// existing play torrent promotes it.
func (e *Engine) Add(ctx context.Context, r AddRequest) (*store.Torrent, error) {
	magnet, ih, dn, err := ParseMagnet(r.Magnet)
	if err != nil {
		return nil, err
	}
	if r.Mode != "play" && r.Mode != "download" {
		return nil, errors.New("mode must be play or download")
	}
	existing, err := e.db.Torrents.First(func(t *store.Torrent) bool { return t.InfoHash == ih })
	if err == nil {
		switch {
		case r.Mode == "download" && existing.Mode == "play":
			if err := e.Promote(ctx, existing.ID); err != nil {
				return nil, err
			}
		case existing.Status == "removed" || existing.Status == "error" || existing.Status == "queued":
			if err := e.set(existing.ID, func(t *store.Torrent) {
				if t.Status == store.StatusRemoved {
					t.BytesCompleted = 0
				}
				t.Status, t.Error = store.StatusResolving, ""
			}); err != nil {
				return nil, err
			}
			if err := e.activate(ctx, existing.ID); err != nil && !errors.Is(err, ErrSuspended) {
				return nil, err
			}
		}
		_ = e.set(existing.ID, func(t *store.Torrent) { t.LastAccessedAt = time.Now() })
		row, err := e.db.Torrents.Get(existing.ID)
		if err == nil {
			e.unkeep(row.InfoHash, row.SaveDir) // its files are the torrent's again
		}
		return row, err
	}
	if !store.IsNotFound(err) {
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
	now := time.Now()
	row := &store.Torrent{InfoHash: ih, Name: name, Magnet: magnet, Mode: r.Mode, Status: store.StatusResolving,
		SaveDir: dir, SourceIndexer: r.SourceIndexer, SourceGUID: r.SourceGUID, SourceTitle: r.Title,
		ImdbID: optString(r.IMDbID), Season: r.Season, Episode: r.Episode,
		Poster: optString(r.Poster), Background: optString(r.Background), AddedAt: now, LastAccessedAt: now}
	if r.MetaType == "movie" || r.MetaType == "series" {
		row.MetaType = optString(r.MetaType)
	}
	if err := e.db.Torrents.Put(row); err != nil {
		return nil, err
	}
	e.unkeep(ih, dir)
	if v, err := e.View(ctx, row.ID); err == nil {
		e.publish("torrent.added", v)
	}
	if err := e.activate(ctx, row.ID); err != nil {
		if errors.Is(err, ErrSuspended) {
			return e.db.Torrents.Get(row.ID)
		}
		_ = e.setState(row.ID, "error", err.Error())
		e.emitUpdated(ctx, row.ID)
	}
	return e.db.Torrents.Get(row.ID)
}

// specFor builds the client spec for a stored torrent (cached .torrent preferred).
func (e *Engine) specFor(row *store.Torrent) (*torrent.TorrentSpec, error) {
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
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	e.mu.Lock()
	if e.moving[id] {
		e.mu.Unlock()
		return ErrMoving
	}
	if e.suspended || e.cl == nil {
		e.mu.Unlock()
		_ = e.setStatus(id, "waiting_interface")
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
	if _, ok := e.handles[id]; ok { // lost a race (the client returned the same torrent)
		e.mu.Unlock()
		return nil
	}
	if e.moving[id] { // its files started moving meanwhile
		e.mu.Unlock()
		t.Drop()
		return ErrMoving
	}
	e.handles[id] = h
	e.mu.Unlock()
	if err := e.setState(id, store.StatusFetchingMetadata, ""); err != nil {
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
	if !e.dropThis(h) {
		return // an old handle (the client was restarted, or the torrent paused): not its business any more
	}
	ctx := e.ctx
	_ = e.setState(h.id, "error", msg)
	e.emitUpdated(ctx, h.id)
}

// onInfo runs once metadata is known: persists files, applies priorities, saves the .torrent.
func (e *Engine) onInfo(h *handle) {
	if !e.isLive(h) {
		return
	}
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
	row, err := e.db.Torrents.Get(h.id)
	if err != nil {
		return
	}
	prio := map[int]int{}
	for _, f := range row.Files {
		prio[f.Index] = f.Priority
	}
	files := t.Files()
	if len(row.Files) == 0 && len(files) > 0 {
		list := make([]store.TorrentFile, 0, len(files))
		for i, f := range files {
			p := 0
			if row.Mode == store.ModeDownload {
				p = 1
			}
			prio[i] = p
			list = append(list, store.TorrentFile{Index: i, Path: f.Path(), Size: f.Length(), Priority: p,
				IsVideo: media.IsVideo(f.Path()), Mime: media.MIME(f.Path())})
		}
		if err := e.set(h.id, func(t *store.Torrent) {
			if len(t.Files) == 0 {
				t.Files = list
			}
		}); err != nil {
			e.log.Error("save torrent files", "id", h.id, "err", err)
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
	_ = e.set(h.id, func(t *store.Torrent) {
		t.Name, t.Status = name, store.StatusDownloading
		if t.Mode == store.ModePlay && !anySelected(prio) {
			t.Status = store.StatusQueued
		}
	})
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

// dropHandle removes the torrent's live handle, whichever it is (never leaves
// the torrent seeding).
func (e *Engine) dropHandle(id int) {
	e.mu.Lock()
	h := e.handles[id]
	delete(e.handles, id)
	e.mu.Unlock()
	e.release(h)
}

// dropThis removes h if it still is its torrent's live handle, not one that
// replaced it since; it reports whether it was.
func (e *Engine) dropThis(h *handle) bool {
	e.mu.Lock()
	if e.handles[h.id] != h {
		e.mu.Unlock()
		return false
	}
	delete(e.handles, h.id)
	e.mu.Unlock()
	e.release(h)
	return true
}

// isLive reports whether h is its torrent's live handle.
func (e *Engine) isLive(h *handle) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.handles[h.id] == h
}

func (e *Engine) release(h *handle) {
	if h == nil {
		return
	}
	h.closeStop()
	up := h.uploadedNow()
	e.uploaded.Add(up)
	e.log.Info("torrent dropped from swarm", "id", h.id, "uploaded_bytes", up)
	h.t.Drop()
}

// Pause drops the torrent from the swarm but keeps data and state.
func (e *Engine) Pause(ctx context.Context, id int) error {
	if _, err := e.db.Torrents.Get(id); err != nil {
		return ErrNotFound
	}
	e.persistOne(ctx, id)
	e.dropHandle(id)
	if err := e.setStatus(id, "paused"); err != nil {
		return err
	}
	e.emitUpdated(ctx, id)
	return nil
}

// Resume re-adds a paused/errored/completed-but-extended torrent.
func (e *Engine) Resume(ctx context.Context, id int) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	if row.Status == "completed" && e.allSelectedDone(ctx, id) {
		return nil
	}
	if e.isMoving(id) {
		return ErrMoving
	}
	if err := e.setState(id, "resolving", ""); err != nil {
		return err
	}
	if err := e.activate(ctx, id); err != nil && !errors.Is(err, ErrSuspended) {
		_ = e.setState(id, "error", err.Error())
		e.emitUpdated(ctx, id)
		return err
	}
	return nil
}

// Promote turns a play into a download of every file and moves its data to the downloads dir.
func (e *Engine) Promote(ctx context.Context, id int) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	if row.Mode == "download" {
		return nil
	}
	if err := e.set(id, func(t *store.Torrent) { t.Mode = store.ModeDownload }); err != nil {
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
	idx := make([]int, 0, len(row.Files))
	for _, f := range row.Files {
		idx = append(idx, f.Index)
	}
	if len(idx) > 0 {
		if err := e.SetFiles(ctx, id, idx); err != nil {
			return err
		}
	}
	if h == nil || h.readers.Load() == 0 {
		// The engine's context: a client going away mustn't stop the move halfway
		// (it would be undone), shutting down does.
		if err := e.relocate(e.ctx, id); err != nil {
			e.log.Warn("move promoted torrent", "id", id, "err", err)
		}
	}
	if row.Status == "removed" || row.Status == "queued" || row.Status == "paused" || row.Status == "completed" {
		_ = e.Resume(ctx, id)
	}
	e.emitUpdated(ctx, id)
	return nil
}

// relocate moves a promoted play's data (from plays/<hash>) to the downloads dir and
// re-adds it when it was active. The row points to the new place only once
// everything moved; on an error or cancellation nothing did.
func (e *Engine) relocate(ctx context.Context, id int) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil || row.Mode != store.ModeDownload || samePath(row.SaveDir, e.cfg.DownloadsDir) {
		return err
	}
	if !within(row.SaveDir, e.playsDir()) {
		return nil
	}
	if !e.beginMove(id) {
		return nil // already on its way
	}
	e.mu.Lock()
	_, wasActive := e.handles[id]
	e.mu.Unlock()
	e.dropHandle(id)
	_, err = e.moveOut(ctx, row, false)
	if err == nil {
		err = e.set(id, func(t *store.Torrent) { t.SaveDir = e.cfg.DownloadsDir })
	}
	e.endMove(id)
	if err != nil {
		if wasActive {
			_ = e.activate(ctx, id) // carry on where it was
		}
		return err
	}
	if !samePath(row.SaveDir, e.playsDir()) {
		_ = removeAllRetry(row.SaveDir) // what is left is not the torrent's
	}
	e.dirSizes.forget(row.SaveDir)
	e.cacheUse.reset()
	e.unkeep(row.InfoHash, e.cfg.DownloadsDir) // its files are the torrent's again
	if wasActive {
		return e.activate(ctx, id)
	}
	return nil
}

// relocateLater runs relocate in the background (it may copy a whole film to
// another disk), off the engine loop; Close cancels it.
func (e *Engine) relocateLater(id int) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.wg.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.wg.Done()
		if err := e.relocate(e.ctx, id); err != nil {
			e.log.Warn("relocate", "id", id, "err", err)
			return
		}
		e.emitUpdated(e.ctx, id)
	}()
}

// beginMove marks a torrent's files as moving; false when they already are.
func (e *Engine) beginMove(id int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.moving[id] {
		return false
	}
	e.moving[id] = true
	return true
}

func (e *Engine) endMove(id int) {
	e.mu.Lock()
	delete(e.moving, id)
	e.mu.Unlock()
}

// SetFiles selects which files to download (by index).
func (e *Engine) SetFiles(ctx context.Context, id int, selected []int) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	files := row.Files
	if len(files) == 0 {
		return ErrNoMetadata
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
	if err := e.set(id, func(t *store.Torrent) {
		for i := range t.Files {
			t.Files[i].Priority = 0
			if want[t.Files[i].Index] {
				t.Files[i].Priority = 1
			}
		}
	}); err != nil {
		return err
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
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return false
	}
	any := false
	for _, f := range row.Files {
		if f.Priority > 0 {
			any = true
			if f.BytesCompleted < f.Size {
				return false
			}
		}
	}
	return any
}

// Delete removes the torrent and its watch progress, and its files if asked;
// files kept are recorded (see Kept) so they can still be found and deleted.
// A play's data in the streaming cache always goes: kept there, nothing would
// ever evict it, and it would count against the cache size forever. A
// download whose data is still in the cache (promoted while being watched) is
// moved to the downloads folder first and kept there.
func (e *Engine) Delete(ctx context.Context, id int, deleteFiles bool) error {
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return ErrNotFound
	}
	// Nothing may start the torrent (or move its files) while it goes.
	if !e.beginMove(id) {
		return ErrMoving
	}
	moving := true
	defer func() {
		if moving {
			e.endMove(id)
		}
	}()
	e.mu.Lock()
	_, wasActive := e.handles[id]
	e.mu.Unlock()
	e.dropHandle(id)
	switch {
	case deleteFiles || row.Mode == store.ModePlay:
		e.removeData(row)
		e.cacheUse.reset()
	case e.inCache(row):
		paths, err := e.moveOut(e.ctx, row, true)
		if err != nil {
			e.endMove(id)
			moving = false
			if wasActive {
				_ = e.activate(e.ctx, id) // carry on as before
			}
			return fmt.Errorf("%w: %w", ErrKeepMove, err)
		}
		_ = removeAllRetry(row.SaveDir)
		e.dirSizes.forget(row.SaveDir)
		e.cacheUse.reset()
		moved := *row
		moved.SaveDir = e.cfg.DownloadsDir
		e.keepPaths(&moved, paths)
	default:
		e.keep(row)
	}
	e.clearCompletion(row.InfoHash)
	e.dropConverted(row.InfoHash)
	_ = os.Remove(e.metaPath(row.InfoHash))
	if err := e.db.Update(func(tx *bolt.Tx) error {
		if _, err := e.db.Progress.In(tx).DeleteWhere(func(w *store.WatchProgress) bool { return w.TorrentID == id }); err != nil {
			return err
		}
		return e.db.Torrents.In(tx).Delete(id)
	}); err != nil {
		return err
	}
	e.publish("torrent.removed", dto.TorrentRemovedEvent{ID: id})
	return nil
}

// removeData deletes the files of a torrent from disk: its folder in the
// streaming cache, or else only the paths known from its file list that no
// other torrent owns. What can't be deleted is logged.
func (e *Engine) removeData(row *store.Torrent) {
	if (row.Mode == store.ModePlay || within(row.SaveDir, e.playsDir())) && inside(e.playsDir(), row.SaveDir) {
		if err := removeAllRetry(row.SaveDir); err != nil {
			e.log.Warn("remove torrent data", "name", row.Name, "path", row.SaveDir, "err", err)
		}
		e.dirSizes.forget(row.SaveDir)
		return
	}
	owned, err := e.ownedPaths(row.ID)
	if err != nil {
		e.log.Warn("remove torrent data: can't tell which files other torrents own; deleting nothing", "name", row.Name, "err", err)
		return
	}
	for _, f := range row.Files {
		p := filepath.Join(row.SaveDir, filepath.FromSlash(f.Path))
		if !inside(row.SaveDir, p) {
			continue
		}
		for _, q := range []string{p, p + ".part"} {
			if owned[pathKey(q)] {
				continue // another torrent's file now
			}
			if err := removeRetry(q); err != nil {
				e.log.Warn("remove torrent file", "name", row.Name, "path", q, "err", err)
			}
		}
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
	row, err := e.db.Torrents.Get(id)
	if err != nil {
		return
	}
	for _, f := range row.Files {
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

var _ = url.QueryEscape
