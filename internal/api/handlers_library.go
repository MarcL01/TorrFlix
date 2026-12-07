package api

import (
	"context"
	"sort"
	"strings"

	"github.com/torrflix/torrflix/ent"
	entprofile "github.com/torrflix/torrflix/ent/profile"
	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	entwatch "github.com/torrflix/torrflix/ent/watchprogress"
	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/release"
)

// metaLibrary answers what the library already holds of a title, and how far
// the active profile got: one entry per episode of a series (whichever
// torrents they came in), the best copy of a film, and the entry to resume.
func (s *Server) metaLibrary(ctx context.Context, in *MetaPath) (*out[TitleLibrary], error) {
	lib := TitleLibrary{Entries: []dto.LibraryEntry{}}
	rows, err := s.DB.Torrent.Query().Where(enttorrent.ImdbID(in.IMDbID), enttorrent.StatusNEQ("removed")).All(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	if len(rows) == 0 {
		return &out[TitleLibrary]{lib}, nil
	}
	progress := map[[2]int]*ent.WatchProgress{}
	if prof := auth.ProfileFrom(ctx); prof != nil {
		ids := make([]int, len(rows))
		for i, t := range rows {
			ids[i] = t.ID
		}
		wps, _ := s.DB.WatchProgress.Query().Where(entwatch.HasProfileWith(entprofile.ID(prof.ID)),
			entwatch.HasTorrentWith(enttorrent.IDIn(ids...))).WithTorrent().All(ctx)
		for _, wp := range wps {
			if wp.Edges.Torrent != nil {
				progress[[2]int{wp.Edges.Torrent.ID, wp.FileIndex}] = wp
			}
		}
	}

	type cand struct {
		e    dto.LibraryEntry
		size int64
	}
	best := map[[2]int]cand{} // (season, episode); a film is (0, 0)
	for _, t := range rows {
		v, err := s.Eng.View(ctx, t.ID)
		if err != nil {
			continue
		}
		videos := mainVideos(v.Files)
		if in.Type != "series" && len(videos) > 1 {
			videos = videos[:1] // a film's torrent: the feature, not the extras
		}
		for _, f := range videos {
			e := dto.LibraryEntry{TorrentID: t.ID, FileIndex: f.Index, Downloaded: f.Size > 0 && f.BytesCompleted >= f.Size}
			if in.Type == "series" {
				e.Season, e.Episode = episodeOf(t, f.Name, len(videos))
				if e.Episode == 0 {
					continue // an extra, or a file we can't place
				}
			}
			if wp := progress[[2]int{t.ID, f.Index}]; wp != nil {
				e.PositionSec, e.DurationSec = wp.PositionSec, wp.DurationSec
				e.Finished = wp.DurationSec > 0 && wp.PositionSec > wp.DurationSec-60
				if wp.PositionSec > 5 || e.Finished {
					at := wp.UpdatedAt
					e.WatchedAt = &at
				}
			}
			if e.WatchedAt != nil && (lib.Resume == nil || e.WatchedAt.After(*lib.Resume.WatchedAt)) {
				r := e
				lib.Resume = &r
			}
			key := [2]int{e.Season, e.Episode}
			if cur, ok := best[key]; !ok || betterCopy(e, f.Size, cur.e, cur.size) {
				best[key] = cand{e, f.Size}
			}
		}
	}
	for _, c := range best {
		lib.Entries = append(lib.Entries, c.e)
	}
	sort.Slice(lib.Entries, func(i, j int) bool {
		a, b := lib.Entries[i], lib.Entries[j]
		if a.Season != b.Season {
			return a.Season < b.Season
		}
		return a.Episode < b.Episode
	})
	return &out[TitleLibrary]{lib}, nil
}

// betterCopy picks between two copies of the same episode or film: the one
// being watched, then the one on disk, then the bigger one.
func betterCopy(a dto.LibraryEntry, aSize int64, b dto.LibraryEntry, bSize int64) bool {
	switch {
	case (a.WatchedAt != nil) != (b.WatchedAt != nil):
		return a.WatchedAt != nil
	case a.WatchedAt != nil && !a.WatchedAt.Equal(*b.WatchedAt):
		return a.WatchedAt.After(*b.WatchedAt)
	case a.Downloaded != b.Downloaded:
		return a.Downloaded
	}
	return aSize > bSize
}

// mainVideos lists a torrent's video files, largest first, leaving out samples.
func mainVideos(files []dto.TorrentFile) []dto.TorrentFile {
	var out []dto.TorrentFile
	for _, f := range files {
		if f.IsVideo && !strings.Contains(strings.ToLower(f.Path), "sample") {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	return out
}

// episodeOf places a file of a series torrent: by its own name (season packs),
// else by what the torrent was added for.
func episodeOf(t *ent.Torrent, name string, videos int) (season, episode int) {
	r := release.Parse(name)
	season, episode = r.Season, r.Episode
	if season == 0 && t.Season != nil {
		season = *t.Season
	}
	if episode == 0 && videos == 1 && t.Episode != nil {
		episode = *t.Episode
	}
	return season, episode
}

// fileEpisode places one file of a torrent (for Continue Watching).
func (s *Server) fileEpisode(ctx context.Context, t *ent.Torrent, idx int) (season, episode int) {
	v, err := s.Eng.View(ctx, t.ID)
	if err != nil {
		return 0, 0
	}
	videos := mainVideos(v.Files)
	for _, f := range v.Files {
		if f.Index == idx {
			return episodeOf(t, f.Name, len(videos))
		}
	}
	return 0, 0
}

// nextEpisode is the episode after season/episode in the title's listing;
// done is true when there is none (or the listing can't be had).
func (s *Server) nextEpisode(ctx context.Context, imdbID string, season, episode int) (nSeason, nEpisode int, done bool) {
	if imdbID == "" {
		return season, episode, true
	}
	d, err := s.Meta.Detail(ctx, "series", imdbID)
	if err != nil {
		return season, episode, true
	}
	return next(d.Seasons, season, episode)
}

func next(seasons []dto.Season, season, episode int) (int, int, bool) {
	var all [][2]int
	for _, sn := range seasons {
		if sn.Number == 0 {
			continue // specials aren't "next"
		}
		for _, e := range sn.Episodes {
			all = append(all, [2]int{sn.Number, e.Episode})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i][0] != all[j][0] {
			return all[i][0] < all[j][0]
		}
		return all[i][1] < all[j][1]
	})
	for _, se := range all {
		if se[0] > season || (se[0] == season && se[1] > episode) {
			return se[0], se[1], false
		}
	}
	return season, episode, true
}
