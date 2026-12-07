package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"github.com/torrflix/torrflix/ent"
	"github.com/torrflix/torrflix/ent/predicate"
	entprofile "github.com/torrflix/torrflix/ent/profile"
	entwatch "github.com/torrflix/torrflix/ent/watchprogress"
)

// ProfileCookieName carries the active profile (HMAC-bound to the session).
const ProfileCookieName = "torrflix_profile"

// MaxProfiles is the profile cap.
const MaxProfiles = 8

// MaxNameLen is the longest profile name.
const MaxNameLen = 24

// Avatars lists the valid avatar keys.
var Avatars = []string{"crimson", "amber", "emerald", "sky", "violet", "rose", "teal", "slate"}

// ValidAvatar reports whether a is a known avatar key.
func ValidAvatar(a string) bool {
	for _, k := range Avatars {
		if k == a {
			return true
		}
	}
	return false
}

// ValidPIN reports whether p is exactly four digits.
func ValidPIN(p string) bool {
	if len(p) != 4 {
		return false
	}
	for _, c := range p {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

var (
	ErrNameTaken    = errors.New("a profile with that name already exists")
	ErrProfileLimit = errors.New("the maximum number of profiles has been reached")
	ErrOwnerProfile = errors.New("the owner profile cannot be deleted")
	ErrPinRequired  = errors.New("this profile is protected by a PIN")
	ErrInvalidPIN   = errors.New("incorrect PIN")
	ErrInvalidName  = errors.New("profile name must be 1 to 24 characters")
	ErrInvalidField = errors.New("invalid profile field")
)

// NoAuthBinding is the cookie binding used when authentication is disabled.
const NoAuthBinding = "noauth"

// SetSecret sets the server secret used to sign the profile cookie.
func (s *Service) SetSecret(b []byte) { s.secret = b }

// SessionBinding returns the profile-cookie binding for a session token.
func (s *Service) SessionBinding(token string) string {
	if s.disabled {
		return NoAuthBinding
	}
	return hashToken(token)
}

func (s *Service) sign(id int, binding string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("profile:" + strconv.Itoa(id) + ":" + binding))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// ProfileCookie builds the active-profile cookie (id <= 0 clears it).
func (s *Service) ProfileCookie(id int, binding string, secure bool) http.Cookie {
	c := http.Cookie{Name: ProfileCookieName, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure}
	if id <= 0 {
		c.MaxAge = -1
		return c
	}
	c.Value = strconv.Itoa(id) + "." + s.sign(id, binding)
	c.MaxAge = int(s.ttl.Seconds())
	return c
}

// resolveProfile validates the profile cookie value and loads the profile.
func (s *Service) resolveProfile(ctx context.Context, cookie, binding string) *ent.Profile {
	if len(s.secret) == 0 {
		return nil // never accept cookies signed with an empty key
	}
	idStr, sig, ok := strings.Cut(cookie, ".")
	if !ok {
		return nil
	}
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return nil
	}
	if !hmac.Equal([]byte(sig), []byte(s.sign(id, binding))) {
		return nil
	}
	p, err := s.c.Profile.Get(ctx, id)
	if err != nil {
		return nil
	}
	return p
}

// ProfileFrom returns the active profile stored by the middleware (nil if none).
func ProfileFrom(ctx context.Context) *ent.Profile {
	p, _ := ctx.Value(profileKey{}).(*ent.Profile)
	return p
}

// BindingFrom returns the profile-cookie binding of the current request.
func BindingFrom(ctx context.Context) string {
	b, _ := ctx.Value(bindingKey{}).(string)
	return b
}

// WithProfile stores a profile in ctx (tests).
func WithProfile(ctx context.Context, p *ent.Profile) context.Context {
	return context.WithValue(ctx, profileKey{}, p)
}

type (
	profileKey struct{}
	bindingKey struct{}
)

// ---- profile management --------------------------------------------------

// NormalizeName trims and validates a profile name.
func NormalizeName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || utf8.RuneCountInString(n) > MaxNameLen || len(n) > MaxNameLen {
		return "", ErrInvalidName
	}
	return n, nil
}

// ListProfiles returns all profiles, owner first, then by creation time.
func (s *Service) ListProfiles(ctx context.Context) ([]*ent.Profile, error) {
	return s.c.Profile.Query().Order(ent.Desc(entprofile.FieldIsOwner), ent.Asc(entprofile.FieldCreatedAt), ent.Asc(entprofile.FieldID)).All(ctx)
}

func (s *Service) nameTaken(ctx context.Context, name string, exceptID int) (bool, error) {
	q := s.c.Profile.Query().Where(entprofile.NameEqualFold(name))
	if exceptID > 0 {
		q = q.Where(entprofile.IDNEQ(exceptID))
	}
	return q.Exist(ctx)
}

