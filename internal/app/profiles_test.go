package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/store"
)

type profileJSON struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar"`
	HasPin  bool   `json:"hasPin"`
	IsOwner bool   `json:"isOwner"`
}

type userJSON struct {
	Username string       `json:"username"`
	Profile  *profileJSON `json:"profile"`
}

func (e *env) problemType(t *testing.T, method, path string, body any, want int, wantType string) {
	t.Helper()
	code, b := e.do(t, method, path, body)
	if code != want || (wantType != "" && !strings.Contains(string(b), `"type":"`+wantType+`"`)) {
		t.Fatalf("%s %s = %d %s, want %d %s", method, path, code, b, want, wantType)
	}
}

func (e *env) cookie(name string) string {
	u, _ := url.Parse(e.base)
	for _, c := range e.hc.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func TestProfiles(t *testing.T) {
	e := setup(t)
	var res struct {
		User       userJSON `json:"user"`
		Restarting bool     `json:"restarting"`
	}
	e.json(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough", "profileName": "Marc"}, 200, &res)
	if res.Restarting {
		t.Fatal("restart without a first-run config")
	}
	me := res.User
	if me.Profile == nil || me.Profile.Name != "Marc" || !me.Profile.IsOwner || me.Profile.Avatar != "crimson" || me.Profile.HasPin {
		t.Fatalf("setup profile: %+v", me.Profile)
	}
	if e.cookie("torrflix_profile") == "" {
		t.Fatal("profile cookie not set by setup")
	}
	owner := *me.Profile
	me = userJSON{}
	e.json(t, "GET", "/api/auth/me", nil, 200, &me)
	if me.Profile == nil || me.Profile.ID != owner.ID {
		t.Fatalf("me: %+v", me)
	}

	// Create profiles; PIN is never echoed, only hasPin.
	var kid, dad profileJSON
	e.json(t, "POST", "/api/profiles", map[string]any{"name": "Kids", "avatar": "sky"}, 200, &kid)
	e.json(t, "POST", "/api/profiles", map[string]any{"name": " Dad ", "avatar": "amber", "pin": "1234"}, 200, &dad)
	if kid.HasPin || kid.IsOwner || !dad.HasPin || dad.Name != "Dad" {
		t.Fatalf("created: %+v %+v", kid, dad)
	}
	e.problemType(t, "POST", "/api/profiles", map[string]any{"name": "kids", "avatar": "sky"}, 409, "profile-name-taken")
	e.problemType(t, "POST", "/api/profiles", map[string]any{"name": "X", "avatar": "nope"}, 422, "")
	// Picture avatars are accepted like the colours, on create and update.
	var fox profileJSON
	e.json(t, "POST", "/api/profiles", map[string]any{"name": "Fox", "avatar": "fox"}, 200, &fox)
	if fox.Avatar != "fox" {
		t.Fatalf("picture avatar: %+v", fox)
	}
	e.json(t, "PUT", "/api/profiles/"+itoa(fox.ID), map[string]any{"avatar": "ninja"}, 200, &fox)
	if fox.Avatar != "ninja" {
		t.Fatalf("picture avatar update: %+v", fox)
	}
	e.json(t, "DELETE", "/api/profiles/"+itoa(fox.ID), nil, 204, nil)
	e.problemType(t, "POST", "/api/profiles", map[string]any{"name": "X", "avatar": "sky", "pin": "12"}, 422, "")
	var list []profileJSON
	e.json(t, "GET", "/api/profiles", nil, 200, &list)
	if len(list) != 3 || !list[0].IsOwner || list[1].Name != "Kids" || list[2].Name != "Dad" {
		t.Fatalf("list: %+v", list)
	}
	// Limit of 8.
	for i := 0; i < 5; i++ {
		e.json(t, "POST", "/api/profiles", map[string]any{"name": "P" + itoa(i), "avatar": "teal"}, 200, nil)
	}
	e.problemType(t, "POST", "/api/profiles", map[string]any{"name": "Ninth", "avatar": "teal"}, 409, "profile-limit")

	// PIN flow.
	selPath := "/api/profiles/" + itoa(dad.ID) + "/select"
	e.problemType(t, "POST", selPath, map[string]any{}, 403, "pin-required")
	e.problemType(t, "POST", selPath, map[string]any{"pin": "0000"}, 403, "invalid-pin")
	e.json(t, "POST", selPath, map[string]any{"pin": "1234"}, 200, nil)
	me = userJSON{}
	e.json(t, "GET", "/api/auth/me", nil, 200, &me)
	if me.Profile == nil || me.Profile.ID != dad.ID {
		t.Fatalf("me after select: %+v", me.Profile)
	}
	e.problemType(t, "POST", "/api/profiles/9999/select", map[string]any{}, 404, "")

	// Non-owner cannot do owner things.
	e.problemType(t, "PUT", "/api/settings/prowlarr", map[string]string{"url": e.prowlarrURL, "apiKey": "key"}, 403, "owner-only")
	e.problemType(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": "abc"}, 403, "owner-only")
	e.problemType(t, "POST", "/api/indexers/sync", nil, 403, "owner-only")
	e.problemType(t, "PUT", "/api/indexers/selection", map[string]any{"excludedIds": []int{}}, 403, "owner-only")
	e.problemType(t, "DELETE", "/api/torrents/1", nil, 403, "owner-only")
	e.problemType(t, "POST", "/api/profiles", map[string]any{"name": "Z", "avatar": "sky"}, 403, "owner-only")
	e.problemType(t, "DELETE", "/api/profiles/"+itoa(kid.ID), nil, 403, "owner-only")
	e.json(t, "GET", "/api/settings/prowlarr", nil, 200, nil)
	// ... but can edit itself, not others.
	var upd profileJSON
	e.json(t, "PUT", "/api/profiles/"+itoa(dad.ID), map[string]any{"name": "Daddy", "pin": ""}, 200, &upd)
	if upd.Name != "Daddy" || upd.HasPin {
		t.Fatalf("self update: %+v", upd)
	}
	e.problemType(t, "PUT", "/api/profiles/"+itoa(kid.ID), map[string]any{"name": "Nope"}, 403, "owner-only")
	e.problemType(t, "PUT", "/api/profiles/"+itoa(owner.ID), map[string]any{"name": "Nope"}, 403, "owner-only")

	// Progress is per profile.
	imdb := "tt1160419"
	tor := &store.Torrent{InfoHash: "cccccccccccccccccccccccccccccccccccccccc", Name: "Movie", Mode: store.ModePlay,
		Status: store.StatusQueued, ImdbID: &imdb, AddedAt: time.Now(), LastAccessedAt: time.Now()}
	if err := e.app.DB.Torrents.Put(tor); err != nil {
		t.Fatal(err)
	}
	prog := map[string]any{"torrentId": tor.ID, "fileIndex": 0, "positionSec": 100, "durationSec": 1000}
	e.json(t, "PUT", "/api/progress", prog, 204, nil) // as Daddy
	hasContinue := func() bool {
		var cat struct {
			Rows []struct{ ID string } `json:"rows"`
		}
		e.json(t, "GET", "/api/catalog/home", nil, 200, &cat)
		for _, r := range cat.Rows {
			if r.ID == "continue" {
				return true
			}
		}
		return false
	}
	if !hasContinue() {
		t.Fatal("Daddy should see continue row")
	}
	e.json(t, "POST", "/api/profiles/"+itoa(kid.ID)+"/select", map[string]any{}, 200, nil)
	if hasContinue() {
		t.Fatal("Kids must not see Daddy's history")
	}
	e.json(t, "POST", "/api/profiles/"+itoa(owner.ID)+"/select", map[string]any{}, 200, nil)
	if hasContinue() {
		t.Fatal("owner must not see Daddy's history")
	}
	e.json(t, "PUT", "/api/progress", prog, 204, nil)
	if !hasContinue() {
		t.Fatal("owner own history")
	}
	e.json(t, "DELETE", "/api/progress/"+itoa(tor.ID)+"/0", nil, 204, nil)
	if hasContinue() {
		t.Fatal("progress should be cleared")
	}
	// Deleting a profile removes its progress; the owner cannot be deleted.
	e.json(t, "POST", "/api/profiles/"+itoa(owner.ID)+"/select", map[string]any{}, 200, nil)
	if n, _ := e.app.DB.Progress.Count(nil); n != 1 {
		t.Fatalf("expected Daddy's progress row, got %d", n)
	}
	e.problemType(t, "DELETE", "/api/profiles/"+itoa(owner.ID), nil, 409, "owner-profile")
	e.json(t, "DELETE", "/api/profiles/"+itoa(dad.ID), nil, 204, nil)
	e.problemType(t, "DELETE", "/api/profiles/"+itoa(dad.ID), nil, 404, "")
	if n, _ := e.app.DB.Progress.Count(nil); n != 0 {
		t.Fatalf("progress should be deleted with the profile, got %d", n)
	}
	// Owner can delete torrents (404 for unknown, not 403).
	e.problemType(t, "DELETE", "/api/torrents/9999", nil, 404, "")
}

func TestProfileSelectRateLimit(t *testing.T) {
	e := setup(t)
	e.json(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, nil)
	var p profileJSON
	e.json(t, "POST", "/api/profiles", map[string]any{"name": "Locked", "avatar": "rose", "pin": "4321"}, 200, &p)
	path := "/api/profiles/" + itoa(p.ID) + "/select"
	for i := 0; i < 5; i++ {
		e.problemType(t, "POST", path, map[string]any{"pin": "0000"}, 403, "invalid-pin")
	}
	e.problemType(t, "POST", path, map[string]any{"pin": "4321"}, 429, "rate-limited")
}

func TestProfileCookieIsBoundToSession(t *testing.T) {
	e := setup(t)
	e.json(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, nil)
	pc := e.cookie("torrflix_profile")
	if pc == "" {
		t.Fatal("no profile cookie")
	}
	// Default name is the username.
	var me userJSON
	e.json(t, "GET", "/api/auth/me", nil, 200, &me)
	if me.Profile == nil || me.Profile.Name != "admin" {
		t.Fatalf("default name: %+v", me.Profile)
	}
	// A forged cookie (wrong signature) selects nothing.
	code, b := e.do(t, "GET", "/api/auth/me", nil, "Cookie", "torrflix_session="+e.cookie("torrflix_session")+"; torrflix_profile=1.AAAA")
	if code != 200 || strings.Contains(string(b), `"profile"`) {
		t.Fatalf("forged cookie: %d %s", code, b)
	}
	// Progress writes need a profile.
	e.problemType(t, "POST", "/api/auth/logout", nil, 204, "")
	if e.cookie("torrflix_profile") != "" {
		t.Fatal("logout must clear the profile cookie")
	}
	// Login with a single PIN-less profile auto-selects it.
	me = userJSON{}
	e.json(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, &me)
	if me.Profile == nil || !me.Profile.IsOwner || e.cookie("torrflix_profile") == "" {
		t.Fatalf("auto-select on login: %+v", me.Profile)
	}
	// Two profiles: no auto-select.
	e.json(t, "POST", "/api/profiles", map[string]any{"name": "Second", "avatar": "sky"}, 200, nil)
	e.json(t, "POST", "/api/auth/logout", nil, 204, nil)
	me = userJSON{}
	e.json(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, &me)
	if me.Profile != nil || e.cookie("torrflix_profile") != "" {
		t.Fatalf("must not auto-select with several profiles: %+v", me.Profile)
	}
	e.problemType(t, "PUT", "/api/progress", map[string]any{"torrentId": 1, "fileIndex": 0, "positionSec": 1, "durationSec": 2}, 409, "profile-required")
	e.problemType(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": "abc"}, 403, "owner-only")
}

func TestAuthDisabledHasOwnerProfile(t *testing.T) {
	e := setupWith(t, func(c *config.Config) { c.Auth.Disabled = true })
	var list []profileJSON
	e.json(t, "GET", "/api/profiles", nil, 200, &list)
	if len(list) != 1 || !list[0].IsOwner || list[0].Name != "Owner" || list[0].Avatar != "crimson" {
		t.Fatalf("disabled-mode profiles: %+v", list)
	}
	// No profile selected yet: not the owner.
	e.problemType(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": "abc"}, 403, "owner-only")
	var me userJSON
	e.json(t, "GET", "/api/auth/me", nil, 200, &me)
	if me.Profile != nil {
		t.Fatalf("no profile expected before selection: %+v", me.Profile)
	}
	e.json(t, "POST", "/api/profiles/"+itoa(list[0].ID)+"/select", map[string]any{}, 200, nil)
	e.json(t, "GET", "/api/auth/me", nil, 200, &me)
	if me.Profile == nil || !me.Profile.IsOwner {
		t.Fatalf("owner after select: %+v", me.Profile)
	}
	e.json(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": "abc"}, 200, nil)
}

var _ = http.StatusOK
