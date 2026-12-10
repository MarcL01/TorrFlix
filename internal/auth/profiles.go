package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"

	"github.com/torrflix/torrflix/internal/store"
)

// ProfileCookieName carries the active profile (HMAC-bound to the session).
const ProfileCookieName = "torrflix_profile"

// MaxProfiles is the profile cap.
const MaxProfiles = 8

// MaxNameLen is the longest profile name.
const MaxNameLen = 24

// AvatarColors are gradient tiles showing the profile's initial.
var AvatarColors = []string{"crimson", "amber", "emerald", "sky", "violet", "rose", "teal", "slate"}

// AvatarPictures are illustrated characters (web/src/assets/avatars/<key>.svg).
var AvatarPictures = []string{"fox", "cat", "panda", "owl", "frog", "penguin", "bunny", "bear", "koala", "raccoon", "lion", "axolotl", "octopus", "dino", "unicorn", "robot", "alien", "ghost", "astronaut", "monster", "popcorn", "cactus", "mushroom", "ninja"}

// Avatars lists the valid avatar keys: the colours, then the pictures.
var Avatars = append(append([]string{}, AvatarColors...), AvatarPictures...)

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
	ErrPinLocked    = errors.New("too many incorrect PINs for this profile")
	ErrInvalidName  = errors.New("profile name must be 1 to 24 characters")
	ErrInvalidField = errors.New("invalid profile field")
)

// NoAuthBinding is the cookie binding used when authentication is disabled.
const NoAuthBinding = "noauth"

// SetSecret sets the server secret. The profile cookie is signed with a key derived
// from it for that purpose only, so nothing else signed with the secret (stream
// tokens use their own derived key) can pass for a profile cookie.
func (s *Service) SetSecret(b []byte) {
	s.secret = b
	s.profileKey = nil
	if len(b) > 0 {
		m := hmac.New(sha256.New, b)
		m.Write([]byte("torrflix/profile-cookie/v1"))
		s.profileKey = m.Sum(nil)
	}
}

// SessionBinding returns the profile-cookie binding for a session token.
func (s *Service) SessionBinding(token string) string {
	if s.disabled {
		return NoAuthBinding
	}
	return hashToken(token)
}

