package stream

import (
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	s := NewSigner([]byte("0123456789abcdef0123456789abcdef"))
	tok := s.Sign(Claims{TorrentID: 7, FileIndex: 2, UserID: 1, Expires: time.Now().Add(time.Hour)})
	c, err := s.Verify(tok)
	if err != nil || c.TorrentID != 7 || c.FileIndex != 2 || c.UserID != 1 {
		t.Fatal(c, err)
	}
	// Tampered payload / signature.
	if _, err := s.Verify("x" + tok); err == nil {
		t.Fatal("tampered token accepted")
	}
	p, m, _ := strings.Cut(tok, ".")
	if _, err := s.Verify(p + "." + m[:len(m)-2] + "AA"); err == nil {
		t.Fatal("bad mac accepted")
	}
	// Another secret.
	if _, err := NewSigner([]byte("another-secret-another-secret-12")).Verify(tok); err == nil {
		t.Fatal("wrong secret accepted")
	}
	// Expiry.
	old := s.Sign(Claims{TorrentID: 1, Expires: time.Now().Add(-time.Minute)})
	if _, err := s.Verify(old); err != ErrExpiredToken {
		t.Fatalf("want expired, got %v", err)
	}
	if _, err := s.Verify("garbage"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestSignedZipTokenRoundTrips(t *testing.T) {
	s := NewSigner([]byte("k"))
	c, err := s.Verify(s.Sign(Claims{TorrentID: 7, FileIndex: ZipAll, UserID: 2, Expires: time.Now().Add(time.Hour)}))
	if err != nil || c.TorrentID != 7 || c.FileIndex != ZipAll || c.UserID != 2 {
		t.Fatalf("got %+v, %v", c, err)
	}
}
