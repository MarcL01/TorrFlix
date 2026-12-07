package engine

import (
	g "github.com/anacrolix/generics"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/torrflix/torrflix/ent/predicate"
	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	watchprogress "github.com/torrflix/torrflix/ent/watchprogress"
)

func ioCopy(dst io.Writer, src io.Reader) (int64, error) { return io.Copy(dst, src) }

func watchprogressHasTorrent(id int) predicate.WatchProgress {
	return watchprogress.HasTorrentWith(enttorrent.ID(id))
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
