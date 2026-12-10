// Package api registers the Huma operations and the raw HTTP routes.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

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

	hosts       hostRules
	starts      startJobs
	accountSeen atomic.Bool // an account exists (it can't go away again)
}

// Init prepares derived state.
func (s *Server) Init() {
	s.trusted = auth.ParseCIDRs(s.Cfg.TrustedProxies)
	s.hosts = newHostRules(s.Cfg)
}

// NewHumaAPI builds the Huma API on the given mux with the project's config.
func NewHumaAPI(mux *http.ServeMux, version string) huma.API {
	huma.DefaultArrayNullable = false // callers always return non-nil slices
	installErrorHook()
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
	if s.fromTrustedProxy(r) {
		if v := lastForwarded(r, "X-Forwarded-Proto"); v == "http" || v == "https" {
			scheme = v
		}
		if v := lastForwarded(r, "X-Forwarded-Host"); v != "" {
			host = v
		}
	}
	return scheme + "://" + host
}

// fromTrustedProxy reports whether the request's peer is a trusted proxy.
func (s *Server) fromTrustedProxy(r *http.Request) bool {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && auth.IsTrusted(ip, s.trusted)
}

// lastForwarded returns the last value of a (possibly repeated, comma-separated)
// X-Forwarded-* header: the one the trusted proxy in front of us set or appended.
// Values further left came from further away, possibly from the client itself.
func lastForwarded(r *http.Request, name string) string {
	vals := r.Header.Values(name)
	if len(vals) == 0 {
		return ""
	}
	parts := strings.Split(vals[len(vals)-1], ",")
	return strings.TrimSpace(parts[len(parts)-1])
}

// Middleware stores request info (client IP, UA, origin, request id) in the context,
// refuses untrusted host names while the server is open to anyone (auth disabled or
// setup pending) and enforces auth/CSRF.
func (s *Server) Middleware(next http.Handler) http.Handler {
	inner := s.Auth.Middleware(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-Id", id)
		if host := s.requestHost(r); !s.hosts.allowed(host) && s.openToAnyone(r.Context()) {
			misdirected(w, r, host)
			return
		}
		o := s.deriveOrigin(r)
		ri := reqInfo{IP: auth.ClientIP(r, s.trusted), UA: r.UserAgent(), Origin: o, Secure: strings.HasPrefix(o, "https://")}
		ctx := context.WithValue(r.Context(), infoKey{}, ri)
		ctx = context.WithValue(ctx, requestIDKey{}, id)
		ctx = stream.WithOrigin(ctx, o)
		inner.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requestHost is the host name the browser used: X-Forwarded-Host from a trusted
// proxy, else the Host header.
func (s *Server) requestHost(r *http.Request) string {
	if s.fromTrustedProxy(r) {
		if v := lastForwarded(r, "X-Forwarded-Host"); v != "" {
			return v
		}
	}
	return r.Host
}

// openToAnyone reports whether a request needs no credentials: auth is disabled, or
// setup (which creates the account) is still open. A web page that DNS-rebinds its own
// name to this server could then drive the API, so only trusted host names are served.
func (s *Server) openToAnyone(ctx context.Context) bool {
	if s.Auth.Disabled() || s.configPending() {
		return true
	}
	if s.accountSeen.Load() {
		return false
	}
	needs, err := s.Auth.NeedsSetup(ctx)
	if err != nil {
		return true
	}
	if !needs {
		s.accountSeen.Store(true)
	}
	return needs
}

func misdirected(w http.ResponseWriter, r *http.Request, host string) {
	msg := fmt.Sprintf("TorrFlix doesn't answer to the host name %q while authentication is disabled or "+
		"first-run setup is pending (this blocks DNS-rebinding attacks from web pages). Open it by IP address "+
		"or a local name, or add %q to allowed_hosts in torrflix.toml (or TORRFLIX_ALLOWED_HOSTS) and restart.",
		host, hostOnly(host))
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusMisdirectedRequest)
		b, _ := json.Marshal(huma.ErrorModel{Status: http.StatusMisdirectedRequest, Type: "host-not-allowed",
			Title: http.StatusText(http.StatusMisdirectedRequest), Detail: msg})
		_, _ = w.Write(b)
		return
	}
	http.Error(w, msg, http.StatusMisdirectedRequest)
}
