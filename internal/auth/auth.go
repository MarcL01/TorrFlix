// Package auth implements the single-admin setup, argon2id passwords, cookie sessions
// and the HTTP middleware (auth + CSRF) for the API.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/time/rate"

	bolt "go.etcd.io/bbolt"

	"github.com/torrflix/torrflix/internal/store"
)

const CookieName = "torrflix_session"

var (
	ErrNeedsNoSetup   = errors.New("setup already completed")
	ErrBadCredentials = errors.New("invalid username or password")
	ErrRateLimited    = errors.New("too many login attempts, try again in a minute")
)

// Service owns users and sessions.
type Service struct {
	c        *store.DB
	disabled bool
	ttl      time.Duration
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	synth    *store.User

	pinLimiters map[string]*rate.Limiter
	pmu         sync.Mutex // serialises profile create/update (limit and name checks)
	secret      []byte
	ownerReady  atomic.Bool
}

func New(c *store.DB, disabled bool, ttl time.Duration) *Service {
	return &Service{c: c, disabled: disabled, ttl: ttl, limiters: map[string]*rate.Limiter{},
		synth: &store.User{ID: 1, Username: "admin", CreatedAt: time.Now()}}
}

func (s *Service) Disabled() bool     { return s.disabled }
func (s *Service) TTL() time.Duration { return s.ttl }

// NeedsSetup reports whether no user exists yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	if s.disabled {
		return false, nil
	}
	n, err := s.c.Users.Count(nil)
	return n == 0, err
}

