package engine

import (
	"context"
	"sort"
	"time"

	"github.com/anacrolix/torrent"

	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	enttorrentfile "github.com/torrflix/torrflix/ent/torrentfile"
	"github.com/torrflix/torrflix/internal/dto"
)

func (e *Engine) loop() {
	defer e.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-t.C:
			n++
			e.tick()
			if n%5 == 0 {
				e.persistAll(e.ctx)
			}
			if n%20 == 0 {
				e.dropIdlePlays(e.ctx)
				e.evict(e.ctx)
			}
		}
	}
}

// tick samples every active handle, publishes torrent.progress and handles completion.
func (e *Engine) tick() {
	e.mu.Lock()
	hs := make([]*handle, 0, len(e.handles))
	for _, h := range e.handles {
		hs = append(hs, h)
	}
	e.mu.Unlock()
	now := time.Now()
	for _, h := range hs {
		h.mu.Lock()
		if !h.haveInfo {
			h.mu.Unlock()
			continue
		}
		size, done, anySel := h.counts()
		st := h.t.Stats()
		bytes := st.BytesReadUsefulData.Int64()
		if !h.lastTick.IsZero() {
			dt := now.Sub(h.lastTick).Seconds()
			if dt > 0 {
				inst := float64(bytes-h.lastBytes) / dt
				h.rate = h.rate*0.6 + inst*0.4
				if h.rate < 1 {
					h.rate = 0
				}
			}
		}
		h.lastBytes, h.lastTick = bytes, now
		h.peers = st.ActivePeers
		h.size, h.done = size, done
		wasComplete := h.completed
		complete := anySel && done >= size
		status := "downloading"
		if complete {
			status = "completed"
		}
		if !anySel {
			status = "queued"
		}
		h.status = status
		mode := h.mode
		h.mu.Unlock()

		if complete && !wasComplete {
			h.mu.Lock()
			h.completed = true
			h.mu.Unlock()
			e.onComplete(h)
			continue
		}
		if complete && h.readers.Load() == 0 {
			// Completed but kept alive for readers: drop as soon as nobody reads.
			e.finishDrop(h)
			continue
		}
		if status == "downloading" || status == "queued" {
			var eta *int64
			if rate := int64(h.rate); rate > 0 && size > done {
				v := (size - done) / rate
				eta = &v
			}
			p := 0.0
			if size > 0 {
				p = float64(done) / float64(size)
			}
			e.publish("torrent.progress", dto.TorrentProgressEvent{ID: h.id, Size: size, BytesCompleted: done, Progress: p,
				DownRate: int64(h.rate), Peers: h.peers, ETA: eta, Status: status})
		}
		_ = mode
	}
}

// counts returns the total and completed bytes of the selected files (the whole
// torrent, with nothing done, when none are selected). Call with h.mu held and
// h.haveInfo set.
func (h *handle) counts() (size, done int64, anySel bool) {
	for i, f := range h.t.Files() {
		if h.sel[i] {
			anySel = true
			size += f.Length()
			done += f.BytesCompleted()
		}
	}
	if !anySel {
		size, done = h.t.Length(), 0
	}
	return size, done, anySel
}

// onComplete marks a torrent completed and drops it from the swarm (never seed).
func (e *Engine) onComplete(h *handle) {
	ctx := e.ctx
	e.persistOne(ctx, h.id)
	e.log.Info("torrent complete; dropping from swarm", "id", h.id, "name", h.t.Name())
	if h.readers.Load() == 0 {
		// Before reporting completed, so the files already have their final names and place.
		e.finishDrop(h)
	}
	_ = e.db.Torrent.UpdateOneID(h.id).SetStatus("completed").SetCompletedAt(time.Now()).Exec(ctx)
	e.emitUpdated(ctx, h.id)
}

func (e *Engine) finishDrop(h *handle) {
	e.persistOne(e.ctx, h.id)
	e.dropHandle(h.id)
	e.finalizePartFiles(e.ctx, h.id)
	// Move finished promoted downloads out of the plays cache.
	if row, err := e.db.Torrent.Get(e.ctx, h.id); err == nil && row.Mode == "download" {
		if err := e.relocate(e.ctx, h.id); err != nil {
			e.log.Warn("relocate", "id", h.id, "err", err)
		}
	}
}

