// Package search ties Prowlarr, indexer selection, release parsing/grouping and the
// torrent-state join together.
package search

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/events"
	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/netbind"
	"github.com/torrflix/torrflix/internal/prowlarr"
	"github.com/torrflix/torrflix/internal/release"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
)

// ErrNotConfigured means no Prowlarr connection has been saved yet.
var ErrNotConfigured = errors.New("Prowlarr is not configured")

// ErrReleaseExpired means a release guid is no longer in the recent-results cache.
var ErrReleaseExpired = errors.New("release is no longer cached; search again")

// Status is the last known Prowlarr connection state.
type Status struct {
	Connected bool
	Version   string
	LastError string
}

// Service is the search orchestrator.
type Service struct {
	DB       *store.DB
	Settings *settings.Store
	Meta     *meta.Service
	Bus      *events.Broker
	UA       string
	// Cache saves Prowlarr's answers (nil: every search asks Prowlarr).
	Cache *ResultCache

	mu     sync.Mutex
	status Status
	recent map[string]recentEntry
}

type recentEntry struct {
	r  prowlarr.Result
	at time.Time
}

func New(db *store.DB, st *settings.Store, m *meta.Service, bus *events.Broker, version string) *Service {
	return &Service{DB: db, Settings: st, Meta: m, Bus: bus, UA: "TorrFlix/" + version, recent: map[string]recentEntry{}}
}

func (s *Service) setStatus(connected bool, version string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Connected = connected
	if version != "" {
		s.status.Version = version
	}
	s.status.LastError = ""
	if err != nil {
		s.status.LastError = err.Error()
	}
}

// Status returns the cached connection state.
func (s *Service) Status() Status { s.mu.Lock(); defer s.mu.Unlock(); return s.status }

func (s *Service) client(ctx context.Context) (*prowlarr.Client, error) {
	p, err := s.Settings.Prowlarr(ctx)
	if err != nil {
		return nil, err
	}
	if p.URL == "" {
		return nil, ErrNotConfigured
	}
	return prowlarr.New(p.URL, p.APIKey, s.UA)
}

// Configured reports whether a Prowlarr URL is saved.
func (s *Service) Configured(ctx context.Context) bool {
	p, err := s.Settings.Prowlarr(ctx)
	return err == nil && p.URL != ""
}

