// Package prowlarr is a small typed client for the Prowlarr v1 API.
package prowlarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/torrflix/torrflix/internal/netbind"
)

// Client talks to one Prowlarr instance. Its HTTP client is never bound to the
// torrent interface: Prowlarr is trusted local infrastructure.
type Client struct {
	base   string
	apiKey string
	hc     *http.Client // follows redirects
	nrc    *http.Client // does not follow redirects (download URLs)
	ua     string
}

// New builds a client. baseURL like "http://localhost:9696" (an /api suffix or trailing slash is tolerated).
func New(baseURL, apiKey, userAgent string) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	baseURL = strings.TrimSuffix(baseURL, "/api")
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("Prowlarr URL must look like http://host:9696")
	}
	return &Client{
		base: baseURL, apiKey: apiKey, ua: userAgent,
		// Searches are bounded by their context (one indexer may take over a minute).
		hc: &http.Client{Timeout: 2 * time.Minute, Transport: netbind.PlainTransport()},
		nrc: &http.Client{Timeout: 35 * time.Second, Transport: netbind.PlainTransport(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// Status is /api/v1/system/status.
type Status struct {
	AppName string `json:"appName"`
	Version string `json:"version"`
}

// Category is a Newznab category.
type Category struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Indexer is /api/v1/indexer (subset).
type Indexer struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Protocol       string `json:"protocol"`
	Privacy        string `json:"privacy"`
	Enable         bool   `json:"enable"`
	SupportsSearch bool   `json:"supportsSearch"`
	Capabilities   struct {
		Categories []Category `json:"categories"`
	} `json:"capabilities"`
}

// Result is one /api/v1/search item.
type Result struct {
	GUID        string     `json:"guid"`
	IndexerID   int        `json:"indexerId"`
	Indexer     string     `json:"indexer"`
	Title       string     `json:"title"`
	Size        int64      `json:"size"`
	PublishDate time.Time  `json:"publishDate"`
	DownloadURL string     `json:"downloadUrl"`
	InfoURL     string     `json:"infoUrl"`
	MagnetURL   string     `json:"magnetUrl"`
	InfoHash    string     `json:"infoHash"`
	Seeders     *int       `json:"seeders"`
	Leechers    *int       `json:"leechers"`
	Protocol    string     `json:"protocol"`
	Categories  []Category `json:"categories"`
	IMDbID      int        `json:"imdbId"`
	PosterURL   string     `json:"posterUrl"`
}

// SearchParams for /api/v1/search.
type SearchParams struct {
	Query      string
	Type       string // search | movie | tvsearch
	IndexerIDs []int
	Categories []int
	Limit      int
	Offset     int
}

// HTTPError is a non-2xx answer.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	switch e.Status {
	case 401, 403:
		return "Prowlarr rejected the API key (HTTP " + strconv.Itoa(e.Status) + ")"
	case 404:
		return "Prowlarr API not found at this URL (HTTP 404); check the URL and any base path"
	}
	b := strings.TrimSpace(e.Body)
	if len(b) > 200 {
		b = b[:200]
	}
	return fmt.Sprintf("Prowlarr returned HTTP %d %s", e.Status, b)
}

func (c *Client) do(ctx context.Context, path string, q url.Values, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.ua)
	resp, err := c.hc.Do(req)
	if err != nil {
		return friendly(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return &HTTPError{resp.StatusCode, string(body)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errors.New("the server at this URL did not return Prowlarr JSON (is it a Prowlarr instance?)")
	}
	return nil
}

func friendly(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("cannot reach Prowlarr: %w", ue.Err)
	}
	return err
}

// Status tests the connection.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, "/api/v1/system/status", nil, &s)
	if err == nil && s.Version == "" && s.AppName == "" {
		err = errors.New("unexpected answer: not a Prowlarr instance")
	}
	return s, err
}

// Indexers lists configured indexers.
func (c *Client) Indexers(ctx context.Context) ([]Indexer, error) {
	var l []Indexer
	err := c.do(ctx, "/api/v1/indexer", nil, &l)
	return l, err
}

// Search queries Prowlarr. Parameters use repeated keys (indexerIds=1&indexerIds=2).
func (c *Client) Search(ctx context.Context, p SearchParams) ([]Result, error) {
	q := url.Values{}
	q.Set("query", p.Query)
	if p.Type == "" {
		p.Type = "search"
	}
	q.Set("type", p.Type)
	for _, id := range p.IndexerIDs {
		q.Add("indexerIds", strconv.Itoa(id))
	}
	for _, id := range p.Categories {
		q.Add("categories", strconv.Itoa(id))
	}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}
	var l []Result
	err := c.do(ctx, "/api/v1/search", q, &l)
	return l, err
}

// Resolved is a magnet URI plus its info hash.
type Resolved struct {
	Magnet   string
	InfoHash string
}

// ResolveRelease turns a search result into a magnet: magnetUrl/infoHash first, then
// the download URL (redirects NOT followed: a 30x to magnet: is used; a torrent body is parsed).
func (c *Client) ResolveRelease(ctx context.Context, r Result) (Resolved, error) {
	if strings.HasPrefix(r.MagnetURL, "magnet:") {
		m, err := metainfo.ParseMagnetUri(r.MagnetURL)
		if err == nil {
			return Resolved{Magnet: r.MagnetURL, InfoHash: m.InfoHash.HexString()}, nil
		}
	}
	if len(r.InfoHash) == 40 {
		m := metainfo.Magnet{DisplayName: r.Title}
		if err := m.InfoHash.FromHexString(strings.ToLower(r.InfoHash)); err == nil {
			return Resolved{Magnet: m.String(), InfoHash: strings.ToLower(r.InfoHash)}, nil
		}
	}
	if r.DownloadURL == "" {
		return Resolved{}, errors.New("release has no magnet or download link")
	}
	return c.ResolveDownloadURL(ctx, r.DownloadURL)
}

// ResolveDownloadURL fetches a Prowlarr download URL without following redirects.
func (c *Client) ResolveDownloadURL(ctx context.Context, dl string) (Resolved, error) {
	for hops := 0; hops < 5; hops++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dl, nil)
		if err != nil {
			return Resolved{}, err
		}
		req.Header.Set("X-Api-Key", c.apiKey)
		req.Header.Set("User-Agent", c.ua)
		resp, err := c.nrc.Do(req)
		if err != nil {
			return Resolved{}, friendly(err)
		}
		if resp.StatusCode/100 == 3 {
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
				m, err := metainfo.ParseMagnetUri(loc)
				if err != nil {
					return Resolved{}, fmt.Errorf("indexer returned an invalid magnet: %w", err)
				}
				return Resolved{Magnet: loc, InfoHash: m.InfoHash.HexString()}, nil
			}
			next, err := req.URL.Parse(loc)
			if err != nil || loc == "" {
				return Resolved{}, errors.New("bad redirect from indexer")
			}
			dl = next.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			return Resolved{}, &HTTPError{resp.StatusCode, string(b)}
		}
		mi, err := metainfo.Load(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return Resolved{}, errors.New("indexer did not return a valid .torrent file")
		}
		info, err := mi.UnmarshalInfo()
		if err != nil {
			return Resolved{}, errors.New("invalid torrent info")
		}
		ih := mi.HashInfoBytes()
		return Resolved{Magnet: mi.Magnet(&ih, &info).String(), InfoHash: ih.HexString()}, nil
	}
	return Resolved{}, errors.New("too many redirects from indexer")
}