func (e *Engine) persistAll(ctx context.Context) {
	e.mu.Lock()
	ids := make([]int, 0, len(e.handles))
	for id := range e.handles {
		ids = append(ids, id)
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.persistOne(ctx, id)
	}
}

// persistOne writes the live byte counters of a handle to the DB.
func (e *Engine) persistOne(ctx context.Context, id int) {
	e.mu.Lock()
	h := e.handles[id]
	e.mu.Unlock()
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.haveInfo {
		h.mu.Unlock()
		return
	}
	size, done, status := h.size, h.done, h.status
	type fp struct {
		idx  int
		done int64
	}
	fps := make([]fp, 0)
	for i, f := range h.t.Files() {
		fps = append(fps, fp{i, f.BytesCompleted()})
	}
	h.mu.Unlock()
	upd := e.db.Torrent.UpdateOneID(id).SetBytesCompleted(done)
	if size > 0 {
		upd.SetSize(size)
	}
	if status == "downloading" || status == "queued" {
		upd.SetStatus(enttorrent.Status(status))
	}
	_ = upd.Exec(ctx)
	rows, err := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(id))).All(ctx)
	if err != nil {
		return
	}
	byIdx := map[int]int64{}
	for _, f := range fps {
		byIdx[f.idx] = f.done
	}
	for _, r := range rows {
		if d, ok := byIdx[r.Index]; ok && d != r.BytesCompleted {
			_ = e.db.TorrentFile.UpdateOneID(r.ID).SetBytesCompleted(d).Exec(ctx)
		}
	}
}

// dropIdlePlays frees swarm resources for play torrents nobody is reading.
func (e *Engine) dropIdlePlays(ctx context.Context) {
	e.mu.Lock()
	var idle []*handle
	for _, h := range e.handles {
		h.mu.Lock()
		mode := h.mode
		h.mu.Unlock()
		if mode == "play" && h.readers.Load() == 0 && h.idleFor() > e.cfg.IdlePlayTimeout {
			idle = append(idle, h)
		}
	}
	e.mu.Unlock()
	for _, h := range idle {
		e.persistOne(ctx, h.id)
		e.dropHandle(h.id)
		_ = e.db.Torrent.UpdateOneID(h.id).SetStatus("queued").Exec(ctx)
		e.emitUpdated(ctx, h.id)
	}
}

// evict enforces plays_cache_max with LRU eviction of play torrents that are not in use.
func (e *Engine) evict(ctx context.Context) {
	max := e.cfg.PlaysCacheMax
	if max <= 0 {
		return
	}
	rows, err := e.db.Torrent.Query().Where(enttorrent.ModeEQ("play"), enttorrent.StatusNEQ("removed")).All(ctx)
	if err != nil {
		return
	}
	var used int64
	for _, r := range rows {
		used += r.BytesCompleted
	}
	if used <= max {
		return
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].LastAccessedAt.Before(rows[j].LastAccessedAt) })
	for _, r := range rows {
		if used <= max {
			break
		}
		e.mu.Lock()
		h := e.handles[r.ID]
		e.mu.Unlock()
		if h != nil && (h.readers.Load() > 0 || h.idleFor() < time.Minute) {
			continue
		}
		if time.Since(r.LastAccessedAt) < time.Minute {
			continue
		}
		e.dropHandle(r.ID)
		removeAllRetry(r.SaveDir)
		e.clearCompletion(r.InfoHash)
		used -= r.BytesCompleted
		_ = e.db.Torrent.UpdateOneID(r.ID).SetStatus("removed").SetBytesCompleted(0).Exec(ctx)
		files, _ := e.db.TorrentFile.Query().Where(enttorrentfile.HasTorrentWith(enttorrent.ID(r.ID))).All(ctx)
		for _, f := range files {
			_ = e.db.TorrentFile.UpdateOneID(f.ID).SetBytesCompleted(0).Exec(ctx)
		}
		e.log.Info("plays cache: evicted", "id", r.ID, "name", r.Name)
		e.publish("torrent.removed", dto.TorrentRemovedEvent{ID: r.ID})
	}
}

// Evict runs cache eviction now (tests / after adds).
func (e *Engine) Evict(ctx context.Context) { e.evict(ctx) }

var _ torrent.PiecePriority
