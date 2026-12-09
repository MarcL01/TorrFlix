// Package stream serves media: cookie-authed and signed-URL range streaming, m3u playlists,
// WebVTT subtitles and optional ffmpeg remuxing.
package stream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Scope says what a signed stream token may be used for.
type Scope string

const (
	// ScopePlay is one file: streaming, playlists, subtitles, HLS. FileIndex >= 0.
	ScopePlay Scope = "play"
	// ScopeZip is every finished file of a torrent as one zip. FileIndex < 0 (ZipAll).
	ScopeZip Scope = "zip"
)

// Claims are the contents of a signed stream token.
type Claims struct {
	TorrentID int
	FileIndex int
	Expires   time.Time
	UserID    int
	// Scope defaults (when empty) to ScopeZip for a negative FileIndex, else ScopePlay.
	Scope Scope
}

var (
	ErrBadToken     = errors.New("invalid stream token")
	ErrExpiredToken = errors.New("stream token expired")
	// ErrWrongScope is a valid token used where its scope doesn't allow it.
	ErrWrongScope = errors.New("stream token not valid for this")
)

// tokenVersion prefixes the signed payload; tokens of an older format don't verify.
const tokenVersion = "v2"

// Signer creates and verifies expiring HMAC-SHA256 tokens.
type Signer struct {
	key []byte // derived from the server secret for stream tokens only
	now func() time.Time
}

// NewSigner returns a signer whose key is derived from secret for stream tokens only,
// so nothing else signed with the same secret (the profile cookie) verifies as a token.
func NewSigner(secret []byte) *Signer {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("torrflix/stream-token/" + tokenVersion))
	return &Signer{key: m.Sum(nil), now: time.Now}
}

func (s *Signer) mac(payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

func (c Claims) scope() Scope {
	if c.Scope != "" {
		return c.Scope
	}
	if c.FileIndex < 0 {
		return ScopeZip
	}
	return ScopePlay
}

// Sign returns base64url("v2.scope.tid.fileIdx.exp.userID") + "." + base64url(HMAC).
func (s *Signer) Sign(c Claims) string {
	payload := fmt.Sprintf("%s.%s.%d.%d.%d.%d", tokenVersion, c.scope(), c.TorrentID, c.FileIndex, c.Expires.Unix(), c.UserID)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(s.mac(payload))
}

// Verify checks the signature and expiry. The token may be of any scope (see
// Claims.Scope); use VerifyScope where only one is acceptable.
func (s *Signer) Verify(token string) (Claims, error) {
	var c Claims
	p, m, ok := strings.Cut(token, ".")
	if !ok {
		return c, ErrBadToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return c, ErrBadToken
	}
	got, err := base64.RawURLEncoding.DecodeString(m)
	if err != nil || !hmac.Equal(got, s.mac(string(payload))) {
		return c, ErrBadToken
	}
	parts := strings.Split(string(payload), ".")
	if len(parts) != 6 || parts[0] != tokenVersion {
		return c, ErrBadToken
	}
	n := make([]int64, 4)
	for i, ps := range parts[2:] {
		if n[i], err = strconv.ParseInt(ps, 10, 64); err != nil {
			return c, ErrBadToken
		}
	}
	c = Claims{Scope: Scope(parts[1]), TorrentID: int(n[0]), FileIndex: int(n[1]), Expires: time.Unix(n[2], 0), UserID: int(n[3])}
	switch {
	case c.Scope == ScopePlay && c.FileIndex >= 0, c.Scope == ScopeZip && c.FileIndex < 0:
	default:
		return Claims{}, ErrBadToken // scope and file index disagree
	}
	if s.now().After(c.Expires) {
		return c, ErrExpiredToken
	}
	return c, nil
}

// VerifyScope is Verify for an endpoint that only accepts tokens of one scope.
func (s *Signer) VerifyScope(token string, want Scope) (Claims, error) {
	c, err := s.Verify(token)
	if err != nil {
		return c, err
	}
	if c.Scope != want {
		return Claims{}, ErrWrongScope
	}
	return c, nil
}
