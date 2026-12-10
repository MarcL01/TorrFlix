package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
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
		func(final fanned) {
			if final.OK && final.Failed[3] != nil && len(final.Failed) == 1 && len(final.Pending) == 0 {
				finished <- final.Results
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
	if !errors.Is(err, ErrNoIndexerAnswered) || !strings.HasPrefix(err.Error(), "no indexer answered within") || !reachable(err) {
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
		func(final fanned) { finished <- final.OK && len(final.Results) == 1 })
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
		func(final fanned) { finished <- final.OK })
	if ok := <-finished; ok {
		t.Fatal("a search every indexer failed would be saved as finding nothing")
	}
}

func TestWithSlotCapsRequestsAcrossSearches(t *testing.T) {
	old := indexerSlots
	indexerSlots = make(chan struct{}, 3)
	t.Cleanup(func() { indexerSlots = old })
	var mu sync.Mutex
	running, peak := 0, 0
	slow := func(ctx context.Context, id int) ([]prowlarr.Result, error) {
		return withSlot(ctx, func() ([]prowlarr.Result, error) {
			mu.Lock()
			running++
			peak = max(peak, running)
			mu.Unlock()
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			return []prowlarr.Result{{Title: "x"}}, nil
		})
	}
	var wg sync.WaitGroup
	for range 4 { // four searches of five indexers each
		wg.Add(1)
		go func() {
			defer wg.Done()
			askEach(context.Background(), []int{1, 2, 3, 4, 5}, slow, nil)
		}()
	}
	wg.Wait()
	if peak > 3 {
		t.Fatalf("%d indexer requests ran at once; the cap is 3", peak)
	}
	// A request waiting for a slot gives up with its context.
	indexerSlots = make(chan struct{}, 1)
	indexerSlots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := slow(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
}
