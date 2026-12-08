package engine

import (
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
	var files []string
	for _, f := range row.Files {
		p := filepath.Join(row.SaveDir, filepath.FromSlash(f.Path))
		if onDisk(p) >= 0 || onDisk(p+".part") >= 0 {
			files = append(files, f.Path)
		}
	}
	if len(files) == 0 {
		return
	}
	k, err := e.db.Kept.First(func(k *store.KeptFiles) bool {
		return k.InfoHash == row.InfoHash && filepath.Clean(k.SaveDir) == filepath.Clean(row.SaveDir)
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
		return k.InfoHash == ih && filepath.Clean(k.SaveDir) == filepath.Clean(saveDir)
	})
}

// Kept lists the files of removed downloads still on disk, with their size
// now. Entries whose files are all gone (deleted by hand) are forgotten.
func (e *Engine) Kept() ([]dto.KeptDownload, error) {
	rows, err := e.db.Kept.All()
	if err != nil {
		return nil, err
	}
	out := []dto.KeptDownload{}
	for _, k := range rows {
		var size int64
		n := 0
		for _, f := range k.Files {
			p := filepath.Join(k.SaveDir, filepath.FromSlash(f))
			s := max(onDisk(p), onDisk(p+".part"))
			if s >= 0 {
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
// folders they leave empty), or with deleteFiles false only stops listing them.
func (e *Engine) DeleteKept(id int, deleteFiles bool) error {
	k, err := e.db.Kept.Get(id)
	if err != nil {
		return ErrNotFound
	}
	if deleteFiles {
		for _, f := range k.Files {
			p := filepath.Join(k.SaveDir, filepath.FromSlash(f))
			if !inside(k.SaveDir, p) {
				continue
			}
			removeRetry(p)
			removeRetry(p + ".part")
			pruneEmptyDirs(filepath.Dir(p), k.SaveDir)
		}
	}
	return e.db.Kept.Delete(id)
}

// inside reports whether p lies under dir (a file path from a torrent
// cannot point elsewhere).
func inside(dir, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(p))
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
