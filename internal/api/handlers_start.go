package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Starting a torrent from a release may wait on Prowlarr fetching it from the
// indexer's site, which can take a minute. Behind a proxy (Cloudflare drops a
// request after 100 s) one long request is fragile, so the web app starts it as a
// job and checks back with short requests.
const (
	startFastWait = 2 * time.Second  // answer at once when it's quick (a magnet in the search result)
	startPollWait = 20 * time.Second // one check-back, far below any proxy's timeout
	startBudget   = 3 * time.Minute  // a whole start, Prowlarr and the indexer included
	startKeep     = 10 * time.Minute // how long a finished job stays readable
	startMax      = 500              // jobs kept at most
)

type startJobs struct {
	mu sync.Mutex
	m  map[string]*startJob
}

type startJob struct {
	done    chan struct{} // closed once torrent or err is set
	torrent *Torrent
	err     *StartError
	created time.Time
}

func (js *startJobs) add(id string, j *startJob) {
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.m == nil {
		js.m = map[string]*startJob{}
	}
	now := time.Now()
	for k, o := range js.m {
		if now.Sub(o.created) > startBudget+startKeep {
			delete(js.m, k)
		}
	}
	for len(js.m) >= startMax { // drop the oldest
		var oldest string
		for k, o := range js.m {
			if oldest == "" || o.created.Before(js.m[oldest].created) {
				oldest = k
			}
		}
		delete(js.m, oldest)
	}
	js.m[id] = j
}

func (js *startJobs) get(id string) *startJob {
	js.mu.Lock()
	defer js.mu.Unlock()
	return js.m[id]
}

// wait returns the job's state once it is done, or after d (or when the client goes away).
func (j *startJob) wait(ctx context.Context, id string, d time.Duration) StartJob {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-j.done:
	case <-t.C:
	case <-ctx.Done():
	}
	select {
	case <-j.done:
		return StartJob{ID: id, Done: true, Torrent: j.torrent, Error: j.err}
	default:
		return StartJob{ID: id}
	}
}

func (s *Server) startTorrent(ctx context.Context, in *bodyIn[AddTorrentInput]) (*out[StartJob], error) {
	id := newRequestID() + newRequestID()
	j := &startJob{done: make(chan struct{}), created: time.Now()}
	s.starts.add(id, j)
	// Not the request's context: the start goes on when the client stops waiting.
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), startBudget)
	body := in.Body
	go func() {
		defer cancel()
		res, err := s.addTorrent(bg, &bodyIn[AddTorrentInput]{Body: body})
		if err != nil {
			j.err = startProblem(bg, err)
		} else {
			t := res.Body
			j.torrent = &t
		}
		close(j.done)
	}()
	return &out[StartJob]{j.wait(ctx, id, startFastWait)}, nil
}

type startIDPath struct {
	ID string `path:"id" maxLength:"64"`
}

func (s *Server) torrentStart(ctx context.Context, in *startIDPath) (*out[StartJob], error) {
	j := s.starts.get(in.ID)
	if j == nil {
		return nil, problem(http.StatusNotFound, "start-not-found",
			"This download request is no longer known (the server may have restarted). Try again.")
	}
	return &out[StartJob]{j.wait(ctx, in.ID, startPollWait)}, nil
}

// startProblem turns a failed start into what the API would have answered, keeping
// internal error text in the log (like errorHook does for responses).
func startProblem(ctx context.Context, err error) *StartError {
	err = mapErr(err)
	var op *opaqueError
	if errors.As(err, &op) {
		id := requestID(ctx)
		slog.Default().Error("torrent start failed", "request_id", id, "status", op.status, "err", op.err)
		detail := op.detail
		if detail == "" {
			detail = "Something went wrong on the server."
		}
		return &StartError{Status: op.status, Type: op.typ, Detail: fmt.Sprintf("%s The server log has the details (request %s).", detail, id)}
	}
	var em *huma.ErrorModel
	if errors.As(err, &em) {
		return &StartError{Status: em.Status, Type: em.Type, Detail: em.Detail}
	}
	var se huma.StatusError
	if errors.As(err, &se) {
		return &StartError{Status: se.GetStatus(), Detail: se.Error()}
	}
	id := requestID(ctx)
	slog.Default().Error("torrent start failed", "request_id", id, "err", err)
	return &StartError{Status: http.StatusInternalServerError, Type: "internal-error",
		Detail: fmt.Sprintf("Something went wrong on the server. The server log has the details (request %s).", id)}
}