// Setup creates the first (admin) user and its owner profile. profileName defaults to the username.
func (s *Service) Setup(ctx context.Context, username, password, profileName string) (*store.User, error) {
	ok, err := s.NeedsSetup(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNeedsNoSetup
	}
	h, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	pname := strings.TrimSpace(profileName)
	if pname == "" {
		pname = truncRunes(username, MaxNameLen)
		for len(pname) > MaxNameLen {
			pname = truncRunes(pname, utf8.RuneCountInString(pname)-1)
		}
	}
	if pname, err = NormalizeName(pname); err != nil {
		return nil, err
	}
	now := time.Now()
	u := &store.User{Username: username, PasswordHash: h, CreatedAt: now}
	err = s.c.Update(func(tx *bolt.Tx) error {
		if err := s.c.Users.In(tx).Put(u); err != nil {
			return err
		}
		return s.c.Profiles.In(tx).Put(&store.Profile{Name: pname, Avatar: "crimson", IsOwner: true, CreatedAt: now})
	})
	if err != nil {
		return nil, err
	}
	return u, nil
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// Login verifies credentials, rate limits per IP and creates a session; returns the raw token.
func (s *Service) Login(ctx context.Context, username, password, ip, ua string) (*store.User, string, error) {
	if !s.allow(ip) {
		return nil, "", ErrRateLimited
	}
	name := strings.TrimSpace(username)
	u, err := s.c.Users.First(func(u *store.User) bool { return u.Username == name })
	if err != nil {
		// Equalise timing for unknown users.
		_, _ = VerifyPassword(password, dummyHash)
		return nil, "", ErrBadCredentials
	}
	ok, _ := VerifyPassword(password, u.PasswordHash)
	if !ok {
		return nil, "", ErrBadCredentials
	}
	tok, err := randomToken()
	if err != nil {
		return nil, "", err
	}
	now := time.Now()
	err = s.c.Sessions.Put(&store.Session{UserID: u.ID, TokenHash: hashToken(tok), ExpiresAt: now.Add(s.ttl),
		CreatedAt: now, UserAgent: trunc(ua, 255), IP: ip})
	if err != nil {
		return nil, "", err
	}
	if v, err := s.c.Users.Update(u.ID, func(u *store.User) error { u.LastLoginAt = &now; return nil }); err == nil {
		u = v
	}
	// Opportunistic cleanup.
	_, _ = s.c.Sessions.DeleteWhere(func(x *store.Session) bool { return x.ExpiresAt.Before(now) })
	return u, tok, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	h := hashToken(token)
	_, err := s.c.Sessions.DeleteWhere(func(x *store.Session) bool { return x.TokenHash == h })
	return err
}

// Authenticate resolves a session token to its user.
func (s *Service) Authenticate(ctx context.Context, token string) (*store.User, error) {
	if s.disabled {
		u := s.syntheticUser(ctx)
		if !s.ownerReady.Load() {
			if _, err := s.EnsureOwnerProfile(ctx, "Owner"); err == nil {
				s.ownerReady.Store(true)
			}
		}
		return u, nil
	}
	if token == "" {
		return nil, ErrBadCredentials
	}
	h, now := hashToken(token), time.Now()
	sess, err := s.c.Sessions.First(func(x *store.Session) bool { return x.TokenHash == h && x.ExpiresAt.After(now) })
	if err != nil {
		return nil, ErrBadCredentials
	}
	u, err := s.c.Users.Get(sess.UserID)
	if err != nil {
		return nil, ErrBadCredentials
	}
	return u, nil
}

// syntheticUser returns (creating on demand) the DB row used when auth is disabled,
// so foreign keys (watch progress) work.
func (s *Service) syntheticUser(context.Context) *store.User {
	u, err := s.c.Users.First(func(*store.User) bool { return true }) // lowest ID
	if err == nil {
		return u
	}
	h, _ := HashPassword(mustToken())
	u = &store.User{Username: "admin", PasswordHash: h, CreatedAt: time.Now()}
	if err := s.c.Users.Put(u); err != nil {
		return s.synth
	}
	return u
}

func (s *Service) allow(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.limiters[ip]
	if !ok {
		l = rate.NewLimiter(rate.Every(12*time.Second), 5) // 5/min
		s.limiters[ip] = l
		if len(s.limiters) > 10000 {
			s.limiters = map[string]*rate.Limiter{ip: l}
		}
	}
	return l.Allow()
}

// ---- passwords ----------------------------------------------------------

const (
	argonTime    = 2
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

var dummyHash, _ = HashPassword("torrflix-dummy-password")

// HashPassword returns a PHC-style argon2id string.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks a password against a HashPassword string.
func VerifyPassword(pw, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported hash")
	}
	var v, m, t, p int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil {
		return false, err
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pw), salt, uint32(t), uint32(m), uint8(p), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func mustToken() string { t, _ := randomToken(); return t }

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---- request helpers ----------------------------------------------------

type ctxKey struct{}

// UserFrom returns the authenticated user stored by the middleware.
func UserFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(ctxKey{}).(*store.User)
	return u
}

// WithUser stores a user in ctx (tests).
func WithUser(ctx context.Context, u *store.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// TokenFromRequest reads the session cookie.
func TokenFromRequest(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// NewCookie builds the session cookie (HttpOnly, SameSite=Lax).
func (s *Service) NewCookie(token string, secure bool) http.Cookie {
	c := http.Cookie{Name: CookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure}
	if token == "" {
		c.MaxAge = -1
	} else {
		c.MaxAge = int(s.ttl.Seconds())
	}
	return c
}

// ClientIP returns the peer IP, honouring X-Forwarded-For only for trusted proxies.
func ClientIP(r *http.Request, trusted []*net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && IsTrusted(ip, trusted) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if net.ParseIP(first) != nil {
				return first
			}
		}
	}
	return host
}

// IsTrusted reports whether ip belongs to any trusted network.
func IsTrusted(ip net.IP, trusted []*net.IPNet) bool {
	for _, n := range trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ParseCIDRs parses trusted proxy entries (CIDR or bare IP).
func ParseCIDRs(list []string) []*net.IPNet {
	var out []*net.IPNet
	for _, s := range list {
		if !strings.Contains(s, "/") {
			if strings.Contains(s, ":") {
				s += "/128"
			} else {
				s += "/32"
			}
		}
		if _, n, err := net.ParseCIDR(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// publicPrefixes are reachable without a session (still subject to CSRF for writes).
var publicExact = map[string]bool{
	"/api/health": true, "/api/setup": true, "/api/setup/interfaces": true, "/api/setup/check-dir": true, "/api/auth/login": true, "/api/openapi.json": true,
	"/api/openapi.yaml": true, "/api/docs": true, "/api/openapi-3.0.json": true, "/api/openapi-3.0.yaml": true,
}

// Middleware protects /api/* (except setup/login/health/docs) and /stream/*, and enforces
// the CSRF header on state-changing /api requests. /s, /m3u, /sub are token-signed, and
// non-API paths (the SPA) pass straight through.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		isAPI := strings.HasPrefix(p, "/api/")
		if isAPI && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if r.Header.Get("X-TorrFlix") != "1" {
				problem(w, http.StatusForbidden, "csrf", "Missing X-TorrFlix header")
				return
			}
			if r.ContentLength != 0 && r.Body != http.NoBody {
				if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					problem(w, http.StatusUnsupportedMediaType, "csrf", "State-changing requests must be application/json")
					return
				}
			}
		}
		if (isAPI && !publicExact[p] && p != "/api/events-handshake") || strings.HasPrefix(p, "/stream/") {
			{
				u, err := s.Authenticate(r.Context(), TokenFromRequest(r))
				if err != nil {
					problem(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
					return
				}
				r = r.WithContext(s.withIdentity(r, u))
			}
		} else if isAPI {
			// Public API route: attach the user if there is one (e.g. /api/setup when auth is disabled).
			if u, err := s.Authenticate(r.Context(), TokenFromRequest(r)); err == nil {
				r = r.WithContext(s.withIdentity(r, u))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// withIdentity stores the user, the profile-cookie binding and the active profile (if valid).
func (s *Service) withIdentity(r *http.Request, u *store.User) context.Context {
	ctx := context.WithValue(r.Context(), ctxKey{}, u)
	binding := s.SessionBinding(TokenFromRequest(r))
	ctx = context.WithValue(ctx, bindingKey{}, binding)
	if c, err := r.Cookie(ProfileCookieName); err == nil && c.Value != "" {
		if p := s.resolveProfile(ctx, c.Value, binding); p != nil {
			ctx = context.WithValue(ctx, profileKey{}, p)
		}
	}
	return ctx
}

func problem(w http.ResponseWriter, status int, typ, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"status":%d,"type":%q,"title":%q,"detail":%q}`, status, typ, http.StatusText(status), detail)
}