// Test checks a connection without saving it.
func (s *Service) Test(ctx context.Context, url, apiKey string) dto.ProwlarrTestResult {
	if apiKey == "" {
		if p, err := s.Settings.Prowlarr(ctx); err == nil {
			apiKey = p.APIKey
		}
	}
	c, err := prowlarr.New(url, apiKey, s.UA)
	if err != nil {
		return dto.ProwlarrTestResult{Error: err.Error()}
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	st, err := c.Status(tctx)
	if err != nil {
		return dto.ProwlarrTestResult{Error: err.Error()}
	}
	res := dto.ProwlarrTestResult{OK: true, Version: st.Version, AppName: st.AppName}
	if ix, err := c.Indexers(tctx); err == nil {
		n := 0
		for _, i := range ix {
			if searchable(i.Protocol, i.Enable, i.SupportsSearch) {
				n++
			}
		}
		res.IndexerCount = &n
	}
	return res
}

// Save validates the connection, stores it and syncs indexers.
func (s *Service) Save(ctx context.Context, url, apiKey string) ([]dto.Indexer, error) {
	if apiKey == "" {
		if p, err := s.Settings.Prowlarr(ctx); err == nil {
			apiKey = p.APIKey
		}
	}
	c, err := prowlarr.New(url, apiKey, s.UA)
	if err != nil {
		return nil, err
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	st, err := c.Status(tctx)
	if err != nil {
		s.setStatus(false, "", err)
		return nil, err
	}
	if err := s.Settings.SetProwlarr(ctx, settings.ProwlarrSettings{URL: strings.TrimRight(url, "/"), APIKey: apiKey}); err != nil {
		return nil, err
	}
	s.setStatus(true, st.Version, nil)
	return s.Sync(ctx)
}

// Refresh probes the saved connection (used by GET settings).
func (s *Service) Refresh(ctx context.Context) {
	c, err := s.client(ctx)
	if err != nil {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	st, err := c.Status(tctx)
	s.setStatus(err == nil, st.Version, err)
}

func searchable(protocol string, enabled, supports bool) bool {
	return strings.EqualFold(protocol, "torrent") && enabled && supports
}

func toIndexer(r *store.Indexer) dto.Indexer {
	return dto.Indexer{ID: r.ProwlarrID, ProwlarrID: r.ProwlarrID, Name: r.Name, Protocol: r.Protocol, Privacy: r.Privacy,
		EnabledInProwlarr: r.EnabledInProwlarr, SupportsSearch: r.SupportsSearch,
		Searchable: searchable(r.Protocol, r.EnabledInProwlarr, r.SupportsSearch), Excluded: r.IsExcluded}
}

// Indexers lists synced indexers.
func (s *Service) Indexers(ctx context.Context) ([]dto.Indexer, error) {
	rows, err := s.DB.Indexers.All()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	out := make([]dto.Indexer, 0, len(rows))
	for _, r := range rows {
		out = append(out, toIndexer(r))
	}
	return out, nil
}

// Sync imports Prowlarr's indexers, keeping the user's exclusions; new ones are included.
func (s *Service) Sync(ctx context.Context) ([]dto.Indexer, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := c.Indexers(tctx)
	if err != nil {
		s.setStatus(false, "", err)
		return nil, err
	}
	s.setStatus(true, "", nil)
	sel, _ := s.Settings.IndexerSelection(ctx)
	excluded := map[int]bool{}
	for _, id := range sel.Excluded {
		excluded[id] = true
	}
	seen := map[int]bool{}
	for _, i := range list {
		seen[i.ID] = true
		cats := make([]int, 0, len(i.Capabilities.Categories))
		for _, c := range i.Capabilities.Categories {
			cats = append(cats, c.ID)
		}
		pid := i.ID
		row, err := s.DB.Indexers.First(func(r *store.Indexer) bool { return r.ProwlarrID == pid })
		if store.IsNotFound(err) {
			row, err = &store.Indexer{ProwlarrID: i.ID, IsExcluded: excluded[i.ID]}, nil
		}
		if err == nil {
			row.Name, row.Protocol, row.Privacy = i.Name, i.Protocol, i.Privacy
			row.EnabledInProwlarr, row.SupportsSearch, row.Categories = i.Enable, i.SupportsSearch, cats
			row.LastSyncedAt = time.Now()
			err = s.DB.Indexers.Put(row)
		}
		if err != nil {
			return nil, err
		}
	}
	_, _ = s.DB.Indexers.DeleteWhere(func(r *store.Indexer) bool { return !seen[r.ProwlarrID] })
	if s.Bus != nil {
		s.Bus.Publish("indexers.synced", dto.IndexersSyncedEvent{Count: len(list)})
	}
	return s.Indexers(ctx)
}

// SetExcluded stores the exclusion selection (Prowlarr indexer ids).
func (s *Service) SetExcluded(ctx context.Context, ids []int) ([]dto.Indexer, error) {
	set := map[int]bool{}
	for _, id := range ids {
		set[id] = true
	}
	if err := s.Settings.SetIndexerSelection(ctx, settings.IndexerSelection{Excluded: ids}); err != nil {
		return nil, err
	}
	rows, err := s.DB.Indexers.All()
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.IsExcluded != set[r.ProwlarrID] {
			r.IsExcluded = set[r.ProwlarrID]
			if err := s.DB.Indexers.Put(r); err != nil {
				return nil, err
			}
		}
	}
	return s.Indexers(ctx)
}

// searchableIDs returns the Prowlarr ids to query: an explicit subset, or all searchable minus excluded.
func (s *Service) searchableIDs(ctx context.Context, explicit []int) ([]int, error) {
	rows, err := s.DB.Indexers.All()
	if err != nil {
		return nil, err
	}
	want := map[int]bool{}
	for _, id := range explicit {
		want[id] = true
	}
	var ids []int
	for _, r := range rows {
		if !searchable(r.Protocol, r.EnabledInProwlarr, r.SupportsSearch) {
			continue
		}
		if len(explicit) > 0 {
			if want[r.ProwlarrID] {
				ids = append(ids, r.ProwlarrID)
			}
		} else if !r.IsExcluded {
			ids = append(ids, r.ProwlarrID)
		}
	}
	sort.Ints(ids)
	return ids, nil
}

// SearchRequest is a text search.
type SearchRequest struct {
	Query      string
	Type       string // all | movie | series
	IndexerIDs []int
	Source     Source
}

// asked says when Prowlarr gave the results a search returns, and whether
// they came from the saved ones. At is zero when nothing was asked (a
// SourceCache search with nothing saved).
type asked struct {
	At     time.Time
	Cached bool
	// Errors lists the indexers that gave nothing this time (and why).
	Errors []dto.IndexerError
}

func (a asked) apply(res *dto.SearchResult) {
	if len(a.Errors) > 0 {
		res.IndexerErrors = a.Errors
	}
	if !a.At.IsZero() {
		at := a.At
		res.SearchedAt = &at
	}
	res.Cached = a.Cached
}

// rawSearch runs the Prowlarr query (or reads its saved answer, as src
// allows) and returns parsed, deduplicated candidates.
func (s *Service) rawSearch(ctx context.Context, query, kind string, explicit []int, src Source) ([]meta.Candidate, asked, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, asked{}, err
	}
	ids, err := s.searchableIDs(ctx, explicit)
	if err != nil {
		return nil, asked{}, err
	}
	if len(ids) == 0 {
		return nil, asked{At: time.Now()}, nil
	}
	key := cacheKey(query, kind, ids)
	if s.Cache != nil && src != SourceRefresh {
		if saved, ok := s.Cache.get(key); ok {
			return s.candidates(saved.Results), asked{At: saved.At, Cached: true}, nil
		}
	}
	if src == SourceCache {
		return nil, asked{}, nil
	}
	p := prowlarr.SearchParams{Query: query, Limit: 100}
	switch kind {
	case "movie":
		p.Type, p.Categories = "movie", []int{2000}
	case "series":
		p.Type, p.Categories = "tvsearch", []int{5000}
	default:
		p.Type, p.Categories = "search", []int{2000, 5000}
	}
	ask := func(ctx context.Context, id int) ([]prowlarr.Result, error) {
		q := p
		q.IndexerIDs = []int{id}
		return c.Search(ctx, q)
	}
	f := askEach(ctx, ids, ask, func(all []prowlarr.Result, ok bool) {
		// The stragglers are in: save the whole answer for the next time.
		if ok && s.Cache != nil {
			s.Cache.put(key, all)
		}
	})
	if !f.OK {
		if len(f.Pending) > 0 {
			// The page went away first; the search goes on and is saved.
			return nil, asked{}, ctx.Err()
		}
		err := allFailed(ids, f.Failed)
		if reachable(err) {
			s.setStatus(true, "", nil)
		} else {
			s.setStatus(false, "", err)
		}
		return nil, asked{}, err
	}
	s.setStatus(true, "", nil)
	at := time.Now()
	if s.Cache != nil {
		at = s.Cache.put(key, f.Results)
	}
	names := s.indexerNames()
	got := asked{At: at}
	for _, id := range ids {
		if err, ok := f.Failed[id]; ok {
			got.Errors = append(got.Errors, dto.IndexerError{Indexer: names[id], Error: indexerProblem(err)})
		}
	}
	for _, id := range f.Pending {
		got.Errors = append(got.Errors, dto.IndexerError{Indexer: names[id], Error: "still searching; its results will be here next time"})
	}
	return s.candidates(f.Results), got, nil
}

// allFailed is the error of a search no indexer answered: Prowlarr's own
// (down, wrong key) when that is what they all got, else what happened.
func allFailed(ids []int, failed map[int]error) error {
	var first error
	timeouts := 0
	for _, id := range ids {
		err := failed[id]
		if first == nil {
			first = err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			timeouts++
		}
	}
	if timeouts == len(ids) {
		return fmt.Errorf("no indexer answered within %s", indexerTimeout)
	}
	return first
}

// reachable reports whether err still means Prowlarr itself answered (slow or
// failing indexers), so the connection is not shown as lost.
func reachable(err error) bool {
	var he *prowlarr.HTTPError
	if errors.As(err, &he) {
		return he.Status != 401 && he.Status != 403 && he.Status != 404
	}
	return strings.HasPrefix(err.Error(), "no indexer answered")
}

// indexerNames maps Prowlarr indexer ids to their names.
func (s *Service) indexerNames() map[int]string {
	names := map[int]string{}
	rows, _ := s.DB.Indexers.All()
	for _, r := range rows {
		names[r.ProwlarrID] = r.Name
	}
	return names
}

func (s *Service) candidates(res []prowlarr.Result) []meta.Candidate {
	seen := map[string]int{}
	var out []meta.Candidate
	s.mu.Lock()
	if len(s.recent) > 5000 {
		cut := time.Now().Add(-30 * time.Minute)
		for k, v := range s.recent {
			if v.at.Before(cut) {
				delete(s.recent, k)
			}
		}
	}
	s.mu.Unlock()
	for _, r := range res {
		if r.Protocol != "" && !strings.EqualFold(r.Protocol, "torrent") {
			continue
		}
		pi := release.Parse(r.Title)
		rel := dto.Release{GUID: r.GUID, IndexerID: r.IndexerID, Indexer: r.Indexer, Title: r.Title, Size: r.Size,
			Seeders: deref(r.Seeders), Leechers: deref(r.Leechers), InfoHash: strings.ToLower(r.InfoHash),
			HasMagnet: strings.HasPrefix(r.MagnetURL, "magnet:") || len(r.InfoHash) == 40,
			Quality:   dto.Quality{Resolution: pi.Resolution, Source: pi.Source, Codec: pi.Codec, HDR: pi.HDR, Audio: pi.Audio, LowQuality: pi.LowQuality},
			IsPack:    pi.IsPack, State: "none"}
		if !r.PublishDate.IsZero() {
			t := r.PublishDate
			rel.PublishDate = &t
		}
		if pi.Season > 0 {
			v := pi.Season
			rel.Season = &v
		}
		if pi.Episode > 0 {
			v := pi.Episode
			rel.Episode = &v
		}
		key := rel.InfoHash
		if key == "" {
			key = fmt.Sprintf("%s|%d", release.NormalizeTitle(r.Title), r.Size)
		}
		if i, ok := seen[key]; ok {
			if rel.Seeders > out[i].Release.Seeders {
				out[i] = meta.Candidate{Release: rel, Parsed: pi, IMDbID: imdbOf(r)}
			}
		} else {
			seen[key] = len(out)
			out = append(out, meta.Candidate{Release: rel, Parsed: pi, IMDbID: imdbOf(r)})
		}
		s.mu.Lock()
		s.recent[recentKey(r.IndexerID, r.GUID)] = recentEntry{r, time.Now()}
		s.mu.Unlock()
	}
	return out
}

func recentKey(indexer int, guid string) string { return fmt.Sprintf("%d|%s", indexer, guid) }

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func imdbOf(r prowlarr.Result) string {
	if r.IMDbID > 0 {
		return fmt.Sprintf("tt%07d", r.IMDbID)
	}
	return ""
}

// Search runs a grouped text search.
func (s *Service) Search(ctx context.Context, req SearchRequest) (dto.SearchResult, error) {
	start := time.Now()
	cands, got, err := s.rawSearch(ctx, req.Query, req.Type, req.IndexerIDs, req.Source)
	if err != nil {
		return dto.SearchResult{}, err
	}
	titles, unmatched := s.Meta.Group(ctx, cands, req.Type)
	if req.Type == "movie" || req.Type == "series" {
		kept := titles[:0]
		for _, t := range titles {
			if t.Type == req.Type {
				kept = append(kept, t)
			}
		}
		titles = kept
	}
	res := dto.SearchResult{Query: req.Query, Titles: titles, Unmatched: unmatched, IndexerErrors: []dto.IndexerError{}}
	if res.Titles == nil {
		res.Titles = []dto.TitleGroup{}
	}
	got.apply(&res)
	s.JoinState(ctx, &res)
	res.TookMs = time.Since(start).Milliseconds()
	return res, nil
}

// TitleReleases returns releases scoped to one title (and optionally season/episode).
func (s *Service) TitleReleases(ctx context.Context, typ, imdb string, season, episode int, src Source) (dto.SearchResult, error) {
	start := time.Now()
	d, err := s.Meta.Detail(ctx, typ, imdb)
	if err != nil {
		return dto.SearchResult{}, err
	}
	query := d.Name
	kind := "movie"
	if typ == "series" {
		kind = "series"
		switch {
		case season > 0 && episode > 0:
			query = fmt.Sprintf("%s S%02dE%02d", d.Name, season, episode)
		case season > 0:
			query = fmt.Sprintf("%s S%02d", d.Name, season)
		}
	} else if d.Year != nil {
		query = fmt.Sprintf("%s %d", d.Name, *d.Year)
	}
	cands, got, err := s.rawSearch(ctx, query, kind, nil, src)
	if err != nil {
		return dto.SearchResult{}, err
	}
	want := release.NormalizeTitle(d.Name)
	var kept []meta.Candidate
	for _, c := range cands {
		if c.IMDbID != "" && c.IMDbID != imdb {
			continue
		}
		if c.IMDbID == "" {
			got := release.NormalizeTitle(c.Parsed.Title)
			if got != want {
				continue
			}
			if typ == "movie" && d.Year != nil && c.Parsed.Year != 0 && abs(c.Parsed.Year-*d.Year) > 1 {
				continue
			}
		}
		if typ == "series" {
			p := c.Parsed
			switch {
			case season > 0 && episode > 0:
				if !((p.Season == season && p.Episode == episode) || (p.IsPack && (p.Season == season || p.Season == 0))) {
					continue
				}
			case season > 0:
				if p.Season != season {
					continue
				}
			}
		}
		c.IMDbID = imdb
		kept = append(kept, c)
	}
	titles, unmatched := s.Meta.Group(ctx, kept, kind)
	if len(titles) == 0 {
		titles = []dto.TitleGroup{}
	}
	for i := range titles {
		// Always present art/details from the resolved title.
		g := titles[i]
		g.Key, g.IMDbID, g.Type, g.Name, g.Year = imdb, imdb, typ, d.Name, d.Year
		g.Poster, g.Background, g.Logo, g.Rating = d.Poster, d.Background, d.Logo, d.Rating
		g.Genres, g.Description = d.Genres, d.Description
		titles[i] = g
	}
	res := dto.SearchResult{Query: query, Titles: titles, Unmatched: unmatched, IndexerErrors: []dto.IndexerError{}}
	got.apply(&res)
	s.JoinState(ctx, &res)
	res.TookMs = time.Since(start).Milliseconds()
	return res, nil
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// JoinState sets state/torrentId/progress on every release from the Torrent table by info hash.
func (s *Service) JoinState(ctx context.Context, res *dto.SearchResult) {
	hashes := map[string]bool{}
	visit := func(f func(r *dto.Release)) {
		for i := range res.Titles {
			for j := range res.Titles[i].Releases {
				f(&res.Titles[i].Releases[j])
			}
		}
		for i := range res.Unmatched {
			f(&res.Unmatched[i])
		}
	}
	visit(func(r *dto.Release) {
		if r.InfoHash != "" {
			hashes[r.InfoHash] = true
		}
	})
	if len(hashes) == 0 {
		return
	}
	rows, err := s.DB.Torrents.Filter(func(t *store.Torrent) bool {
		return hashes[t.InfoHash] && t.Status != store.StatusRemoved
	})
	if err != nil {
		return
	}
	byHash := map[string]*store.Torrent{}
	for _, r := range rows {
		byHash[r.InfoHash] = r
	}
	visit(func(r *dto.Release) {
		t := byHash[r.InfoHash]
		if t == nil {
			return
		}
		id := t.ID
		r.TorrentID = &id
		r.State = dto.ReleaseState(string(t.Status), string(t.Mode))
		p := 0.0
		if t.Size > 0 {
			p = float64(t.BytesCompleted) / float64(t.Size)
		}
		if t.Status == "completed" {
			p = 1
		}
		r.Progress = &p
	})
}

// Resolve finds the magnet for a release guid from the recent-results cache.
func (s *Service) Resolve(ctx context.Context, indexerID int, guid string) (prowlarr.Resolved, string, error) {
	s.mu.Lock()
	e, ok := s.recent[recentKey(indexerID, guid)]
	s.mu.Unlock()
	if !ok {
		return prowlarr.Resolved{}, "", ErrReleaseExpired
	}
	c, err := s.client(ctx)
	if err != nil {
		return prowlarr.Resolved{}, "", err
	}
	res, err := c.ResolveRelease(ctx, e.r)
	return res, e.r.Indexer, err
}

// Recent returns the cached result for metadata (title) lookups.
func (s *Service) Recent(indexerID int, guid string) (prowlarr.Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.recent[recentKey(indexerID, guid)]
	return e.r, ok
}

var _ = netbind.SystemResolver
