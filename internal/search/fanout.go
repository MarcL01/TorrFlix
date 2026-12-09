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
	// indexerSlots caps the indexer searches running at once, across every
	// search (stragglers included), so repeated searches don't pile up.
	indexerSlots = make(chan struct{}, 16)
)

// withSlot runs fn once one of indexerSlots is free (or fails with ctx).
func withSlot[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	slots := indexerSlots
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
	defer func() { <-slots }()
	return fn()
}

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
// stragglers keep going (detached from ctx, up to indexerTimeout); if
// Pending was not empty, finish gets the whole answer once they are done
// (with no Pending).
func askEach(ctx context.Context, ids []int, ask askFn, finish func(final fanned)) fanned {
	type answer struct {
		id  int
		res []prowlarr.Result
		err error
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexerTimeout)
	answers := make(chan answer, len(ids))
	for _, id := range ids {
		go func() {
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
		final := fanned{Results: append([]prowlarr.Result(nil), out.Results...), Failed: map[int]error{}, OK: out.OK}
		for id, err := range out.Failed {
			final.Failed[id] = err
		}
		for len(got) < len(ids) {
			a := <-answers
			got[a.id] = a
			if a.err != nil {
				final.Failed[a.id] = a.err
				continue
			}
			final.OK = true
			final.Results = append(final.Results, a.res...)
		}
		if finish != nil {
			finish(final)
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
