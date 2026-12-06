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

// Claims are the contents of a signed stream token.
type Claims struct {
	TorrentID int
	FileIndex int
	Expires   time.Time
	UserID    int
}

var (
	ErrBadToken     = errors.New("invalid stream token")
	ErrExpiredToken = errors.New("stream token expired")
)

// Signer creates and verifies expiring HMAC-SHA256 tokens.
type Signer struct {
	secret []byte
	now    func() time.Time
}

func NewSigner(secret []byte) *Signer { return &Signer{secret: secret, now: time.Now} }

func (s *Signer) mac(payload string) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// Sign returns base64url("tid.fileIdx.exp.userID") + "." + base64url(HMAC).
func (s *Signer) Sign(c Claims) string {
	payload := fmt.Sprintf("%d.%d.%d.%d", c.TorrentID, c.FileIndex, c.Expires.Unix(), c.UserID)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(s.mac(payload))
}

// Verify checks the signature and expiry.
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
	if len(parts) != 4 {
		return c, ErrBadToken
	}
	n := make([]int64, 4)
	for i, ps := range parts {
		if n[i], err = strconv.ParseInt(ps, 10, 64); err != nil {
			return c, ErrBadToken
		}
	}
	c = Claims{TorrentID: int(n[0]), FileIndex: int(n[1]), Expires: time.Unix(n[2], 0), UserID: int(n[3])}
	if s.now().After(c.Expires) {
		return c, ErrExpiredToken
	}
	return c, nil
}
