package search

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/torrflix/torrflix/internal/prowlarr"
)

// Prowlarr answers a search only once every indexer in it has, so one slow
// indexer (a Cloudflare challenge, a far-away tracker, a VPN) held back the
// results of all the others, and past the timeout lost them all ("cannot
// reach Prowlarr: context deadline exceeded"). Each indexer is asked on its
// own instead: the results come back once the indexers with results are in,
// and a straggler keeps searching in the background, its results saved for
// the next time the search is shown.
var (
	// indexerTimeout is how long one indexer may take (Prowlarr's own
	// indexer timeout is about as long).
	indexerTimeout = 90 * time.Second
	// stragglerWait is how much longer the others are waited for once one
	// indexer has answered with results.
	stragglerWait = 10 * time.Second
	// fanout caps the indexer searches running at once.
	fanout = 16
)

// askFn searches one indexer.
type askFn func(ctx context.Context, indexer int) ([]prowlarr.Result, error)

// fanned is what askEach gathered by the time it returned.
type fanned struct {
	Results []prowlarr.Result
	Failed  map[int]error // indexer → why it gave nothing
	Pending []int         // indexers still searching (in the background)
	OK      bool          // at least one indexer answered
}

// askEach asks every indexer at once and returns when all have answered,
// stragglerWait after the first one with results, or when ctx ends. The
// stragglers keep going (detached from ctx, up to indexerTimeout); once they
// are done, finish gets everything that was found and whether any indexer
// answered at all, if Pending was not empty.
func askEach(ctx context.Context, ids []int, ask askFn, finish func(all []prowlarr.Result, ok bool)) fanned {
	type answer struct {
		id  int
		res []prowlarr.Result
		err error
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexerTimeout)
	answers := make(chan answer, len(ids))
	slots := make(chan struct{}, fanout)
	for _, id := range ids {
		go func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			res, err := ask(bg, id)
			answers <- answer{id, res, err}
		}()
	}

	got := map[int]answer{}
	var grace <-chan time.Time
wait:
	for len(got) < len(ids) {
		select {
		case a := <-answers:
			got[a.id] = a
			if a.err == nil && len(a.res) > 0 && grace == nil {
				grace = time.After(stragglerWait)
			}
		case <-grace:
			break wait
		case <-ctx.Done():
			break wait
		}
	}

	out := fanned{Failed: map[int]error{}}
	for _, id := range ids {
		a, ok := got[id]
		switch {
		case !ok:
			out.Pending = append(out.Pending, id)
		case a.err != nil:
			out.Failed[id] = a.err
		default:
			out.OK = true
			out.Results = append(out.Results, a.res...)
		}
	}
	if len(out.Pending) == 0 {
		cancel()
		return out
	}
	go func() {
		defer cancel()
		all, ok := append([]prowlarr.Result(nil), out.Results...), out.OK
		for len(got) < len(ids) {
			a := <-answers
			got[a.id] = a
			if a.err == nil {
				ok = true
				all = append(all, a.res...)
			}
		}
		if finish != nil {
			finish(all, ok)
		}
	}()
	return out
}

// indexerProblem says, for the page, why one indexer gave nothing.
func indexerProblem(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("no answer within %s", indexerTimeout)
	}
	return err.Error()
}
