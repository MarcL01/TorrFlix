package api

import (
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/store"
)

func TestEpisodeOf(t *testing.T) {
	two, five := 2, 5
	pack := &store.Torrent{Season: &two}
	single := &store.Torrent{Season: &two, Episode: &five}
	cases := []struct {
		t      *store.Torrent
		name   string
		videos int
		se, ep int
	}{
		{pack, "Show.S02E03.1080p.WEB.x264.mkv", 10, 2, 3},
		{pack, "Show - 2x07 - Title.mkv", 10, 2, 7},
		{pack, "Behind the scenes.mkv", 10, 2, 0},      // an extra: not placed
		{single, "show.205.hdtv.mkv", 1, 2, 5},         // the torrent says which
		{single, "Show.S02E05.REPACK.mkv", 1, 2, 5},    // the name agrees
		{&store.Torrent{}, "Show.S01E01.mkv", 1, 1, 1}, // no hints at all
	}
	for _, c := range cases {
		se, ep := episodeOf(c.t, c.name, c.videos)
		if se != c.se || ep != c.ep {
			t.Errorf("%s: got S%dE%d, want S%dE%d", c.name, se, ep, c.se, c.ep)
		}
	}
}

func TestMainVideosSkipsSamplesLargestFirst(t *testing.T) {
	got := mainVideos([]dto.TorrentFile{
		{Index: 0, Path: "Movie/sample/movie-sample.mkv", Size: 50, IsVideo: true},
		{Index: 1, Path: "Movie/extras.mkv", Size: 300, IsVideo: true},
		{Index: 2, Path: "Movie/movie.mkv", Size: 9000, IsVideo: true},
		{Index: 3, Path: "Movie/movie.srt", Size: 10, IsSubtitle: true},
	})
	if len(got) != 2 || got[0].Index != 2 || got[1].Index != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestBetterCopy(t *testing.T) {
	old, recent := time.Now().Add(-time.Hour), time.Now()
	watched := dto.LibraryEntry{WatchedAt: &old}
	watchedLater := dto.LibraryEntry{WatchedAt: &recent}
	onDisk := dto.LibraryEntry{Downloaded: true}
	if !betterCopy(watched, 1, onDisk, 100) {
		t.Error("the copy being watched should win over a downloaded one")
	}
	if !betterCopy(watchedLater, 1, watched, 1) {
		t.Error("the copy watched last should win")
	}
	if !betterCopy(onDisk, 1, dto.LibraryEntry{}, 100) {
		t.Error("a downloaded copy should win over a partial one")
	}
	if !betterCopy(dto.LibraryEntry{}, 200, dto.LibraryEntry{}, 100) {
		t.Error("otherwise the bigger copy should win")
	}
}

func TestNextEpisode(t *testing.T) {
	ep := func(ns ...int) []dto.Episode {
		var out []dto.Episode
		for _, n := range ns {
			out = append(out, dto.Episode{Episode: n})
		}
		return out
	}
	seasons := []dto.Season{{Number: 0, Episodes: ep(1, 2)}, {Number: 2, Episodes: ep(1, 2)}, {Number: 1, Episodes: ep(1, 2, 3)}}
	cases := []struct {
		se, ep, wantSe, wantEp int
		done                   bool
	}{
		{1, 1, 1, 2, false},
		{1, 3, 2, 1, false}, // into the next season
		{2, 2, 2, 2, true},  // the last one
		{0, 2, 1, 1, false}, // after a special, the first real episode
	}
	for _, c := range cases {
		se, e, done := next(seasons, c.se, c.ep)
		if se != c.wantSe || e != c.wantEp || done != c.done {
			t.Errorf("after S%dE%d: got S%dE%d done=%v", c.se, c.ep, se, e, done)
		}
	}
}
