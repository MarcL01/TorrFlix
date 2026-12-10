package meta

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/torrflix/torrflix/internal/dto"
)

type cmMeta struct {
	ID          string   `json:"id"`
	IMDbID      string   `json:"imdb_id"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Poster      string   `json:"poster"`
	Background  string   `json:"background"`
	Logo        string   `json:"logo"`
	Description string   `json:"description"`
	IMDbRating  string   `json:"imdbRating"`
	Year        any      `json:"year"`
	ReleaseInfo string   `json:"releaseInfo"`
	Runtime     string   `json:"runtime"`
	Genres      []string `json:"genres"`
	Genre       []string `json:"genre"`
	Cast        []string `json:"cast"`
	Director    []string `json:"director"`
	Trailers    []struct {
		Source string `json:"source"`
		Type   string `json:"type"`
	} `json:"trailers"`
	TrailerStreams []struct {
		YtID string `json:"ytId"`
	} `json:"trailerStreams"`
	Videos []struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Season      int    `json:"season"`
		Episode     int    `json:"episode"`
		Number      int    `json:"number"`
		Overview    string `json:"overview"`
		Description string `json:"description"`
		Thumbnail   string `json:"thumbnail"`
		Released    string `json:"released"`
	} `json:"videos"`
}

var reYear4 = regexp.MustCompile(`(19|20)\d{2}`)

// trailerIDs are the title's YouTube trailers, proper trailers first.
func (m cmMeta) trailerIDs() []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, t := range m.Trailers {
		if t.Type == "" || strings.EqualFold(t.Type, "Trailer") {
			add(t.Source)
		}
	}
	for _, t := range m.Trailers {
		add(t.Source) // teasers, clips
	}
	for _, t := range m.TrailerStreams {
		add(t.YtID)
	}
	return ids
}

func (m cmMeta) item() dto.MetaItem {
	id := m.IMDbID
	if id == "" {
		id = m.ID
	}
	it := dto.MetaItem{
		IMDbID: id, Type: m.Type, Name: m.Name, Poster: m.Poster, Background: m.Background,
		Logo: m.Logo, Description: m.Description, Genres: m.Genres,
	}
	if ids := m.trailerIDs(); len(ids) > 0 {
		it.Trailer = ids[0]
	}
	if len(it.Genres) == 0 {
		it.Genres = m.Genre
	}
	if it.Genres == nil {
		it.Genres = []string{}
	}
	ys := m.ReleaseInfo
	if ys == "" {
		if s, ok := m.Year.(string); ok {
			ys = s
		} else if f, ok := m.Year.(float64); ok {
			ys = strconv.Itoa(int(f))
		}
	}
	if y := reYear4.FindString(ys); y != "" {
		n, _ := strconv.Atoi(y)
		it.Year = &n
	}
	if r, err := strconv.ParseFloat(m.IMDbRating, 64); err == nil {
		it.Rating = &r
	}
	return it
}

func (s *Service) cmCatalog(ctx context.Context, typ, extra string) ([]dto.MetaItem, error) {
	path := "/catalog/" + typ + "/top"
	if extra != "" {
		path += "/" + extra
	}
	path += ".json"
	var resp struct {
		Metas []cmMeta `json:"metas"`
	}
	if err := s.getJSON(ctx, s.CinemetaBase+path, nil, &resp); err != nil {
		return nil, err
	}
	items := make([]dto.MetaItem, 0, len(resp.Metas))
	for _, m := range resp.Metas {
		it := m.item()
		if it.IMDbID == "" || it.Name == "" {
			continue
		}
		if it.Type == "" {
			it.Type = typ
		}
		items = append(items, it)
	}
	return items, nil
}

// Catalog returns Cinemeta "top" items for a type, optionally for a genre.
func (s *Service) Catalog(ctx context.Context, typ, genre string) ([]dto.MetaItem, error) {
	extra := ""
	if genre != "" {
		extra = "genre=" + url.PathEscape(genre)
	}
	return cached(ctx, s, "cinemeta:catalog:v2:"+typ+":"+genre, TTLCatalog, func(c context.Context) ([]dto.MetaItem, error) {
		return s.cmCatalog(c, typ, extra)
	})
}

// SearchTitles searches Cinemeta (cached 1h).
func (s *Service) SearchTitles(ctx context.Context, typ, q string) ([]dto.MetaItem, error) {
	q = strings.TrimSpace(q)
	return cached(ctx, s, "cinemeta:search:"+typ+":"+strings.ToLower(q), TTLSearch, func(c context.Context) ([]dto.MetaItem, error) {
		return s.cmCatalog(c, typ, "search="+url.PathEscape(q))
	})
}

// Suggest returns up to limit titles (movies and series unless typ narrows it)
// for what is being typed: Cinemeta's matches, those whose name is what was
// typed or starts with it first.
func (s *Service) Suggest(ctx context.Context, q, typ string, limit int) ([]dto.MetaItem, error) {
	q = strings.TrimSpace(q)
	types := []string{"movie", "series"}
	if typ == "movie" || typ == "series" {
		types = []string{typ}
	}
	res := make([][]dto.MetaItem, len(types))
	errs := make([]error, len(types))
	var wg sync.WaitGroup
	for i, t := range types {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i], errs[i] = s.SearchTitles(ctx, t, q)
		}()
	}
	wg.Wait()
	// Interleave the lists (each is in Cinemeta's own order), then rank.
	var all []dto.MetaItem
	seen := map[string]bool{}
	for i := 0; ; i++ {
		more := false
		for _, l := range res {
			if i < len(l) {
				more = true
				if !seen[l[i].IMDbID] {
					seen[l[i].IMDbID] = true
					all = append(all, l[i])
				}
			}
		}
		if !more {
			break
		}
	}
	if len(all) == 0 {
		for _, err := range errs {
			if err != nil {
				return nil, err
			}
		}
	}
	lq := strings.ToLower(q)
	rank := func(it dto.MetaItem) int {
		n := strings.ToLower(it.Name)
		switch {
		case n == lq:
			return 0
		case strings.HasPrefix(n, lq):
			return 1
		case strings.Contains(n, lq):
			return 2
		}
		return 3
	}
	sort.SliceStable(all, func(i, j int) bool { return rank(all[i]) < rank(all[j]) })
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// Detail returns full metadata for one title (cached 7d) with optional TMDB enrichment.
func (s *Service) Detail(ctx context.Context, typ, imdb string) (dto.MetaDetail, error) {
	key := "cinemeta:meta:v2:" + typ + ":" + imdb
	if s.missed(key) {
		// Not found a moment ago (a wrong-type lookup, say): not asked again,
		// but a copy saved earlier still serves.
		if row, ok, _ := s.cache.Get(key); ok {
			var d dto.MetaDetail
			if json.Unmarshal(row.Payload, &d) == nil {
				s.enrichItem(ctx, &d.MetaItem)
				return d, nil
			}
		}
		return dto.MetaDetail{}, errNotFound
	}
	d, err := cached(ctx, s, key, TTLMeta, func(c context.Context) (dto.MetaDetail, error) {
		var resp struct {
			Meta cmMeta `json:"meta"`
		}
		if err := s.getJSON(c, s.CinemetaBase+"/meta/"+typ+"/"+imdb+".json", nil, &resp); err != nil {
			var se *statusError
			if errors.As(err, &se) && se.status == http.StatusNotFound {
				err = errNotFound
			}
			return dto.MetaDetail{}, err
		}
		m := resp.Meta
		if m.Name == "" {
			return dto.MetaDetail{}, errNotFound
		}
		it := m.item()
		if it.IMDbID == "" {
			it.IMDbID = imdb
		}
		if it.Type == "" {
			it.Type = typ
		}
		d := dto.MetaDetail{MetaItem: it, Runtime: m.Runtime, Cast: nz(m.Cast), Director: nz(m.Director),
			Trailers: []dto.Trailer{}, Seasons: []dto.Season{}}
		for _, id := range m.trailerIDs() {
			d.Trailers = append(d.Trailers, dto.Trailer{YoutubeID: id})
		}
		bySeason := map[int]*dto.Season{}
		for _, v := range m.Videos {
			if v.Season <= 0 {
				continue
			}
			ep := v.Episode
			if ep == 0 {
				ep = v.Number
			}
			name := v.Name
			if name == "" {
				name = v.Title
			}
			ov := v.Overview
			if ov == "" {
				ov = v.Description
			}
			se := bySeason[v.Season]
			if se == nil {
				se = &dto.Season{Number: v.Season, Episodes: []dto.Episode{}}
				bySeason[v.Season] = se
			}
			se.Episodes = append(se.Episodes, dto.Episode{Episode: ep, Name: name, Overview: ov, Thumbnail: v.Thumbnail, Released: v.Released})
		}
		for n := 0; n < 200; n++ {
			if se := bySeason[n]; se != nil {
				d.Seasons = append(d.Seasons, *se)
			}
		}
		return d, nil
	})
	if err != nil {
		if IsNotFound(err) {
			s.miss(key)
		}
		return d, err
	}
	s.enrichItem(ctx, &d.MetaItem)
	return d, nil
}

func nz(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
