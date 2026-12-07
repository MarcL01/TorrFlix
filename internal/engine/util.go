package engine

import (
	g "github.com/anacrolix/generics"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

func ioCopy(dst io.Writer, src io.Reader) (int64, error) { return io.Copy(dst, src) }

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
// torrent file can stay locked for a moment.
func removeRetry(p string) {
	for i := 0; i < 20; i++ {
		err := os.Remove(p)
		if err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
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

func removeAllRetry(p string) {
	for i := 0; i < 20; i++ {
		if err := os.RemoveAll(p); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
