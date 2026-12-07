// Package api registers the Huma operations and the raw HTTP routes.
package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/events"
	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/search"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
	"github.com/torrflix/torrflix/internal/stream"
)

// Server holds the dependencies of every handler.
type Server struct {
	Version  string
	Cfg      config.Config
	DB       *store.DB
	Auth     *auth.Service
	Settings *settings.Store
	Search   *search.Service
	Meta     *meta.Service
	Eng      *engine.Engine
	Bus      *events.Broker
	Stream   *stream.Handler
	FFmpeg   *stream.FFmpeg

	// BootID identifies this server instance (see Health).
	BootID string
	// FirstRun: no config file and no account yet, so setup also writes the config.
	FirstRun bool
	// Restart, if set, restarts the server in-process (used after first-run setup).
	Restart func()

	trusted   []*net.IPNet
	setupMu   sync.Mutex
	setupDone bool
}

// Init prepares derived state.
func (s *Server) Init() { s.trusted = auth.ParseCIDRs(s.Cfg.TrustedProxies) }

// NewHumaAPI builds the Huma API on the given mux with the project's config.
func NewHumaAPI(mux *http.ServeMux, version string) huma.API {
	huma.DefaultArrayNullable = false // callers always return non-nil slices
	cfg := huma.DefaultConfig("TorrFlix API", version)
	cfg.OpenAPIPath = "/api/openapi"
	cfg.DocsPath = "/api/docs"
	cfg.SchemasPath = "/api/schemas"
	cfg.CreateHooks = nil // no $schema property on every body
	cfg.Info.Description = "TorrFlix: self-hosted torrent streaming. Search is Prowlarr-only; torrents are never seeded."
	return humago.New(mux, cfg)
}

// OpenAPIJSON returns the generated OpenAPI 3.1 document as indented JSON.
func OpenAPIJSON() ([]byte, error) {
	mux := http.NewServeMux()
	a := NewHumaAPI(mux, "dev")
	(&Server{}).Register(a)
	return json.MarshalIndent(a.OpenAPI(), "", "  ")
}

// ---- request info -------------------------------------------------------

type reqInfo struct {
	IP     string
	UA     string
	Origin string
	Secure bool
}

type infoKey struct{}

func info(ctx context.Context) reqInfo { v, _ := ctx.Value(infoKey{}).(reqInfo); return v }

// deriveOrigin returns public_address, or the origin built from the request
// (X-Forwarded-* honoured only from trusted proxies).
func (s *Server) deriveOrigin(r *http.Request) string {
	if p := strings.TrimRight(s.Cfg.PublicAddress, "/"); p != "" {
		return p
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(h); ip != nil && auth.IsTrusted(ip, s.trusted) {
			if v := r.Header.Get("X-Forwarded-Proto"); v == "http" || v == "https" {
				scheme = v
			}
			if v := r.Header.Get("X-Forwarded-Host"); v != "" {
				host = strings.TrimSpace(strings.Split(v, ",")[0])
			}
		}
	}
	return scheme + "://" + host
}

// Middleware stores request info (client IP, UA, origin) in the context and enforces auth/CSRF.
func (s *Server) Middleware(next http.Handler) http.Handler {
	inner := s.Auth.Middleware(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := s.deriveOrigin(r)
		ri := reqInfo{IP: auth.ClientIP(r, s.trusted), UA: r.UserAgent(), Origin: o, Secure: strings.HasPrefix(o, "https://")}
		ctx := context.WithValue(r.Context(), infoKey{}, ri)
		ctx = stream.WithOrigin(ctx, o)
		inner.ServeHTTP(w, r.WithContext(ctx))
	})
}
