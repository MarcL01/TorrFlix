package meta

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/release"
)

// Candidate is a parsed release awaiting grouping.
type Candidate struct {
	Release dto.Release
	Parsed  release.Info
	// IMDbID is the id reported by Prowlarr/the indexer, if any ("tt1234567").
	IMDbID string
}

// Score ranks releases inside a group (higher is better).
func Score(r dto.Release, pi release.Info) float64 {
	sc := math.Log2(1+float64(max(r.Seeders, 0))) * 10
	sc += float64(release.ResolutionRank(r.Quality.Resolution)) * 8
	if r.Quality.LowQuality {
		sc -= 100
	}
	if r.HasMagnet {
		sc += 2
	}
	if r.Seeders == 0 {
		sc -= 15
	}
	return sc
}

type matchKey struct {
	title string
	year  int
	hint  string
}

// Group clusters releases into titles (Netflix-style cards). typeHint is "movie", "series" or "all".
// Matching: Prowlarr imdb id; else a Cinemeta search by parsed title+year; else a parsed-title key
// (kept as a group only when at least two releases share it, otherwise returned as unmatched).
func (s *Service) Group(ctx context.Context, cands []Candidate, typeHint string) ([]dto.TitleGroup, []dto.Release) {
	type grp struct {
		g     dto.TitleGroup
		score float64
	}
	groups := map[string]*grp{}
	order := []string{}

	// 1. Cinemeta lookups for releases without ids (bounded).
	lookups := map[matchKey]*dto.MetaItem{}
	var lmu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	budget := 12
	for _, c := range cands {
		if c.IMDbID != "" || c.Parsed.Title == "" {
			continue
		}
		k := keyFor(c, typeHint)
		lmu.Lock()
		_, seen := lookups[k]
		if !seen && budget > 0 {
			lookups[k] = nil
			budget--
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				it := s.bestMatch(ctx, k)
				lmu.Lock()
				lookups[k] = it
				lmu.Unlock()
			}()
		}
		lmu.Unlock()
	}
	wg.Wait()

	parsedGroups := map[string][]Candidate{}
	var unmatched []dto.Release
	add := func(key string, base dto.TitleGroup, c Candidate) {
		g := groups[key]
		if g == nil {
			g = &grp{g: base}
			g.g.Releases = []dto.Release{}
			groups[key] = g
			order = append(order, key)
		}
		g.g.Releases = append(g.g.Releases, c.Release)
	}

	for _, c := range cands {
		id := c.IMDbID
		var it *dto.MetaItem
		if id == "" {
			it = lookups[keyFor(c, typeHint)]
			if it != nil {
				id = it.IMDbID
			}
		}
		switch {
		case id != "":
			var base dto.TitleGroup
			if it != nil {
				base = fromItem(*it)
			} else {
				base = dto.TitleGroup{IMDbID: id, Name: c.Parsed.Title, Genres: []string{}, Type: guessType(c)}
				if c.Parsed.Year > 0 {
					y := c.Parsed.Year
					base.Year = &y
				}
				if d, err := s.Detail(ctx, base.Type, id); err == nil {
					base = fromItem(d.MetaItem)
				} else if base.Type == "movie" {
					if d, err := s.Detail(ctx, "series", id); err == nil {
						base = fromItem(d.MetaItem)
					}
				}
			}
			base.Key = id
			add(id, base, c)
		case c.Parsed.Title != "":
			k := fmt.Sprintf("t:%s:%d", release.NormalizeTitle(c.Parsed.Title), c.Parsed.Year)
			parsedGroups[k] = append(parsedGroups[k], c)
		default:
			unmatched = append(unmatched, c.Release)
		}
	}
	for k, list := range parsedGroups {
		if len(list) < 2 {
			unmatched = append(unmatched, list[0].Release)
			continue
		}
		p := list[0].Parsed
		base := dto.TitleGroup{Key: k, Name: p.Title, Type: guessType(list[0]), Genres: []string{}}
		if p.Year > 0 {
			y := p.Year
			base.Year = &y
		}
		for _, c := range list {
			add(k, base, c)
		}
	}

	scores := map[string]float64{}
	pmap := map[string]release.Info{}
	for _, c := range cands {
		pmap[c.Release.GUID+"|"+fmt.Sprint(c.Release.IndexerID)] = c.Parsed
	}
	out := make([]dto.TitleGroup, 0, len(groups))
	for _, key := range order {
		g := groups[key]
		sort.SliceStable(g.g.Releases, func(i, j int) bool {
			a, b := g.g.Releases[i], g.g.Releases[j]
			return Score(a, pmap[a.GUID+"|"+fmt.Sprint(a.IndexerID)]) > Score(b, pmap[b.GUID+"|"+fmt.Sprint(b.IndexerID)])
		})
		if len(g.g.Releases) > 0 {
			r := g.g.Releases[0]
			scores[key] = Score(r, pmap[r.GUID+"|"+fmt.Sprint(r.IndexerID)])
		}
		out = append(out, g.g)
	}
	sort.SliceStable(out, func(i, j int) bool { return scores[out[i].Key] > scores[out[j].Key] })
	if unmatched == nil {
		unmatched = []dto.Release{}
	}
	sort.SliceStable(unmatched, func(i, j int) bool { return unmatched[i].Seeders > unmatched[j].Seeders })
	return out, unmatched
}

func guessType(c Candidate) string {
	if c.Parsed.Season > 0 || c.Parsed.IsPack || c.Parsed.Episode > 0 {
		return "series"
	}
	return "movie"
}

func keyFor(c Candidate, hint string) matchKey {
	h := hint
	if h == "" || h == "all" {
		h = ""
		if c.Parsed.Season > 0 || c.Parsed.Episode > 0 {
			h = "series"
		}
	}
	return matchKey{title: release.NormalizeTitle(c.Parsed.Title), year: c.Parsed.Year, hint: h}
}

func fromItem(it dto.MetaItem) dto.TitleGroup {
	g := dto.TitleGroup{Key: it.IMDbID, IMDbID: it.IMDbID, Type: it.Type, Name: it.Name, Year: it.Year, Poster: it.Poster,
		Background: it.Background, Logo: it.Logo, Rating: it.Rating, Genres: it.Genres, Description: it.Description}
	if g.Genres == nil {
		g.Genres = []string{}
	}
	return g
}

// bestMatch runs a Cinemeta search and returns the best exact-title candidate.
func (s *Service) bestMatch(ctx context.Context, k matchKey) *dto.MetaItem {
	types := []string{"movie", "series"}
	if k.hint != "" {
		types = []string{k.hint}
	} else if k.year == 0 {
		types = []string{"series", "movie"}
	}
	q := k.title
	for _, t := range types {
		items, err := s.SearchTitles(ctx, t, q)
		if err != nil {
			continue
		}
		for i := range items {
			it := items[i]
			if release.NormalizeTitle(it.Name) != k.title {
				continue
			}
			if k.year > 0 && it.Year != nil && abs(*it.Year-k.year) > 1 && t == "movie" {
				continue
			}
			it.Type = t
			return &it
		}
	}
	return nil
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// ScoreOf is exported for tests/search (nothing parsed needed).
func ScoreOf(r dto.Release) float64 { return Score(r, release.Info{}) }

var _ = strings.TrimSpace
