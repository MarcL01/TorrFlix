package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A slow start answers "not done" after the wait and done once it finishes.
func TestStartJobWait(t *testing.T) {
	j := &startJob{done: make(chan struct{}), created: time.Now()}
	if got := j.wait(context.Background(), "x", 20*time.Millisecond); got.Done || got.ID != "x" {
		t.Fatalf("pending job: %+v", got)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		j.torrent = &Torrent{ID: 7}
		close(j.done)
	}()
	got := j.wait(context.Background(), "x", 5*time.Second)
	if !got.Done || got.Torrent == nil || got.Torrent.ID != 7 {
		t.Fatalf("finished job: %+v", got)
	}
}

// Old jobs are dropped and the store never grows past startMax.
func TestStartJobsBounded(t *testing.T) {
	var js startJobs
	js.add("old", &startJob{done: make(chan struct{}), created: time.Now().Add(-time.Hour)})
	for i := 0; i < startMax+10; i++ {
		js.add(newRequestID(), &startJob{done: make(chan struct{}), created: time.Now()})
	}
	if js.get("old") != nil || len(js.m) > startMax {
		t.Fatalf("jobs: %d, old kept: %v", len(js.m), js.get("old") != nil)
	}
}

// Internal errors stay in the log; known ones keep their message.
func TestStartProblem(t *testing.T) {
	p := startProblem(context.Background(), errors.New("open /secret/path: permission denied"))
	if p.Status != 502 || strings.Contains(p.Detail, "/secret") || !strings.Contains(p.Detail, "request") {
		t.Fatalf("internal error leaked: %+v", p)
	}
	p = startProblem(context.Background(), badRequest("provide a magnet link"))
	if p.Status != 400 || p.Detail != "provide a magnet link" {
		t.Fatalf("known error: %+v", p)
	}
}
