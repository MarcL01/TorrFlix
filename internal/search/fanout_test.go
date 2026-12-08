package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/prowlarr"
)

func shortWaits(t *testing.T, timeout, grace time.Duration) {
	t.Helper()
	oldT, oldG := indexerTimeout, stragglerWait
	indexerTimeout, stragglerWait = timeout, grace
	t.Cleanup(func() { indexerTimeout, stragglerWait = oldT, oldG })
}

func titles(rs []prowlarr.Result) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Title)
	}
	slices.Sort(out)
	return out
}

// fakeIndexers answers each indexer after its delay, with one result named
// after it, or with err; a delay past the deadline waits for the deadline.
func fakeIndexers(delay map[int]time.Duration, fail map[int]error) askFn {
	return func(ctx context.Context, id int) ([]prowlarr.Result, error) {
		select {
		case <-time.After(delay[id]):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if err := fail[id]; err != nil {
			return nil, err
		}
		return []prowlarr.Result{{Title: "from-" + string(rune('0'+id))}}, nil
	}
}

func TestAskEachDoesNotWaitForASlowIndexer(t *testing.T) {
	shortWaits(t, 5*time.Second, 200*time.Millisecond)
	finished := make(chan []prowlarr.Result, 1)
	start := time.Now()
	f := askEach(context.Background(), []int{1, 2, 3},
		fakeIndexers(map[int]time.Duration{2: 1500 * time.Millisecond}, map[int]error{3: errors.New("HTTP 500")}),
		func(all []prowlarr.Result, ok bool) {
			if ok {
				finished <- all
			}
		})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("waited %v for the slow indexer", took)
	}
	if got := titles(f.Results); !slices.Equal(got, []string{"from-1"}) || !f.OK {
		t.Fatalf("results %v ok=%v", got, f.OK)
	}
	if f.Failed[3] == nil || len(f.Failed) != 1 || !slices.Equal(f.Pending, []int{2}) {
		t.Fatalf("failed %v pending %v", f.Failed, f.Pending)
	}
	select {
	case all := <-finished:
		if got := titles(all); !slices.Equal(got, []string{"from-1", "from-2"}) {
			t.Fatalf("background answer %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the straggler's results were never handed over")
	}
}

func TestAskEachWaitsPastEmptyAnswers(t *testing.T) {
	shortWaits(t, 5*time.Second, 100*time.Millisecond)
	empty := func(ctx context.Context, id int) ([]prowlarr.Result, error) {
		if id == 1 {
			return nil, nil // answers at once, with nothing
		}
		return fakeIndexers(map[int]time.Duration{2: 400 * time.Millisecond}, nil)(ctx, id)
	}
	f := askEach(context.Background(), []int{1, 2}, empty, nil)
	if got := titles(f.Results); !slices.Equal(got, []string{"from-2"}) || len(f.Pending) != 0 {
		t.Fatalf("results %v pending %v", got, f.Pending)
	}
}

func TestAskEachAllTimingOut(t *testing.T) {
	shortWaits(t, 150*time.Millisecond, time.Second)
	ids := []int{1, 2}
	f := askEach(context.Background(), ids, fakeIndexers(map[int]time.Duration{1: time.Hour, 2: time.Hour}, nil), nil)
	if f.OK || len(f.Pending) != 0 || len(f.Failed) != 2 {
		t.Fatalf("%+v", f)
	}
	err := allFailed(ids, f.Failed)
	if !strings.HasPrefix(err.Error(), "no indexer answered") || !reachable(err) {
		t.Fatalf("error %v (reachable=%v)", err, reachable(err))
	}
	if msg := indexerProblem(f.Failed[1]); !strings.Contains(msg, "no answer within") {
		t.Fatalf("problem %q", msg)
	}
	// Prowlarr itself down: its own error, and the connection is lost.
	down := errors.New("cannot reach Prowlarr: connection refused")
	if err := allFailed(ids, map[int]error{1: down, 2: down}); err != down || reachable(err) {
		t.Fatalf("down: %v", err)
	}
}

func TestAskEachCallerLeavingEarly(t *testing.T) {
	shortWaits(t, 5*time.Second, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	finished := make(chan bool, 1)
	f := askEach(ctx, []int{1}, fakeIndexers(map[int]time.Duration{1: 300 * time.Millisecond}, nil),
		func(all []prowlarr.Result, ok bool) { finished <- ok && len(all) == 1 })
	if f.OK || !slices.Equal(f.Pending, []int{1}) {
		t.Fatalf("%+v", f)
	}
	// The search goes on without the page and is still saved.
	select {
	case ok := <-finished:
		if !ok {
			t.Fatal("background search lost its result")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("background search never finished")
	}
}

func TestAskEachNothingFoundIsNotSaved(t *testing.T) {
	shortWaits(t, 5*time.Second, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	finished := make(chan bool, 1)
	askEach(ctx, []int{1}, fakeIndexers(map[int]time.Duration{1: 200 * time.Millisecond}, map[int]error{1: errors.New("boom")}),
		func(_ []prowlarr.Result, ok bool) { finished <- ok })
	if ok := <-finished; ok {
		t.Fatal("a search every indexer failed would be saved as finding nothing")
	}
}
