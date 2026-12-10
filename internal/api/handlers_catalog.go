package api

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/store"
)

func proxyItem(it *dto.MetaItem) {
	it.Poster, it.Background, it.Logo = dto.ProxyImg(it.Poster), dto.ProxyImg(it.Background), dto.ProxyImg(it.Logo)
	if it.Genres == nil {
		it.Genres = []string{}
	}
}

func proxyItems(l []dto.MetaItem) []dto.MetaItem {
	if l == nil {
		return []dto.MetaItem{}
	}
	for i := range l {
		proxyItem(&l[i])
	}
	return l
}

func (s *Server) suggest(ctx context.Context, in *suggestIn) (*out[Suggestions], error) {
	items, err := s.Meta.Suggest(ctx, in.Q, in.Type, 8)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Suggestions]{Suggestions{Items: proxyItems(items)}}, nil
}

func (s *Server) getMeta(ctx context.Context, in *MetaPath) (*out[MetaDetail], error) {
	d, err := s.Meta.Detail(ctx, in.Type, in.IMDbID)
	if err != nil {
		return nil, mapErr(err)
	}
	proxyItem(&d.MetaItem)
	for i := range d.Seasons {
		for j := range d.Seasons[i].Episodes {
			d.Seasons[i].Episodes[j].Thumbnail = dto.ProxyImg(d.Seasons[i].Episodes[j].Thumbnail)
		}
	}
	return &out[MetaDetail]{d}, nil
}

// itemFromTorrent builds a MetaItem for rows that come from the user's own library.
func (s *Server) itemFromTorrent(ctx context.Context, t *store.Torrent) dto.MetaItem {
	it := dto.MetaItem{Type: "movie", Name: t.SourceTitle, Genres: []string{}, TorrentID: &t.ID}
	if it.Name == "" {
		it.Name = t.Name
	}
	if t.MetaType != nil {
		it.Type = string(*t.MetaType)
	}
	if t.ImdbID != nil {
		it.IMDbID = *t.ImdbID
		if d, err := s.Meta.Detail(ctx, it.Type, it.IMDbID); err == nil {
			it = d.MetaItem
			it.TorrentID = &t.ID
		}
	}
	if t.Poster != nil && it.Poster == "" {
		it.Poster = *t.Poster
	}
	if t.Background != nil && it.Background == "" {
		it.Background = *t.Background
	}
	return it
}

func (s *Server) homeCatalog(ctx context.Context, in *Empty) (*out[HomeCatalog], error) {
	prof := auth.ProfileFrom(ctx)
	cat := HomeCatalog{Rows: []CatalogRow{}}
	ms, _ := s.Settings.Metadata(ctx)

	// Continue watching.
	if prof != nil {
		wps, _ := s.DB.Progress.Filter(func(w *store.WatchProgress) bool { return w.ProfileID == prof.ID && w.PositionSec > 5 })
		sort.SliceStable(wps, func(i, j int) bool { return wps[i].UpdatedAt.After(wps[j].UpdatedAt) })
		if len(wps) > 40 {
			wps = wps[:40]
		}
		items := []dto.MetaItem{}
		seen := map[string]bool{} // one card per show (or per torrent without a title)
		for _, wp := range wps {
			t, err := s.DB.Torrents.Get(wp.TorrentID)
			if err != nil {
				continue
			}
			key := fmt.Sprint("t", t.ID)
			if t.ImdbID != nil {
				key = *t.ImdbID
			}
			if seen[key] {
				continue // an older position in the same show
			}
			seen[key] = true
			it := s.itemFromTorrent(ctx, t)
			fi := wp.FileIndex
			it.FileIndex = &fi
			finished := wp.Finished()
			if it.Type == "series" {
				if se, ep := s.fileEpisode(ctx, t, fi); ep > 0 {
					if finished {
						// Watched to the end: the card offers the next episode, if there is one.
						if se, ep, finished = s.nextEpisode(ctx, it.IMDbID, se, ep); !finished {
							it.TorrentID, it.FileIndex = nil, nil
						}
					}
					it.Season, it.Episode = &se, &ep
				}
			}
			if finished {
				continue
			}
			if wp.DurationSec > 0 && it.TorrentID != nil {
				p := wp.PositionSec / wp.DurationSec
				it.Progress = &p
			}
			items = append(items, it)
			if len(items) >= 20 {
				break
			}
		}
		if len(items) > 0 {
			cat.Rows = append(cat.Rows, CatalogRow{ID: "continue", Title: "Continue Watching", Kind: "continue", Items: proxyItems(items)})
		}
	}
	// Watch now: the latest downloaded or watched; the Watch now page has them all.
	if items, err := s.watchNowItems(ctx, homeWatchNow); err == nil && len(items) > 0 {
		cat.Rows = append(cat.Rows, CatalogRow{ID: "downloads", Title: "Watch Now", Kind: "downloads", Items: proxyItems(items)})
	}

	// Provider rows, fetched concurrently; failures only drop that row.
	type spec struct {
		id, title string
		fetch     func(context.Context) ([]dto.MetaItem, error)
	}
	var specs []spec
	if ms.TraktClientID != "" {
		specs = append(specs,
			spec{"trending-movies", "Trending Movies", func(c context.Context) ([]dto.MetaItem, error) {
				return s.Meta.TraktRow(c, ms.TraktClientID, "movie", "trending")
			}},
			spec{"trending-series", "Trending Shows", func(c context.Context) ([]dto.MetaItem, error) {
				return s.Meta.TraktRow(c, ms.TraktClientID, "series", "trending")
			}})
	}
	specs = append(specs,
		spec{"popular-movies", "Popular Movies", func(c context.Context) ([]dto.MetaItem, error) { return s.Meta.Catalog(c, "movie", "") }},
		spec{"popular-series", "Popular Series", func(c context.Context) ([]dto.MetaItem, error) { return s.Meta.Catalog(c, "series", "") }})
	for _, g := range []struct{ typ, genre string }{{"movie", "Action"}, {"movie", "Comedy"}, {"movie", "Sci-Fi"}, {"series", "Drama"}, {"series", "Crime"}} {
		label := "Movies"
		if g.typ == "series" {
			label = "Series"
		}
		specs = append(specs, spec{fmt.Sprintf("top-%s-%s", g.typ, g.genre), fmt.Sprintf("Top %s %s", g.genre, label),
			func(c context.Context) ([]dto.MetaItem, error) { return s.Meta.Catalog(c, g.typ, g.genre) }})
	}
	results := make([][]dto.MetaItem, len(specs))
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if items, err := sp.fetch(cctx); err == nil {
				if len(items) > 20 {
					items = items[:20]
				}
				results[i] = items
			}
		}()
	}
	wg.Wait()
	var heroSrc *dto.MetaItem
	for i, sp := range specs {
		if len(results[i]) == 0 {
			continue
		}
		items := results[i]
		if heroSrc == nil && (sp.id == "trending-movies" || sp.id == "popular-movies") {
			c := items[0]
			heroSrc = &c
		}
		cat.Rows = append(cat.Rows, CatalogRow{ID: sp.id, Title: sp.title, Kind: "catalog", Items: proxyItems(append([]dto.MetaItem(nil), items...))})
	}
	if heroSrc != nil {
		hero := *heroSrc
		if d, err := s.Meta.Detail(ctx, hero.Type, hero.IMDbID); err == nil {
			hero = d.MetaItem
		}
		proxyItem(&hero)
		cat.Hero = &hero
	}
	return &out[HomeCatalog]{cat}, nil
}