func (s *Service) sign(id int, binding string) string {
	m := hmac.New(sha256.New, s.profileKey)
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
func (s *Service) resolveProfile(ctx context.Context, cookie, binding string) *store.Profile {
	if len(s.secret) == 0 || len(s.profileKey) == 0 {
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
	p, err := s.c.Profiles.Get(id)
	if err != nil {
		return nil
	}
	return p
}

// ProfileFrom returns the active profile stored by the middleware (nil if none).
func ProfileFrom(ctx context.Context) *store.Profile {
	p, _ := ctx.Value(profileKey{}).(*store.Profile)
	return p
}

// BindingFrom returns the profile-cookie binding of the current request.
func BindingFrom(ctx context.Context) string {
	b, _ := ctx.Value(bindingKey{}).(string)
	return b
}

// WithProfile stores a profile in ctx (tests).
func WithProfile(ctx context.Context, p *store.Profile) context.Context {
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
func (s *Service) ListProfiles(context.Context) ([]*store.Profile, error) {
	ps, err := s.c.Profiles.All()
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.IsOwner != b.IsOwner {
			return a.IsOwner
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	return ps, err
}

func (s *Service) nameTaken(_ context.Context, name string, exceptID int) (bool, error) {
	_, err := s.c.Profiles.First(func(p *store.Profile) bool { return p.ID != exceptID && strings.EqualFold(p.Name, name) })
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// CreateProfile adds a profile (not the owner).
func (s *Service) CreateProfile(ctx context.Context, name, avatar string, pin *string) (*store.Profile, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	if !ValidAvatar(avatar) {
		return nil, ErrInvalidField
	}
	c := &store.Profile{Name: name, Avatar: avatar, CreatedAt: time.Now()}
	if pin != nil && *pin != "" {
		if !ValidPIN(*pin) {
			return nil, ErrInvalidField
		}
		h, err := hashLimited(ctx, *pin)
		if err != nil {
			return nil, err
		}
		c.PinHash = &h
	}
	s.pmu.Lock()
	defer s.pmu.Unlock()
	n, err := s.c.Profiles.Count(nil)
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
	return c, s.c.Profiles.Put(c)
}

// UpdateProfile applies optional changes; pin "" removes the PIN.
func (s *Service) UpdateProfile(ctx context.Context, id int, name, avatar, pin *string) (*store.Profile, error) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	var set []func(*store.Profile)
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
		set = append(set, func(p *store.Profile) { p.Name = n })
	}
	if avatar != nil {
		if !ValidAvatar(*avatar) {
			return nil, ErrInvalidField
		}
		set = append(set, func(p *store.Profile) { p.Avatar = *avatar })
	}
	if pin != nil {
		if *pin == "" {
			set = append(set, func(p *store.Profile) { p.PinHash = nil })
		} else {
			if !ValidPIN(*pin) {
				return nil, ErrInvalidField
			}
			h, err := hashLimited(ctx, *pin)
			if err != nil {
				return nil, err
			}
			set = append(set, func(p *store.Profile) { p.PinHash = &h })
		}
	}
	p, err := s.c.Profiles.Update(id, func(p *store.Profile) error {
		for _, f := range set {
			f(p)
		}
		return nil
	})
	if err == nil && pin != nil {
		s.pinSucceeded(id) // a new (or no) PIN starts with a clean slate
	}
	return p, err
}

// DeleteProfile removes a non-owner profile and its watch progress.
func (s *Service) DeleteProfile(ctx context.Context, id int) error {
	p, err := s.c.Profiles.Get(id)
	if err != nil {
		return err
	}
	if p.IsOwner {
		return ErrOwnerProfile
	}
	return s.c.Update(func(tx *bolt.Tx) error {
		if _, err := s.c.Progress.In(tx).DeleteWhere(func(w *store.WatchProgress) bool { return w.ProfileID == id }); err != nil {
			return err
		}
		return s.c.Profiles.In(tx).Delete(id)
	})
}

// VerifySelect checks the PIN (rate limited per client IP and profile) and returns the profile.
func (s *Service) VerifySelect(ctx context.Context, id int, pin, ip string) (*store.Profile, error) {
	p, err := s.c.Profiles.Get(id)
	if err != nil {
		return nil, err
	}
	if p.PinHash == nil || *p.PinHash == "" {
		return p, nil
	}
	if pin == "" {
		return nil, ErrPinRequired
	}
	if !s.pinLimiters.allow(ip + "|" + strconv.Itoa(id)) {
		return nil, ErrRateLimited
	}
	if wait := s.pinAttempt(id); wait > 0 {
		return nil, fmt.Errorf("%w; try again in %s", ErrPinLocked, humanWait(wait))
	}
	ok, err := verifyLimited(ctx, pin, *p.PinHash)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !ok {
		return nil, ErrInvalidPIN
	}
	s.pinSucceeded(id)
	return p, nil
}

// PIN lockout: after pinFreeFails wrong PINs in a row a profile is locked for
// pinLockBase, doubling with every further wrong PIN up to pinLockMax, whichever
// addresses the attempts come from. A right PIN (or a PIN change) resets it.
const (
	pinFreeFails = 5
	pinLockBase  = time.Minute
	pinLockMax   = time.Hour
)

type pinState struct {
	fails int       // attempts since the last right PIN
	until time.Time // locked until then
}

// pinAttempt counts an attempt at id's PIN before it is checked (so concurrent guesses
// can't slip past the limit) and returns how long the profile is still locked (0: go on).
// pinSucceeded undoes the count when the PIN is right.
func (s *Service) pinAttempt(id int) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	st := s.pinFails[id]
	if st == nil {
		st = &pinState{}
		s.pinFails[id] = st
	}
	if wait := st.until.Sub(now); wait > 0 {
		return wait
	}
	st.fails++
	if st.fails >= pinFreeFails {
		lock := pinLockMax
		if n := st.fails - pinFreeFails; n < 16 {
			lock = min(pinLockBase<<n, pinLockMax)
		}
		st.until = now.Add(lock)
	}
	return 0
}

func (s *Service) pinSucceeded(id int) {
	s.mu.Lock()
	delete(s.pinFails, id)
	s.mu.Unlock()
}

// humanWait renders a lockout as whole minutes, rounded up.
func humanWait(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m <= 1 {
		return "a minute"
	}
	return strconv.Itoa(m) + " minutes"
}

// AutoSelect returns the only profile when exactly one exists and it has no PIN.
func (s *Service) AutoSelect(context.Context) *store.Profile {
	ps, err := s.c.Profiles.All()
	if err != nil || len(ps) != 1 || (ps[0].PinHash != nil && *ps[0].PinHash != "") {
		return nil
	}
	return ps[0]
}

// EnsureOwnerProfile makes sure an owner profile exists (auth.disabled mode).
func (s *Service) EnsureOwnerProfile(ctx context.Context, name string) (*store.Profile, error) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if p, err := s.c.Profiles.First(func(p *store.Profile) bool { return p.IsOwner }); err == nil {
		return p, nil
	}
	p := &store.Profile{Name: name, Avatar: "crimson", IsOwner: true, CreatedAt: time.Now()}
	return p, s.c.Profiles.Put(p)
}
