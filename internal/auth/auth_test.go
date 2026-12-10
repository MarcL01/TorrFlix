package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

func TestClientIPWalksForwardedForFromTheRight(t *testing.T) {
	trusted := ParseCIDRs([]string{"127.0.0.1", "10.0.0.0/8"})
	cases := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"untrusted peer ignores the header", "203.0.113.9:1234", []string{"1.1.1.1"}, "203.0.113.9"},
		{"trusted peer, one hop", "127.0.0.1:1234", []string{"198.51.100.7"}, "198.51.100.7"},
		// An appending proxy: the client sent "1.1.1.1", the proxy added the real address.
		{"spoofed leftmost entry is skipped", "127.0.0.1:1234", []string{"1.1.1.1, 198.51.100.7"}, "198.51.100.7"},
		{"chain of trusted proxies", "127.0.0.1:1234", []string{"6.6.6.6, 198.51.100.7, 10.1.2.3"}, "198.51.100.7"},
		{"several header lines", "127.0.0.1:1234", []string{"6.6.6.6", "198.51.100.7", "10.1.2.3"}, "198.51.100.7"},
		{"entry with a port", "127.0.0.1:1234", []string{"198.51.100.7:5555"}, "198.51.100.7"},
		{"garbage stops at the last vouched hop", "127.0.0.1:1234", []string{"198.51.100.7, nonsense, 10.1.2.3"}, "10.1.2.3"},
		{"no header", "127.0.0.1:1234", nil, "127.0.0.1"},
		{"ipv6", "[::1]:1234", []string{"2001:db8::1"}, "::1"}, // ::1 is not in this trusted list
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := ClientIP(r, trusted); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLimiterSetEvictsLeastRecentlyUsed(t *testing.T) {
	s := newLimiterSet(time.Hour, 1, 3)
	if !s.allow("attacker") || s.allow("attacker") {
		t.Fatal("burst of 1 expected")
	}
	// Fill the set with new keys while the attacker keeps trying: its limiter must survive.
	for i := 0; i < 50; i++ {
		if s.allow("attacker") {
			t.Fatalf("attacker allowed again after %d new keys", i)
		}
		s.allow("k" + strconv.Itoa(i))
	}
	if len(s.m) != 3 || s.ll.Len() != 3 {
		t.Fatalf("size %d/%d, want 3", len(s.m), s.ll.Len())
	}
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	db, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, false, time.Hour)
	s.SetSecret([]byte("0123456789abcdef0123456789abcdef"))
	return s
}

func TestPinLockoutIsPerProfileAndBacksOff(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	pin := "1234"
	p, err := s.CreateProfile(ctx, "Kid", "fox", &pin)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	wrong := func(i int) error {
		// A fresh address each time: the per-address limiter never kicks in.
		_, err := s.VerifySelect(ctx, p.ID, "0000", "198.51.100."+strconv.Itoa(i))
		return err
	}
	for i := 0; i < pinFreeFails; i++ {
		if err := wrong(i); !errors.Is(err, ErrInvalidPIN) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := s.VerifySelect(ctx, p.ID, pin, "203.0.113.1"); !errors.Is(err, ErrPinLocked) {
		t.Fatalf("right PIN while locked: %v", err)
	}
	now = now.Add(pinLockBase + time.Second)
	if err := wrong(100); !errors.Is(err, ErrInvalidPIN) {
		t.Fatalf("after the lock: %v", err)
	}
	// The next wrong PIN doubles the lock.
	now = now.Add(pinLockBase + time.Second)
	if _, err := s.VerifySelect(ctx, p.ID, pin, "203.0.113.1"); !errors.Is(err, ErrPinLocked) {
		t.Fatalf("lock should have doubled: %v", err)
	}
	now = now.Add(pinLockBase)
	if _, err := s.VerifySelect(ctx, p.ID, pin, "203.0.113.1"); err != nil {
		t.Fatalf("right PIN after the doubled lock: %v", err)
	}
	// A right PIN resets the count.
	for i := 0; i < pinFreeFails-1; i++ {
		if err := wrong(200 + i); !errors.Is(err, ErrInvalidPIN) {
			t.Fatalf("attempt %d after reset: %v", i, err)
		}
	}
	if _, err := s.VerifySelect(ctx, p.ID, pin, "203.0.113.1"); err != nil {
		t.Fatalf("right PIN after 4 misses: %v", err)
	}
}

func TestPinLockoutCapped(t *testing.T) {
	s := newTestService(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	var last time.Duration
	for i := 0; i < 100; i++ {
		if w := s.pinAttempt(1); w > 0 {
			now = now.Add(w) // wait the lock out
			continue
		}
		last = s.pinFails[1].until.Sub(now)
		if last > pinLockMax {
			t.Fatalf("attempt %d: lock %v over the cap", i, last)
		}
	}
	if last != pinLockMax {
		t.Fatalf("lock after many misses %v, want the cap %v", last, pinLockMax)
	}
}

func TestProfileCookieUsesDerivedKey(t *testing.T) {
	s := newTestService(t)
	p, err := s.EnsureOwnerProfile(context.Background(), "Owner")
	if err != nil {
		t.Fatal(err)
	}
	c := s.ProfileCookie(p.ID, "binding", false)
	if got := s.resolveProfile(context.Background(), c.Value, "binding"); got == nil || got.ID != p.ID {
		t.Fatalf("own cookie rejected: %+v", got)
	}
	// A MAC made with the raw secret (as other signers used to) must not verify.
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("profile:" + strconv.Itoa(p.ID) + ":binding"))
	forged := strconv.Itoa(p.ID) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	if s.resolveProfile(context.Background(), forged, "binding") != nil {
		t.Fatal("cookie signed with the raw secret accepted")
	}
	if s.resolveProfile(context.Background(), c.Value, "other-session") != nil {
		t.Fatal("cookie accepted for another session")
	}
}

func TestArgonSlotsHonourContext(t *testing.T) {
	n := cap(argonSlots)
	if n < 2 || n > 4 {
		t.Fatalf("argon slots %d, want 2..4", n)
	}
	for i := 0; i < n; i++ {
		argonSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < n; i++ {
			<-argonSlots
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := verifyLimited(ctx, "pw", dummyHash); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded while every slot is busy", err)
	}
}
