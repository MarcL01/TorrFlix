package stream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestTokenScopes(t *testing.T) {
	s := NewSigner([]byte("0123456789abcdef0123456789abcdef"))
	exp := time.Now().Add(time.Hour)
	play := s.Sign(Claims{TorrentID: 7, FileIndex: 2, Expires: exp})
	zip := s.Sign(Claims{TorrentID: 7, FileIndex: -1, Expires: exp})

	if c, err := s.Verify(play); err != nil || c.Scope != ScopePlay {
		t.Fatalf("play: %+v %v", c, err)
	}
	if c, err := s.Verify(zip); err != nil || c.Scope != ScopeZip || c.FileIndex != -1 {
		t.Fatalf("zip: %+v %v", c, err)
	}
	if _, err := s.VerifyScope(play, ScopePlay); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyScope(zip, ScopeZip); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyScope(zip, ScopePlay); !errors.Is(err, ErrWrongScope) {
		t.Fatalf("zip token as play: %v", err)
	}
	if _, err := s.VerifyScope(play, ScopeZip); !errors.Is(err, ErrWrongScope) {
		t.Fatalf("play token as zip: %v", err)
	}
	// A scope that contradicts the file index never verifies.
	for _, c := range []Claims{{FileIndex: 3, Scope: ScopeZip}, {FileIndex: -1, Scope: ScopePlay}, {FileIndex: 1, Scope: "admin"}} {
		c.TorrentID, c.Expires = 7, exp
		if _, err := s.Verify(s.Sign(c)); !errors.Is(err, ErrBadToken) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

func TestTokenKeyIsDerived(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	s := NewSigner(secret)
	// A MAC over a well-formed payload made with the raw secret (e.g. by another
	// signer sharing it) must not verify.
	payload := fmt.Sprintf("v2.play.7.0.%d.1", time.Now().Add(time.Hour).Unix())
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(payload))
	forged := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	if _, err := s.Verify(forged); !errors.Is(err, ErrBadToken) {
		t.Fatalf("raw-secret MAC accepted: %v", err)
	}
	// Tokens of the old format (no version, no scope) don't verify either.
	old := "7.0." + fmt.Sprint(time.Now().Add(time.Hour).Unix()) + ".1"
	m = hmac.New(sha256.New, s.key)
	m.Write([]byte(old))
	oldTok := base64.RawURLEncoding.EncodeToString([]byte(old)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	if _, err := s.Verify(oldTok); !errors.Is(err, ErrBadToken) {
		t.Fatalf("old format accepted: %v", err)
	}
}
