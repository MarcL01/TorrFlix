package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/search"
	"github.com/torrflix/torrflix/internal/settings"
)

func (s *Server) prowlarrState(ctx context.Context) (ProwlarrSettings, error) {
	p, err := s.Settings.Prowlarr(ctx)
	if err != nil {
		return ProwlarrSettings{}, err
	}
	out := ProwlarrSettings{URL: p.URL, APIKeySet: p.APIKey != "", APIKeyLength: len(p.APIKey)}
	if p.URL != "" {
		s.Search.Refresh(ctx)
		st := s.Search.Status()
		out.Connected, out.Version, out.LastError = st.Connected, st.Version, st.LastError
	}
	return out, nil
}

func (s *Server) getProwlarr(ctx context.Context, in *Empty) (*out[ProwlarrSettings], error) {
	st, err := s.prowlarrState(ctx)
	if err != nil {
		return nil, err
	}
	return &out[ProwlarrSettings]{st}, nil
}

func (s *Server) putProwlarr(ctx context.Context, in *bodyIn[ProwlarrInput]) (*out[ProwlarrSettingsSaved], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Body.URL) == "" {
		return nil, badRequest("url is required")
	}
	ix, err := s.Search.Save(ctx, in.Body.URL, in.Body.APIKey)
	if err != nil {
		return nil, problem(http.StatusBadRequest, "prowlarr-connection-failed", err.Error())
	}
	p, _ := s.Settings.Prowlarr(ctx)
	st := s.Search.Status()
	return &out[ProwlarrSettingsSaved]{ProwlarrSettingsSaved{
		ProwlarrSettings: ProwlarrSettings{URL: p.URL, APIKeySet: p.APIKey != "", APIKeyLength: len(p.APIKey), Connected: st.Connected, Version: st.Version, LastError: st.LastError},
		Indexers:         nonNil(ix)}}, nil
}

func (s *Server) testProwlarr(ctx context.Context, in *bodyIn[ProwlarrInput]) (*out[ProwlarrTestResult], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	return &out[ProwlarrTestResult]{s.Search.Test(ctx, in.Body.URL, in.Body.APIKey)}, nil
}

func (s *Server) getMetadata(ctx context.Context, in *Empty) (*out[MetadataSettings], error) {
	m, err := s.Settings.Metadata(ctx)
	if err != nil {
		return nil, err
	}
	return &out[MetadataSettings]{metadataState(m)}, nil
}

func (s *Server) putMetadata(ctx context.Context, in *bodyIn[MetadataSettingsInput]) (*out[MetadataSettings], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	m, err := s.Settings.Metadata(ctx)
	if err != nil {
		return nil, err
	}
	if in.Body.TMDBKey != nil {
		m.TMDBKey = strings.TrimSpace(*in.Body.TMDBKey)
	}
	if in.Body.TraktClientID != nil {
		m.TraktClientID = strings.TrimSpace(*in.Body.TraktClientID)
	}
	if err := s.Settings.SetMetadata(ctx, settings.MetadataSettings{TMDBKey: m.TMDBKey, TraktClientID: m.TraktClientID}); err != nil {
		return nil, err
	}
	return &out[MetadataSettings]{metadataState(m)}, nil
}

func metadataState(m settings.MetadataSettings) MetadataSettings {
	return MetadataSettings{
		TMDBKeySet: m.TMDBKey != "", TMDBKeyLength: len(m.TMDBKey),
		TraktClientIDSet: m.TraktClientID != "", TraktClientIDLength: len(m.TraktClientID),
	}
}

func nonNil[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func (s *Server) listIndexers(ctx context.Context, in *Empty) (*out[[]Indexer], error) {
	l, err := s.Search.Indexers(ctx)
	if err != nil {
		return nil, err
	}
	return &out[[]Indexer]{nonNil(l)}, nil
}

func (s *Server) syncIndexers(ctx context.Context, in *Empty) (*out[[]Indexer], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	l, err := s.Search.Sync(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[[]Indexer]{nonNil(l)}, nil
}

func (s *Server) putSelection(ctx context.Context, in *bodyIn[IndexerSelection]) (*out[[]Indexer], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	l, err := s.Search.SetExcluded(ctx, nonNil(in.Body.ExcludedIDs))
	if err != nil {
		return nil, err
	}
	return &out[[]Indexer]{nonNil(l)}, nil
}

func (s *Server) search(ctx context.Context, in *searchIn) (*out[SearchResult], error) {
	if !s.Search.Configured(ctx) {
		return nil, mapErr(search.ErrNotConfigured)
	}
	res, err := s.Search.Search(ctx, search.SearchRequest{Query: strings.TrimSpace(in.Q), Type: in.Type, IndexerIDs: in.IndexerIDs, Source: search.Source(in.Source)})
	if err != nil {
		return nil, mapErr(err)
	}
	proxySearch(&res)
	return &out[SearchResult]{res}, nil
}

func (s *Server) metaReleases(ctx context.Context, in *releasesIn) (*out[SearchResult], error) {
	if !s.Search.Configured(ctx) {
		return nil, mapErr(search.ErrNotConfigured)
	}
	res, err := s.Search.TitleReleases(ctx, in.Type, in.IMDbID, in.Season, in.Episode, search.Source(in.Source))
	if err != nil {
		return nil, mapErr(err)
	}
	proxySearch(&res)
	return &out[SearchResult]{res}, nil
}

func proxySearch(r *dto.SearchResult) {
	for i := range r.Titles {
		t := &r.Titles[i]
		t.Poster, t.Background, t.Logo = dto.ProxyImg(t.Poster), dto.ProxyImg(t.Background), dto.ProxyImg(t.Logo)
		if t.Genres == nil {
			t.Genres = []string{}
		}
		if t.Releases == nil {
			t.Releases = []dto.Release{}
		}
	}
	if r.Unmatched == nil {
		r.Unmatched = []dto.Release{}
	}
}

var _ = time.Now
