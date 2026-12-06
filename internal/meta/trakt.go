package meta

import (
	"context"
	"strconv"
	"sync"

	"github.com/torrflix/torrflix/internal/dto"
)

func intToStr(i int) string { return strconv.Itoa(i) }

type traktIDs struct {
	IMDb string `json:"imdb"`
}
type traktMedia struct {
	Title string   `json:"title"`
	Year  int      `json:"year"`
	IDs   traktIDs `json:"ids"`
}

// TraktRow returns Trakt-ordered titles mapped onto Cinemeta items.
// list is "trending" or "popular"; typ is "movie" or "series".
func (s *Service) TraktRow(ctx context.Context, clientID, typ, list string) ([]dto.MetaItem, error) {
	kind := "movies"
	if typ == "series" {
		kind = "shows"
	}
	ids, err := cached(ctx, s, "trakt:"+list+":"+kind, TTLCatalog, func(c context.Context) ([]string, error) {
		hdr := map[string]string{"trakt-api-version": "2", "trakt-api-key": clientID, "Content-Type": "application/json"}
		var raw []map[string]any
		if err := s.getJSON(c, s.TraktBase+"/"+kind+"/"+list+"?limit=20", hdr, &raw); err != nil {
			return nil, err
		}
		out := []string{}
		for _, r := range raw {
			m := r
			if inner, ok := r[map[string]string{"movies": "movie", "shows": "show"}[kind]].(map[string]any); ok {
				m = inner
			}
			if idm, ok := m["ids"].(map[string]any); ok {
				if imdb, _ := idm["imdb"].(string); imdb != "" {
					out = append(out, imdb)
				}
			}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	items := make([]dto.MetaItem, len(ids))
	ok := make([]bool, len(ids))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d, err := s.Detail(ctx, typ, id)
			if err == nil {
				items[i], ok[i] = d.MetaItem, true
			}
		}()
	}
	wg.Wait()
	out := make([]dto.MetaItem, 0, len(ids))
	for i := range items {
		if ok[i] {
			out = append(out, items[i])
		}
	}
	return out, nil
}
