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
	origin string // scheme://host:port of base: the only place the API key is sent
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
		base: baseURL, origin: origin(u), apiKey: apiKey, ua: userAgent,
		// Searches are bounded by their context (one indexer may take over a minute).
		hc: &http.Client{Timeout: 2 * time.Minute, Transport: netbind.PlainTransport()},
		nrc: &http.Client{Timeout: 35 * time.Second, Transport: netbind.PlainTransport(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// origin is u's scheme, host and port (the default port made explicit), for
// telling whether a URL is on the Prowlarr server.
func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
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
		return kindError(ErrNotProwlarr, "the server at this URL did not return Prowlarr JSON (is it a Prowlarr instance?)")
	}
	return nil
}

// Errors meant for the user (their text says what to fix); match them with
// errors.Is. An *HTTPError is one too.
var (
	// ErrUnreachable: Prowlarr (or an indexer download link) could not be
	// reached; the wrapping error says why ("cannot reach Prowlarr: …").
	ErrUnreachable = errors.New("cannot reach Prowlarr")
	// ErrNotProwlarr: the URL answers, but not as Prowlarr.
	ErrNotProwlarr = errors.New("not a Prowlarr instance")
	// ErrBadDownload: an indexer's download link gave no usable magnet or
	// .torrent (or the release has none).
	ErrBadDownload = errors.New("the indexer gave no usable torrent")
)

// userError is an error with its own text that errors.Is matches as kind.
type userError struct {
	kind error
	msg  string
}

func (e *userError) Error() string { return e.msg }
func (e *userError) Unwrap() error { return e.kind }

// kindError is msg as an error of kind.
func kindError(kind error, msg string) error { return &userError{kind, msg} }

func friendly(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%w: %w", ErrUnreachable, ue.Err)
	}
	return err
}

// Status tests the connection.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, "/api/v1/system/status", nil, &s)
	if err == nil && s.Version == "" && s.AppName == "" {
		err = kindError(ErrNotProwlarr, "unexpected answer: not a Prowlarr instance")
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

// HashHex is the result's info hash as lowercase hex: its infoHash (hex or
// base32), else the one in its magnet link; "" when it has neither.
func (r Result) HashHex() string {
	if h := NormalizeInfoHash(r.InfoHash); h != "" {
		return h
	}
	if strings.HasPrefix(strings.ToLower(r.MagnetURL), "magnet:") {
		if m, err := metainfo.ParseMagnetUri(r.MagnetURL); err == nil {
			return m.InfoHash.HexString()
		}
	}
	return ""
}

// NormalizeInfoHash turns a v1 info hash in hex (any case) or base32 into
// lowercase hex; "" when s is neither.
func NormalizeInfoHash(s string) string {
	s = strings.TrimSpace(s)
	switch len(s) {
	case 40:
	case 32:
		s = strings.ToUpper(s) // base32's alphabet is upper case
	default:
		return ""
	}
	m, err := metainfo.ParseMagnetUri("magnet:?xt=urn:btih:" + s)
	if err != nil {
		return ""
	}
	return m.InfoHash.HexString()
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
	if h := NormalizeInfoHash(r.InfoHash); h != "" {
		m := metainfo.Magnet{DisplayName: r.Title}
		if err := m.InfoHash.FromHexString(h); err == nil {
			return Resolved{Magnet: m.String(), InfoHash: h}, nil
		}
	}
	if r.DownloadURL == "" {
		return Resolved{}, kindError(ErrBadDownload, "release has no magnet or download link")
	}
	return c.ResolveDownloadURL(ctx, r.DownloadURL)
}

// ResolveDownloadURL fetches a Prowlarr download URL without following redirects.
// The API key goes only to the Prowlarr server itself, never to an indexer
// it redirects to.
func (c *Client) ResolveDownloadURL(ctx context.Context, dl string) (Resolved, error) {
	for hops := 0; hops < 5; hops++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dl, nil)
		if err != nil {
			return Resolved{}, err
		}
		if origin(req.URL) == c.origin {
			req.Header.Set("X-Api-Key", c.apiKey)
		}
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
					return Resolved{}, kindError(ErrBadDownload, "indexer returned an invalid magnet: "+err.Error())
				}
				return Resolved{Magnet: loc, InfoHash: m.InfoHash.HexString()}, nil
			}
			next, err := req.URL.Parse(loc)
			if err != nil || loc == "" {
				return Resolved{}, kindError(ErrBadDownload, "bad redirect from indexer")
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
			return Resolved{}, kindError(ErrBadDownload, "indexer did not return a valid .torrent file")
		}
		info, err := mi.UnmarshalInfo()
		if err != nil {
			return Resolved{}, kindError(ErrBadDownload, "invalid torrent info")
		}
		ih := mi.HashInfoBytes()
		return Resolved{Magnet: mi.Magnet(&ih, &info).String(), InfoHash: ih.HexString()}, nil
	}
	return Resolved{}, kindError(ErrBadDownload, "too many redirects from indexer")
}
