package engine

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
)

// handle is the live state of one torrent inside the client.
type handle struct {
	id   int
	t    *torrent.Torrent
	stop chan struct{}

	readers  atomic.Int32
	lastRead atomic.Int64 // unix nano

	mu        sync.Mutex
	mode      string
	status    string
	sel       map[int]bool // selected file indexes (valid once info is known)
	haveInfo  bool
	rate      float64
	lastBytes int64
	lastTick  time.Time
	peers     int
	completed bool
	size      int64
	done      int64
}

func newHandle(id int, t *torrent.Torrent, mode string) *handle {
	h := &handle{id: id, t: t, mode: mode, stop: make(chan struct{}), sel: map[int]bool{}}
	h.lastRead.Store(time.Now().UnixNano())
	return h
}

func (h *handle) uploadedNow() int64 {
	st := h.t.Stats()
	return st.BytesWrittenData.Int64()
}

func (h *handle) touch() { h.lastRead.Store(time.Now().UnixNano()) }

func (h *handle) idleFor() time.Duration {
	return time.Since(time.Unix(0, h.lastRead.Load()))
}

func (h *handle) closeStop() {
	select {
	case <-h.stop:
	default:
		close(h.stop)
	}
}
