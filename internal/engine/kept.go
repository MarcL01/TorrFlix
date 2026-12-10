package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/store"
)

// keep remembers which files of a download being removed stay on disk, so
// they still show up (and still count) somewhere and can be deleted later.
func (e *Engine) keep(row *store.Torrent) {
	paths := make([]string, 0, len(row.Files))
	for _, f := range row.Files {
		paths = append(paths, f.Path)
	}
	e.keepPaths(row, paths)
}

// keepPaths records the files at paths (relative to row.SaveDir, slash
// separated) that are on disk and no other torrent owns.
func (e *Engine) keepPaths(row *store.Torrent, paths []string) {
	owned, _ := e.ownedPaths(row.ID) // recording too much is harmless: deletes check again
	var files []string
	for _, f := range paths {
		p := filepath.Join(row.SaveDir, filepath.FromSlash(f))
		if !inside(row.SaveDir, p) {
			continue
		}
		if _, ok := keptSize(p, owned); ok && !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return
	}
	k, err := e.db.Kept.First(func(k *store.KeptFiles) bool {
		return k.InfoHash == row.InfoHash && samePath(k.SaveDir, row.SaveDir)
	})
	if err != nil {
		k = &store.KeptFiles{InfoHash: row.InfoHash, SaveDir: row.SaveDir}
	}
	for _, f := range files {
		if !slices.Contains(k.Files, f) {
			k.Files = append(k.Files, f)
		}
	}
	k.Name, k.ImdbID, k.Poster, k.KeptAt = row.Name, row.ImdbID, row.Poster, time.Now()
	if err := e.db.Kept.Put(k); err != nil {
		e.log.Warn("kept files: could not record", "name", row.Name, "err", err)
	}
}

// unkeep forgets kept files that a torrent added again downloads into: they
// are its data once more.
func (e *Engine) unkeep(ih, saveDir string) {
	_, _ = e.db.Kept.DeleteWhere(func(k *store.KeptFiles) bool {
		return k.InfoHash == ih && samePath(k.SaveDir, saveDir)
	})
}

// ownedPaths is the set (by pathKey) of the files, finished or not, of every
// torrent there is other than the one with ID except: kept files that are
// one of those again belong to that torrent, not to the kept record.
func (e *Engine) ownedPaths(except int) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := e.db.Torrents.All()
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		if r.ID == except || r.Status == store.StatusRemoved {
			continue
		}
		for _, f := range r.Files {
			p := filepath.Join(r.SaveDir, filepath.FromSlash(f.Path))
			out[pathKey(p)] = true
			out[pathKey(p+".part")] = true
		}
	}
	return out, nil
}

// keptSize is the size of a kept file (or of its unfinished .part), not
// counting what a torrent owns; ok is false when there is none.
func keptSize(p string, owned map[string]bool) (size int64, ok bool) {
	size = -1
	for _, q := range []string{p, p + ".part"} {
		if !owned[pathKey(q)] {
			size = max(size, onDisk(q))
		}
	}
	return size, size >= 0
}

// Kept lists the files of removed downloads still on disk, with their size
// now. Entries whose files are all gone (deleted by hand, or a torrent's
// files again) are forgotten.
func (e *Engine) Kept() ([]dto.KeptDownload, error) {
	rows, err := e.db.Kept.All()
	if err != nil {
		return nil, err
	}
	owned, _ := e.ownedPaths(0)
	out := []dto.KeptDownload{}
	for _, k := range rows {
		var size int64
		n := 0
		for _, f := range k.Files {
			p := filepath.Join(k.SaveDir, filepath.FromSlash(f))
			if s, ok := keptSize(p, owned); ok {
				size += s
				n++
			}
		}
		if n == 0 {
			_ = e.db.Kept.Delete(k.ID)
			continue
		}
		out = append(out, dto.KeptDownload{ID: k.ID, Name: k.Name, InfoHash: k.InfoHash, Folder: k.SaveDir,
			Files: n, Size: size, ImdbID: k.ImdbID, Poster: k.Poster, KeptAt: k.KeptAt})
	}
	slices.SortFunc(out, func(a, b dto.KeptDownload) int { return b.KeptAt.Compare(a.KeptAt) })
	return out, nil
}

// DeleteKept deletes kept files from disk (exactly the recorded ones, and
// folders they leave empty, never a file a torrent owns), or with deleteFiles
// false only stops listing them. When some can't be deleted it returns
// ErrPartialDelete, and the record lists just those.
func (e *Engine) DeleteKept(id int, deleteFiles bool) error {
	k, err := e.db.Kept.Get(id)
	if err != nil {
		if store.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	if !deleteFiles {
		return e.db.Kept.Delete(id)
	}
	owned, err := e.ownedPaths(0)
	if err != nil {
		return err // can't tell which files torrents own: delete nothing
	}
	var left, failed []string
	for _, f := range k.Files {
		p := filepath.Join(k.SaveDir, filepath.FromSlash(f))
		if !inside(k.SaveDir, p) {
			continue
		}
		stuck := false
		for _, q := range []string{p, p + ".part"} {
			if owned[pathKey(q)] {
				continue // a torrent's file again: not ours to delete
			}
			if err := removeRetry(q); err != nil {
				e.log.Warn("kept files: could not delete", "path", q, "err", err)
				failed = append(failed, filepath.Base(q))
				stuck = true
			}
		}
		pruneEmptyDirs(filepath.Dir(p), k.SaveDir)
		if stuck {
			left = append(left, f)
		}
	}
	if len(left) == 0 {
		return e.db.Kept.Delete(id)
	}
	k.Files = left
	if err := e.db.Kept.Put(k); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrPartialDelete, strings.Join(failed, ", "))
}

// inside reports whether p lies under dir (a file path from a torrent
// cannot point elsewhere).
func inside(dir, p string) bool {
	rel, err := filepath.Rel(pathKey(dir), pathKey(p))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// onDisk is the size of a regular file, or -1 when there is none.
func onDisk(p string) int64 {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return -1
	}
	return info.Size()
}
