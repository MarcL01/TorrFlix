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
	// 2. Details for the ids Prowlarr gave: each id once, a few at a time.
	known := map[string]dto.TitleGroup{}
	for _, c := range cands {
		id := c.IMDbID
		if id == "" {
			continue
		}
		lmu.Lock()
		_, seen := known[id]
		if !seen {
			known[id] = dto.TitleGroup{}
		}
		lmu.Unlock()
		if seen {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			g := s.titleFor(ctx, id, c)
			lmu.Lock()
			known[id] = g
			lmu.Unlock()
		}()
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
				base = known[id]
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
	out := make([]dto.TitleGroup, 0, len(groups))
	for _, key := range order {
		g := groups[key]
		sortByScore(g.g.Releases)
		if len(g.g.Releases) > 0 {
			scores[key] = ScoreOf(g.g.Releases[0])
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

// titleFor is the card for an IMDb id Prowlarr gave: its details (as the type
// c's name suggests, else the other type), or what c's name says.
func (s *Service) titleFor(ctx context.Context, id string, c Candidate) dto.TitleGroup {
	typ := guessType(c)
	other := map[string]string{"movie": "series", "series": "movie"}[typ]
	for _, t := range []string{typ, other} {
		if d, err := s.Detail(ctx, t, id); err == nil {
			return fromItem(d.MetaItem)
		}
	}
	base := dto.TitleGroup{IMDbID: id, Name: c.Parsed.Title, Genres: []string{}, Type: typ}
	if c.Parsed.Year > 0 {
		y := c.Parsed.Year
		base.Year = &y
	}
	return base
}

// sortByScore orders releases best first.
func sortByScore(rs []dto.Release) {
	sort.SliceStable(rs, func(i, j int) bool { return ScoreOf(rs[i]) > ScoreOf(rs[j]) })
}

// Ranked is cands' releases, best first: the sources of one known title,
// with no grouping or lookups.
func Ranked(cands []Candidate) []dto.Release {
	out := make([]dto.Release, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.Release)
	}
	sortByScore(out)
	return out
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
