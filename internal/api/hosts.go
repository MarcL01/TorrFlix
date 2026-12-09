package api

import (
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/torrflix/torrflix/internal/config"
)

// localSuffixes are name spaces nobody can register publicly, so a web page can't
// point one of them at this server (DNS rebinding).
var localSuffixes = []string{".localhost", ".local", ".lan", ".home.arpa", ".internal", ".ts.net"}

// hostRules decides which host names the server answers to while it is open to
// anyone (auth disabled or setup pending).
type hostRules struct {
	exact    map[string]bool
	suffixes []string // ".example.com" from "*.example.com" or ".example.com"
}

func newHostRules(cfg config.Config) hostRules {
	h := hostRules{exact: map[string]bool{}}
	add := func(s string) {
		s = normHost(s)
		switch {
		case s == "":
		case strings.HasPrefix(s, "*."):
			h.suffixes = append(h.suffixes, s[1:])
		case strings.HasPrefix(s, "."):
			h.suffixes = append(h.suffixes, s)
		default:
			h.exact[s] = true
		}
	}
	for _, s := range cfg.AllowedHosts {
		add(hostOnly(s))
	}
	if p := strings.TrimSpace(cfg.PublicAddress); p != "" {
		if u, err := url.Parse(p); err == nil && u.Host != "" {
			add(u.Hostname())
		} else {
			add(hostOnly(p))
		}
	}
	if name, err := os.Hostname(); err == nil {
		add(name)
	}
	return h
}

// allowed reports whether hostport (a Host header) may be served.
func (h hostRules) allowed(hostport string) bool {
	if strings.TrimSpace(hostport) == "" {
		return true // HTTP/1.0 without Host: not a browser
	}
	host := normHost(hostOnly(hostport))
	if host == "" {
		return false
	}
	ipPart, _, _ := strings.Cut(host, "%") // fe80::1%eth0
	if net.ParseIP(ipPart) != nil {
		return true
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true // single-label names only resolve locally
	}
	for _, suf := range localSuffixes {
		if strings.HasSuffix(host, suf) {
			return true
		}
	}
	if h.exact[host] {
		return true
	}
	for _, suf := range h.suffixes {
		if strings.HasSuffix(host, suf) {
			return true
		}
	}
	return false
}

// hostOnly strips the port (and IPv6 brackets) from a Host header value.
func hostOnly(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

func normHost(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}
