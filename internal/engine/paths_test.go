package engine

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/db"
	"github.com/torrflix/torrflix/internal/events"
	"github.com/torrflix/torrflix/internal/netbind"
)

// socketPaths audits every place the anacrolix/torrent module could open a socket or resolve a
// name on its own. Anything not in the allowlist below must be reviewed and either bound through
// the netbind hooks or disabled in clientConfig; then add it here with the reason.
var socketPaths = map[string]string{
	"bep14.go|net.ResolveUDPAddr(":              "LSD: disabled (LocalServiceDiscovery = nil)",
	"bep14.go|net.ListenMulticastUDP(":          "LSD: disabled",
	"bep14.go|net.DialUDP(":                     "LSD: disabled",
	"client.go|&http.Client{":                   "webseeds/metainfo HTTP: DialContext = binder (HTTPDialContext)",
	"client.go|&http.Transport{":                "webseeds/metainfo HTTP: DialContext = binder (HTTPDialContext)",
	"dialer/dialer.go|&net.Dialer{":             "dialer.Default: unused, we pass our own dialers",
	"dialer/socks5.go|&net.Dialer{":             "SOCKS5 dialer: not used",
	"socket.go|net.ListenConfig{":               "built-in TCP listener: disabled by DisableTCP",
	"socket.go|net.Dialer{":                     "built-in TCP dialer: disabled by DisableTCP",
	"tracker/http/client.go|&http.Client{":      "HTTP trackers: DialContext = binder (TrackerDialContext)",
	"tracker/http/client.go|&http.Transport{":   "HTTP trackers: DialContext = binder (TrackerDialContext)",
	"tracker/udp/socket.go|net.ResolveUDPAddr(": "UDP trackers: resolver = bound net.DefaultResolver (Binder.Install)",
}

var socketRe = regexp.MustCompile(`\bnet\.(Dial|DialTimeout|DialTCP|DialUDP|Listen|ListenTCP|ListenUDP|ListenPacket|ListenMulticastUDP|ListenIP|LookupHost|LookupIP|LookupAddr|ResolveUDPAddr|ResolveTCPAddr|ResolveIPAddr)\(|&?net\.Dialer\{|net\.ListenConfig\{|http\.DefaultTransport|http\.DefaultClient|http\.Get\(|http\.Post\(|&http\.Client\{|&http\.Transport\{`)

func TestEverySocketPathIsAccountedFor(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/anacrolix/torrent").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	root := strings.TrimSpace(string(out))
	skip := []string{"cmd/", "example", "test/", "testutil", "tests/", "fs/", "internal/cmd/", "mse/cmd/", "webtorrent/"}
	found := map[string]bool{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		for _, s := range skip {
			if strings.HasPrefix(rel, s) || strings.Contains(rel, "/"+s) {
				return nil
			}
		}
		b, _ := os.ReadFile(p)
		for _, line := range strings.Split(string(b), "\n") {
			if t := strings.TrimSpace(line); strings.HasPrefix(t, "//") {
				continue
			}
			for _, m := range socketRe.FindAllString(line, -1) {
				found[rel+"|"+m] = true
			}
		}
		return nil
	})
	var unknown []string
	for k := range found {
		if _, ok := socketPaths[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		t.Fatalf("new socket/DNS paths in anacrolix/torrent must be audited for the VPN binding (add to socketPaths once handled):\n  %s", strings.Join(unknown, "\n  "))
	}
}

func newBoundEngine(t *testing.T, name string) (*Engine, *netbind.Binder) {
	t.Helper()
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	b := netbind.New(name)
	e := New(Config{DataDir: filepath.Join(root, "data"), DownloadsDir: filepath.Join(root, "dl"), MaxConnections: 20,
		DHT: true, PEX: true}, d.Client, events.NewBroker(), b, nil)
	return e, b
}

// Every hook that opens a socket must be pinned to the binder, and the dangerous defaults off.
func TestClientConfigRoutesEverythingThroughBinder(t *testing.T) {
	e, _ := newBoundEngine(t, "lo")
	cfg, tcp := e.clientConfig()
	switch {
	case cfg.ListenPacket == nil:
		t.Error("uTP/DHT socket (ListenPacket) is not bound")
	case cfg.TrackerListenPacket == nil:
		t.Error("UDP tracker socket (TrackerListenPacket) is not bound")
	case cfg.TrackerDialContext == nil:
		t.Error("HTTP tracker dialer is not bound")
	case cfg.HTTPDialContext == nil:
		t.Error("webseed/metainfo HTTP dialer is not bound")
	case cfg.DhtStartingNodes == nil:
		t.Error("DHT bootstrap resolution is not bound")
	case tcp == nil:
		t.Error("no explicit TCP dialer")
	case !cfg.DisableTCP:
		t.Error("built-in unbound TCP socket is still enabled")
	case !cfg.DisableWebtorrent:
		t.Error("WebRTC (unbindable) is enabled")
	case cfg.LocalServiceDiscovery != nil:
		t.Error("LSD multicast is enabled")
	case !cfg.NoDefaultPortForwarding:
		t.Error("UPnP/NAT-PMP port forwarding is enabled")
	case cfg.AcceptPeerConnections:
		t.Error("inbound peer connections are accepted")
	case cfg.ListenPort != 0:
		t.Error("fixed listen port")
	case !cfg.NoUpload || cfg.Seed || !cfg.DisableAggressiveUpload:
		t.Error("never-upload settings are off")
	case cfg.HTTPProxy != nil:
		t.Error("proxy configured")
	}
}

// Bound engine end to end: everything flows through the Binder (counters) and the engine
// closes its sockets while the interface is gone.
func TestBoundEngineUsesBinderAndSuspends(t *testing.T) {
	lo := loopbackIf(t)
	fx := newFixture(t, "bound.mp4", true) // seeder + plain engine (unused engine)
	fx.eng.Close()
	e, b := newBoundEngine(t, lo)
	e.cfg.DHT = false
	e.cfg.PEX = false
	if err := e.Start(context.Background()); err != nil {
		t.Skipf("bound start failed on this host: %v", err)
	}
	defer e.Close()
	row, err := e.Add(context.Background(), AddRequest{Magnet: fx.magnet, Mode: "download"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		v, _ := e.View(context.Background(), row.ID)
		if v.Status == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bound download stuck: %+v", v.Status)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if d, l := b.Counters(); d == 0 || l == 0 {
		t.Fatalf("traffic did not go through the binder: dials=%d listens=%d", d, l)
	}
	if e.Uploaded() != 0 {
		t.Fatal("uploaded")
	}
	// Interface goes away: client closed, nothing listening, torrents wait.
	row2, _ := e.Add(context.Background(), AddRequest{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Mode: "download"})
	e.Suspend()
	if len(e.ListenAddrs()) != 0 {
		t.Fatal("sockets still open while suspended")
	}
	v, _ := e.View(context.Background(), row2.ID)
	if v.Status != "waiting_interface" {
		t.Fatalf("status %q, want waiting_interface", v.Status)
	}
	if _, err := e.Add(context.Background(), AddRequest{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("cd", 20), Mode: "play"}); err != nil {
		t.Fatal(err)
	}
	if err := e.ResumeClient(); err != nil {
		t.Fatal(err)
	}
	if len(e.ListenAddrs()) == 0 {
		t.Fatal("no sockets after resume")
	}
}
