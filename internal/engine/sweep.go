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
func (e *Engine) sweepCache() {
	rows, err := e.db.Torrents.All()
	if err != nil {
		return
	}
	root := filepath.Clean(e.playsDir())
	owned := map[string]bool{} // cache folders a torrent stores its data in
	known := map[string]bool{} // info hashes of the torrents there are
	for _, r := range rows {
		if r.Status == store.StatusRemoved {
			continue // evicted: its data is already gone
		}
		known[strings.ToLower(r.InfoHash)] = true
		owned[filepath.Clean(r.SaveDir)] = true
	}
	sweep := func(dir string, keep func(name string) bool) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, ent := range ents {
			name := ent.Name()
			if !isInfoHash(name) || keep(name) {
				continue
			}
			if info, err := ent.Info(); err != nil || time.Since(info.ModTime()) < sweepGrace {
				continue
			}
			p := filepath.Join(dir, name)
			removeAllRetry(p)
			e.log.Info("streaming cache: removed leftover data", "path", p)
		}
	}
	sweep(root, func(n string) bool { return owned[filepath.Join(root, n)] })
	sweep(e.ConvertedDir(), func(n string) bool { return known[strings.ToLower(n)] })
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
	root := filepath.Clean(e.playsDir())
	return row.Mode == store.ModePlay || strings.HasPrefix(filepath.Clean(row.SaveDir), root+string(filepath.Separator))
}
