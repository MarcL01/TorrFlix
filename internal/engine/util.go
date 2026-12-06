package engine

import (
	g "github.com/anacrolix/generics"
	"io"
	"os"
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

func removeAllRetry(p string) {
	for i := 0; i < 20; i++ {
		if err := os.RemoveAll(p); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
