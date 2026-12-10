package meta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestAllowedImageRestrictsProwlarrToItsBaseURL(t *testing.T) {
	s := &Service{ExtraImageHost: func(context.Context) string { return "http://prowlarr.lan:9696/prowlarr/" }}
	cases := map[string]bool{
		"https://images.metahub.space/poster/medium/tt1/img":  true,
		"https://images.metahub.space:8443/poster/medium/tt1": false, // not its default port
		"http://prowlarr.lan:9696/prowlarr/img/1.png":         true,
		"http://PROWLARR.lan:9696/prowlarr/img/1.png":         true,
		"http://prowlarr.lan:9696/prowlarr":                   true,
		"http://prowlarr.lan:9696/other/1.png":                false, // outside the base path
		"http://prowlarr.lan:9696/prowlarrx/1.png":            false,
		"http://prowlarr.lan:9696/prowlarr/../api/v1/system":  false,
		"http://prowlarr.lan:9696/prowlarr/%2e%2e/api":        false,
		"http://prowlarr.lan:22/prowlarr/img/1.png":           false, // other port
		"http://prowlarr.lan/prowlarr/img/1.png":              false,
		"https://prowlarr.lan:9696/prowlarr/img/1.png":        false, // other scheme
		"http://user:pw@prowlarr.lan:9696/prowlarr/img/1.png": false,
		"file:///etc/passwd":                                  false,
		"http://localhost:9696/prowlarr/img/1.png":            false,
	}
	for raw, want := range cases {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.allowedImage(context.Background(), u); got != want {
			t.Errorf("%s: got %v, want %v", raw, got, want)
		}
	}
	// No Prowlarr configured, or a bare host name (the old form): nothing extra.
	for _, base := range []string{"", "prowlarr.lan"} {
		s.ExtraImageHost = func(context.Context) string { return base }
		u, _ := url.Parse("http://prowlarr.lan:9696/prowlarr/img/1.png")
		if s.allowedImage(context.Background(), u) {
			t.Errorf("base %q allowed %s", base, u)
		}
	}
}

func TestImageProxyChecksRedirects(t *testing.T) {
	png := []byte("\x89PNG fake")
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("secret"))
	}))
	defer elsewhere.Close()
	var prowlarr *httptest.Server
	prowlarr = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/img.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		case "/p/inside":
			http.Redirect(w, r, prowlarr.URL+"/p/img.png", http.StatusFound)
		case "/p/outside":
			http.Redirect(w, r, elsewhere.URL+"/x.png", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer prowlarr.Close()
	s := &Service{ImgDir: t.TempDir(), hc: prowlarr.Client(), ua: "test",
		ExtraImageHost: func(context.Context) string { return prowlarr.URL + "/p" }}
	h := s.ImageHandler()
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/img?u="+url.QueryEscape(target), nil))
		return rec
	}
	if rec := get(prowlarr.URL + "/p/img.png"); rec.Code != 200 || rec.Body.String() != string(png) {
		t.Fatalf("direct: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(prowlarr.URL + "/p/inside"); rec.Code != 200 || rec.Body.String() != string(png) {
		t.Fatalf("redirect inside the base: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(prowlarr.URL + "/p/outside"); rec.Code != http.StatusBadGateway {
		t.Fatalf("redirect to another host: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(elsewhere.URL + "/x.png"); rec.Code != http.StatusForbidden {
		t.Fatalf("other host: %d", rec.Code)
	}
}
