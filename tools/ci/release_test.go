package main

import "testing"

func TestNextVersion(t *testing.T) {
	v := func(s string) semver {
		x, ok := parseSemver(s)
		if !ok {
			t.Fatalf("bad semver %q", s)
		}
		return x
	}
	cases := []struct{ cur, bump, want string }{
		{"v0.0.0", "minor", "v0.1.0"},
		{"v0.1.0", "patch", "v0.1.1"},
		{"v0.1.9", "minor", "v0.2.0"},
		{"v1.4.2", "major", "v2.0.0"},
		{"v1.5.0-rc.2", "patch", "v1.5.0"}, // finishing a pre-release
		{"v1.4.2", "v1.6.0-rc.1", "v1.6.0-rc.1"},
	}
	for _, c := range cases {
		got, err := next(v(c.cur), c.bump)
		if err != nil || got.String() != c.want {
			t.Errorf("next(%s, %s) = %s, %v; want %s", c.cur, c.bump, got, err, c.want)
		}
	}
	if _, err := next(v("v1.0.0"), "1.2"); err == nil {
		t.Error("expected an error for a malformed version")
	}
}

func TestGreater(t *testing.T) {
	order := []string{"v0.9.9", "v1.0.0-rc.1", "v1.0.0-rc.2", "v1.0.0", "v1.0.1", "v1.1.0", "v2.0.0"}
	for i := 1; i < len(order); i++ {
		a, _ := parseSemver(order[i])
		b, _ := parseSemver(order[i-1])
		if !greater(a, b) || greater(b, a) {
			t.Errorf("want %s > %s", order[i], order[i-1])
		}
	}
	if _, ok := parseSemver("1.2.3"); ok {
		t.Error("tags must start with v")
	}
}
