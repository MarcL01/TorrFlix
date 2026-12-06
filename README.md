# TorrFlix

A self-hosted, Netflix-style web app for finding, streaming and downloading torrents.
One CGo-free Go binary with the React UI embedded. Search goes through your own
[Prowlarr](https://prowlarr.com); TorrFlix **never seeds** (upload is disabled and inbound
connections are refused).

> Only use TorrFlix with content you have the right to download.

## Install

Download the binary for your platform from the releases page (or build it, see
[Development](#development)), then:

```sh
./torrflix            # first run writes an example torrflix.toml to your OS config dir
```

Open `http://localhost:8080`, create the admin account, then **Settings -> Prowlarr** and enter your
Prowlarr URL and API key. Everything else is optional.

Targets: linux amd64/arm64/armv7, macOS amd64/arm64, Windows amd64/arm64, FreeBSD amd64.

## Configuration

Config is TOML (`--config path`, `$TORRFLIX_CONFIG`, `./torrflix.toml`, then the OS config dir).
See [`torrflix.example.toml`](torrflix.example.toml). Every key can be overridden with an
environment variable `TORRFLIX_<SECTION>_<KEY>` (e.g. `TORRFLIX_TORRENT_INTERFACE=wg0`,
`TORRFLIX_LISTEN=127.0.0.1:8080`).

| Key | Default | Meaning |
| --- | --- | --- |
| `listen` | `0.0.0.0:8080` | HTTP listen address |
| `public_address` | empty | External base URL for cast / m3u / external-player links; derived from the request when empty |
| `trusted_proxies` | loopback | CIDRs whose `X-Forwarded-*` headers are honoured |
| `data_dir` | OS data dir | Database, plays cache, cached `.torrent` files |
| `auth.disabled` | `false` | Disable login. Only behind an authenticating reverse proxy |
| `auth.session_ttl` | `720h` | Session lifetime |
| `torrent.interface` | empty | Bind **all** torrent traffic to this interface (VPN kill switch) |
| `torrent.downloads_dir` | `~/Downloads/TorrFlix` | Where downloads live |
| `torrent.plays_cache_max` | `20GiB` | LRU cap for streamed-but-not-downloaded data |
| `torrent.max_connections` | `200` | Peer connections per torrent |
| `torrent.download_rate_limit` | empty | e.g. `10MiB` (per second); empty = unlimited |
| `torrent.dht`, `torrent.pex` | `true` | Peer discovery |
| `ffmpeg.path` | empty | ffmpeg for remuxing non-browser-playable files; looked up on `PATH` when empty |

There is no inbound listen port: TorrFlix only makes outbound peer connections.

Prowlarr, TMDB and Trakt keys are stored in the database and edited in the UI.

## Run as a service

```sh
sudo ./torrflix service install --config /etc/torrflix/torrflix.toml --user torrflix
sudo ./torrflix service start
```

Uses systemd (Linux, with `network-online.target` ordering and `CAP_NET_RAW` for interface
binding), launchd (macOS) or the Windows Service Manager (Windows). Also `uninstall`, `stop`,
`restart`, `status`.

## Reverse proxy

Streaming and the event stream need response buffering off.

Caddy:

```
flix.example.com {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

Keep the proxy address in `trusted_proxies` and set `public_address` if you use cast or
external players.

## VPN / network interface binding

Set `torrent.interface = "wg0"` (Linux/WireGuard), `"tun0"` (OpenVPN), `"utun4"` (macOS), or the
adapter name on Windows. Every torrent socket (peers, uTP, DHT, trackers, DNS for them) is pinned
to that interface. When it goes down, torrent traffic stops and resumes when it returns; there is
no fallback to the default route. Prowlarr and metadata requests are not torrent traffic and use
the normal route.

* **Linux**: `SO_BINDTODEVICE`. Needs `CAP_NET_RAW` (the service unit grants it) or root.
  Verify with `ss -tunp | grep torrflix`.
* **macOS**: `IP_BOUND_IF`. Verify with `lsof -i -a -p $(pgrep torrflix)`.
* **Windows**: best effort (`IP_UNICAST_IF` plus binding the interface address). Verify with
  `netstat -ano | findstr <pid>`. Use a firewall rule for a hard guarantee.

## Development

Requirements: Go 1.27+, Node 22+, pnpm.

```sh
go run ./cmd/torrflix --config ./torrflix.toml   # backend on :8080
pnpm -C web install && pnpm -C web dev           # UI on :5173, proxies /api and /stream
torrflix openapi > web/openapi.json && pnpm -C web gen:api   # after API changes
go vet ./... && go test -tags nosqlite ./...
go run ./tools/release                           # UI build + all 8 cross builds into dist/
```

Builds use `CGO_ENABLED=0` and `-tags nosqlite` (SQLite is the pure-Go modernc driver).
Ent schemas live in `ent/schema`; create a migration with `go run ./ent/migrate/cmd/diff <name>`.

## License

Licensed under either of

* Apache License, Version 2.0 ([LICENSE-APACHE](LICENSE-APACHE))
* MIT license ([LICENSE-MIT](LICENSE-MIT))

at your option.

### Contribution

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in
this project by you, as defined in the Apache-2.0 license, shall be dual licensed as above,
without any additional terms or conditions.