// CreateProfile adds a profile (not the owner).
func (s *Service) CreateProfile(ctx context.Context, name, avatar string, pin *string) (*ent.Profile, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	if !ValidAvatar(avatar) {
		return nil, ErrInvalidField
	}
	c := s.c.Profile.Create().SetName(name).SetAvatar(avatar)
	if pin != nil && *pin != "" {
		if !ValidPIN(*pin) {
			return nil, ErrInvalidField
		}
		h, err := HashPassword(*pin)
		if err != nil {
			return nil, err
		}
		c.SetPinHash(h)
	}
	s.pmu.Lock()
	defer s.pmu.Unlock()
	n, err := s.c.Profile.Query().Count(ctx)
	if err != nil {
		return nil, err
	}
	if n >= MaxProfiles {
		return nil, ErrProfileLimit
	}
	if taken, err := s.nameTaken(ctx, name, 0); err != nil {
		return nil, err
	} else if taken {
		return nil, ErrNameTaken
	}
	return c.Save(ctx)
}

// UpdateProfile applies optional changes; pin "" removes the PIN.
func (s *Service) UpdateProfile(ctx context.Context, id int, name, avatar, pin *string) (*ent.Profile, error) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	u := s.c.Profile.UpdateOneID(id)
	if name != nil {
		n, err := NormalizeName(*name)
		if err != nil {
			return nil, err
		}
		if taken, err := s.nameTaken(ctx, n, id); err != nil {
			return nil, err
		} else if taken {
			return nil, ErrNameTaken
		}
		u.SetName(n)
	}
	if avatar != nil {
		if !ValidAvatar(*avatar) {
			return nil, ErrInvalidField
		}
		u.SetAvatar(*avatar)
	}
	if pin != nil {
		if *pin == "" {
			u.ClearPinHash()
		} else {
			if !ValidPIN(*pin) {
				return nil, ErrInvalidField
			}
			h, err := HashPassword(*pin)
			if err != nil {
				return nil, err
			}
			u.SetPinHash(h)
		}
	}
	return u.Save(ctx)
}

// DeleteProfile removes a non-owner profile and its watch progress.
func (s *Service) DeleteProfile(ctx context.Context, id int) error {
	p, err := s.c.Profile.Get(ctx, id)
	if err != nil {
		return err
	}
	if p.IsOwner {
		return ErrOwnerProfile
	}
	tx, err := s.c.Tx(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.WatchProgress.Delete().Where(watchprogressOf(id)).Exec(ctx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Profile.DeleteOneID(id).Exec(ctx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// VerifySelect checks the PIN (rate limited per client IP and profile) and returns the profile.
func (s *Service) VerifySelect(ctx context.Context, id int, pin, ip string) (*ent.Profile, error) {
	p, err := s.c.Profile.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.PinHash == nil || *p.PinHash == "" {
		return p, nil
	}
	if pin == "" {
		return nil, ErrPinRequired
	}
	if !s.allowPIN(ip + "|" + strconv.Itoa(id)) {
		return nil, ErrRateLimited
	}
	ok, _ := VerifyPassword(pin, *p.PinHash)
	if !ok {
		return nil, ErrInvalidPIN
	}
	return p, nil
}

func (s *Service) allowPIN(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pinLimiters == nil {
		s.pinLimiters = map[string]*rate.Limiter{}
	}
	l, ok := s.pinLimiters[key]
	if !ok {
		l = rate.NewLimiter(rate.Every(12*time.Second), 5) // 5/min
		s.pinLimiters[key] = l
		if len(s.pinLimiters) > 10000 {
			s.pinLimiters = map[string]*rate.Limiter{key: l}
		}
	}
	return l.Allow()
}

// AutoSelect returns the only profile when exactly one exists and it has no PIN.
func (s *Service) AutoSelect(ctx context.Context) *ent.Profile {
	ps, err := s.c.Profile.Query().Limit(2).All(ctx)
	if err != nil || len(ps) != 1 || (ps[0].PinHash != nil && *ps[0].PinHash != "") {
		return nil
	}
	return ps[0]
}

// EnsureOwnerProfile makes sure an owner profile exists (auth.disabled mode).
func (s *Service) EnsureOwnerProfile(ctx context.Context, name string) (*ent.Profile, error) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if p, err := s.c.Profile.Query().Where(entprofile.IsOwner(true)).First(ctx); err == nil {
		return p, nil
	}
	return s.c.Profile.Create().SetName(name).SetAvatar("crimson").SetIsOwner(true).Save(ctx)
}

func watchprogressOf(profileID int) predicate.WatchProgress {
	return entwatch.HasProfileWith(entprofile.ID(profileID))
}
