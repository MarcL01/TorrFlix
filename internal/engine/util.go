package engine

import (
	g "github.com/anacrolix/generics"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

// set changes a stored torrent atomically (read, fn, write in one transaction).
func (e *Engine) set(id int, fn func(*store.Torrent)) error {
	_, err := e.db.Torrents.Update(id, func(t *store.Torrent) error { fn(t); return nil })
	return err
}

func (e *Engine) setStatus(id int, status string) error {
	return e.set(id, func(t *store.Torrent) { t.Status = status })
}

// setState sets the status and the error message together.
func (e *Engine) setState(id int, status, msg string) error {
	return e.set(id, func(t *store.Torrent) { t.Status, t.Error = status, msg })
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func someFalse() g.Option[bool] { return g.Some(false) }

// removeRetry deletes a path, retrying briefly: on Windows a just-closed (memory mapped)
// torrent file can stay locked for a moment. A path that isn't there is no error.
func removeRetry(p string) (err error) {
	for i := 0; i < 20; i++ {
		err = os.Remove(p)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// renameRetry renames a path, retrying briefly on Windows, where a file that was just closed
// (or is still open elsewhere) can't be renamed for a moment.
func renameRetry(from, to string) (err error) {
	for i := 0; i < 20; i++ {
		err = os.Rename(from, to)
		if err == nil || os.IsNotExist(err) || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func removeAllRetry(p string) (err error) {
	for i := 0; i < 20; i++ {
		if err = os.RemoveAll(p); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// pathKey is a path in a form that compares equal for the same file: cleaned,
// and case-folded where the file system ignores case.
func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p = strings.ToLower(p)
	}
	return p
}

// samePath reports whether a and b name the same folder or file.
func samePath(a, b string) bool { return pathKey(a) == pathKey(b) }

// within reports whether p is dir or lies under it.
func within(p, dir string) bool { return samePath(p, dir) || inside(dir, p) }
