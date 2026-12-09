package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/torrflix/torrflix/internal/store"
)

// errDestExists: a different file already has a moved file's place.
var errDestExists = errors.New("a different file is already there")

// moveOut moves a torrent's files (finished, or unfinished .part files) from
// its folder in the streaming cache to the downloads folder: renamed on the
// same disk, copied to another one. It is all or nothing: on an error or when
// ctx ends, what was moved goes back and the cache still holds everything.
//
// A file already at the destination with the same size is the same data (a
// kept copy of this torrent): it stays and the cache copy goes. A different
// one is left alone: with freeName the file moves in next to it under a free
// name ("name (2).mkv"), otherwise moving fails with errDestExists (a live
// torrent can't have its files renamed).
//
// It returns where the files are now, relative to the downloads folder,
// slash separated.
func (e *Engine) moveOut(ctx context.Context, row *store.Torrent, freeName bool) ([]string, error) {
	dl := e.cfg.DownloadsDir
	type move struct {
		src, dst string
		tmp      string // the copy, on another disk, until it takes dst's name
		drop     bool   // the same file is at dst already
		renamed  bool   // moved by renaming
		placed   bool   // the copy has its final name
	}
	var plan []*move
	var out []string
	taken := map[string]bool{}
	for _, f := range row.Files {
		for _, suffix := range []string{"", ".part"} {
			rel := filepath.FromSlash(f.Path) + suffix
			src := filepath.Join(row.SaveDir, rel)
			dst := filepath.Join(dl, rel)
			if !inside(row.SaveDir, src) || !inside(dl, dst) {
				continue
			}
			si, err := os.Stat(src)
			if err != nil || !si.Mode().IsRegular() {
				continue
			}
			m := &move{src: src, dst: dst}
			if di, err := os.Lstat(dst); err == nil {
				switch {
				case di.Mode().IsRegular() && di.Size() == si.Size():
					m.drop = true
				case freeName:
					m.dst = freeSpot(dst, taken)
				default:
					return nil, fmt.Errorf("%w: %s", errDestExists, dst)
				}
			}
			taken[pathKey(m.dst)] = true
			plan = append(plan, m)
			if r, err := filepath.Rel(dl, m.dst); err == nil {
				out = append(out, filepath.ToSlash(r))
			}
		}
	}

	undo := func() {
		for i := len(plan) - 1; i >= 0; i-- {
			m := plan[i]
			switch {
			case m.renamed:
				_ = renameRetry(m.dst, m.src)
			case m.placed:
				_ = removeRetry(m.dst) // the source is still there
			case m.tmp != "":
				_ = removeRetry(m.tmp)
			}
			if !m.drop {
				pruneEmptyDirs(filepath.Dir(m.dst), dl)
			}
		}
	}
	// Prepare: rename what can be, copy the rest next to its destination.
	for _, m := range plan {
		if m.drop {
			continue
		}
		if err := ctx.Err(); err != nil {
			undo()
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(m.dst), 0o755); err != nil {
			undo()
			return nil, err
		}
		if err := renameRetry(m.src, m.dst); err == nil {
			m.renamed = true
			continue
		}
		m.tmp = m.dst + ".torrflix-copy"
		if err := copyFile(ctx, m.src, m.tmp); err != nil {
			undo()
			return nil, err
		}
	}
	// Commit: copies take their names; only then do the sources go.
	for _, m := range plan {
		if m.tmp == "" {
			continue
		}
		if err := renameRetry(m.tmp, m.dst); err != nil {
			undo()
			return nil, err
		}
		m.placed = true
	}
	for _, m := range plan {
		if m.drop || m.placed {
			if err := removeRetry(m.src); err != nil {
				e.log.Warn("move to downloads: cache copy left", "path", m.src, "err", err)
			}
		}
	}
	return out, nil
}

// freeSpot is p, or "name (2).ext", "name (3).ext"… whichever is neither on
// disk nor taken.
func freeSpot(p string, taken map[string]bool) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	if ext == ".part" { // keep it unfinished: "name (2).mkv.part"
		inner := filepath.Ext(base)
		base, ext = strings.TrimSuffix(base, inner), inner+ext
	}
	for n := 2; ; n++ {
		c := fmt.Sprintf("%s (%d)%s", base, n, ext)
		if _, err := os.Lstat(c); os.IsNotExist(err) && !taken[pathKey(c)] {
			return c
		}
	}
}

// copyFile copies src to dst, stopping (and removing dst) when ctx ends.
func copyFile(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, in})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

// ctxReader stops reading once ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