// streamable reports whether a download can be watched now: it has a video
// file it is fetching (or has), and is not failed or still finding its files.
func streamable(t *store.Torrent) bool {
	switch t.Status {
	case store.StatusResolving, store.StatusFetchingMetadata, store.StatusError, store.StatusRemoved:
		return false
	}
	for _, f := range t.Files {
		if f.IsVideo && f.Priority > 0 {
			return true
		}
	}
	return false
}

// homeWatchNow is how many Watch now titles the home page shows.
const homeWatchNow = 12

func (s *Server) watchNow(ctx context.Context, _ *struct{}) (*out[[]MetaItem], error) {
	items, err := s.watchNowItems(ctx, 0)
	if err != nil {
		return nil, err
	}
	return &out[[]MetaItem]{proxyItems(items)}, nil
}

// watchNowItems lists what is downloaded or downloading and can be streamed:
// one card per title (its most complete copy), most recently added or watched
// first; at most limit of them (0: all).
func (s *Server) watchNowItems(ctx context.Context, limit int) ([]dto.MetaItem, error) {
	rows, err := s.DB.Torrents.Filter(func(t *store.Torrent) bool { return t.Mode == store.ModeDownload && streamable(t) })
	if err != nil {
		return nil, err
	}
	type pick struct {
		t        *store.Torrent
		progress float64
		used     time.Time
	}
	best := map[string]*pick{}
	var order []string
	for _, t := range rows {
		key := fmt.Sprint("t", t.ID)
		if t.ImdbID != nil && *t.ImdbID != "" {
			key = *t.ImdbID
		}
		p := pick{t: t, used: t.AddedAt}
		if t.LastAccessedAt.After(p.used) {
			p.used = t.LastAccessedAt
		}
		if v, err := s.Eng.View(ctx, t.ID); err == nil {
			p.progress = v.Progress
		}
		cur, ok := best[key]
		if !ok {
			order = append(order, key)
			best[key] = &p
			continue
		}
		used := cur.used
		if p.used.After(used) {
			used = p.used
		}
		if p.progress > cur.progress {
			*cur = p
		}
		cur.used = used
	}
	sort.SliceStable(order, func(i, j int) bool { return best[order[i]].used.After(best[order[j]].used) })
	if limit > 0 && len(order) > limit {
		order = order[:limit]
	}
	items := make([]dto.MetaItem, 0, len(order))
	for _, k := range order {
		p := best[k]
		it := s.itemFromTorrent(ctx, p.t)
		it.Progress = &p.progress
		items = append(items, it)
	}
	return items, nil
}
