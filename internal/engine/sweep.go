package engine

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

// sweepGrace leaves alone what was written lately: a torrent being added
// right now may have its folder before the sweep sees its row.
const sweepGrace = 10 * time.Minute

// sweepCache deletes what the streaming cache holds for no torrent: the data
// of a torrent removed without its files (possible before removing always
// cleared the cache), or converted video of a torrent that is gone. Such
// leftovers were never evicted and still counted against the cache size.
// Only folders named by an info hash are touched, nothing else in the folder.
//
// Folders are matched by name (the info hash), not by the path stored with a
// torrent: a cache_dir spelled differently since must not make live data
// look orphaned.
func (e *Engine) sweepCache() {
	rows, err := e.db.Torrents.All()
	if err != nil {
		return
	}
	root := filepath.Clean(e.playsDir())
	owned := map[string]bool{} // cache folder names a torrent stores its data in
	known := map[string]bool{} // info hashes of the torrents there are
	for _, r := range rows {
		ih := strings.ToLower(r.InfoHash)
		if e.inUse(r.ID) || e.isMoving(r.ID) {
			owned[ih], known[ih] = true, true // whatever its row says, it is being read
			continue
		}
		if r.Status == store.StatusRemoved {
			continue // evicted: its data is already gone
		}
		known[ih] = true
		if r.Mode == store.ModePlay || !samePath(r.SaveDir, e.cfg.DownloadsDir) {
			owned[ih] = true
			owned[strings.ToLower(filepath.Base(r.SaveDir))] = true
		}
	}
	sweep := func(dir string, keep map[string]bool) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, ent := range ents {
			name := ent.Name()
			if !isInfoHash(name) || keep[strings.ToLower(name)] {
				continue
			}
			if info, err := ent.Info(); err != nil || time.Since(info.ModTime()) < sweepGrace {
				continue
			}
			p := filepath.Join(dir, name)
			if err := removeAllRetry(p); err != nil {
				e.log.Warn("streaming cache: could not remove leftover data", "path", p, "err", err)
				continue
			}
			e.dirSizes.forget(p)
			e.log.Info("streaming cache: removed leftover data", "path", p)
		}
	}
	sweep(root, owned)
	sweep(e.ConvertedDir(), known)
	e.cacheUse.reset()
}

func isInfoHash(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// inCache reports whether a torrent keeps its data in the streaming cache.
func (e *Engine) inCache(row *store.Torrent) bool {
	return row.Mode == store.ModePlay || inside(e.playsDir(), row.SaveDir)
}

func (e *Engine) isMoving(id int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.moving[id]
}
