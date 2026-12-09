package meta

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
)

type tmdbArt struct {
	Poster     string `json:"poster"`
	Background string `json:"background"`
	Logo       string `json:"logo"`
}

const tmdbImg = "https://image.tmdb.org/t/p/"

// tmdbGet performs an authenticated TMDB request (v3 api_key or v4 bearer token).
func (s *Service) tmdbGet(ctx context.Context, key, path string, q url.Values, out any) error {
	if q == nil {
		q = url.Values{}
	}
	hdr := map[string]string{}
	if strings.HasPrefix(key, "eyJ") {
		hdr["Authorization"] = "Bearer " + key
	} else {
		q.Set("api_key", key)
	}
	return s.getJSON(ctx, s.TMDBBase+path+"?"+q.Encode(), hdr, out)
}

// TMDBArt returns richer art for an IMDb id when a TMDB key is configured.
func (s *Service) tmdbArt(ctx context.Context, key, typ, imdb string) (tmdbArt, error) {
	// The type is in the key: it picks between a movie and a show sharing the id.
	return cached(ctx, s, "tmdb:art:v2:"+typ+":"+imdb, TTLMeta, func(c context.Context) (tmdbArt, error) {
		var find struct {
			Movie []struct {
				ID           int    `json:"id"`
				PosterPath   string `json:"poster_path"`
				BackdropPath string `json:"backdrop_path"`
			} `json:"movie_results"`
			TV []struct {
				ID           int    `json:"id"`
				PosterPath   string `json:"poster_path"`
				BackdropPath string `json:"backdrop_path"`
			} `json:"tv_results"`
		}
		if err := s.tmdbGet(c, key, "/find/"+imdb, url.Values{"external_source": {"imdb_id"}}, &find); err != nil {
			return tmdbArt{}, err
		}
		var art tmdbArt
		kind, id := "movie", 0
		if typ == "series" && len(find.TV) > 0 || len(find.Movie) == 0 && len(find.TV) > 0 {
			kind, id = "tv", find.TV[0].ID
			art.Poster, art.Background = find.TV[0].PosterPath, find.TV[0].BackdropPath
		} else if len(find.Movie) > 0 {
			id = find.Movie[0].ID
			art.Poster, art.Background = find.Movie[0].PosterPath, find.Movie[0].BackdropPath
		}
		if id == 0 {
			return art, nil
		}
		var imgs struct {
			Logos []struct {
				FilePath string `json:"file_path"`
			} `json:"logos"`
		}
		if err := s.tmdbGet(c, key, "/"+kind+"/"+itoa(id)+"/images", url.Values{"include_image_language": {"en,null"}}, &imgs); err == nil && len(imgs.Logos) > 0 {
			art.Logo = imgs.Logos[0].FilePath
		}
		if art.Poster != "" {
			art.Poster = tmdbImg + "w780" + art.Poster
		}
		if art.Background != "" {
			art.Background = tmdbImg + "original" + art.Background
		}
		if art.Logo != "" {
			art.Logo = tmdbImg + "w500" + art.Logo
		}
		return art, nil
	})
}

// enrichItem upgrades art with TMDB when a key is configured; failures are silent.
func (s *Service) enrichItem(ctx context.Context, it *dto.MetaItem) {
	ms, err := s.settings.Metadata(ctx)
	if err != nil || ms.TMDBKey == "" || it.IMDbID == "" {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	a, err := s.tmdbArt(cctx, ms.TMDBKey, it.Type, it.IMDbID)
	if err != nil {
		return
	}
	if a.Background != "" {
		it.Background = a.Background
	}
	if a.Logo != "" {
		it.Logo = a.Logo
	}
	if a.Poster != "" {
		it.Poster = a.Poster
	}
}

// EnrichItems applies TMDB art to a short list (hero rows) in parallel.
func (s *Service) EnrichItems(ctx context.Context, items []dto.MetaItem) {
	done := make(chan struct{}, len(items))
	for i := range items {
		go func() { s.enrichItem(ctx, &items[i]); done <- struct{}{} }()
	}
	for range items {
		<-done
	}
}

func itoa(i int) string { return intToStr(i) }
