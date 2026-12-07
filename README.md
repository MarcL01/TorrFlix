# TorrFlix

A self-hosted, Netflix-style web app for finding, streaming and downloading torrents.
One CGo-free Go binary with the React UI embedded. Search goes through your own
[Prowlarr](https://prowlarr.com); TorrFlix **never seeds** (upload is disabled and inbound
connections are refused).

> Only use TorrFlix with content you have the right to download.

![TorrFlix home screen](docs/screenshots/home.jpg)

## Features

- **Netflix-style browsing**: billboard, rails, continue watching, title pages with episode pickers
- **Profiles**: a "Who's watching?" picker with optional 4-digit PINs; everyone keeps their own Continue Watching and resume points, downloads are shared
- **Prowlarr-only search**: connect once, every indexer is discovered and searched; untick the ones you want skipped
- **Stream or download**: play while downloading, or keep it; the Download button shows live progress and can't be clicked twice
- **Never seeds**: uploads disabled, inbound peers refused, torrents leave the swarm when complete
- **VPN kill switch**: optionally bind all torrent traffic to one interface (`wg0`, `tun0`, …); traffic waits while it's down
- **Cast from your own device**: Chromecast and AirPlay from the browser, or open in VLC / Infuse / IINA (or any player via `.m3u`)
- **One binary**: no Docker, no CGo; runs as a service on Linux/macOS or in a terminal on Windows

## Screenshots

| | |
| --- | --- |
| ![Title page with sources from Prowlarr](docs/screenshots/title.jpg) | ![Episode picker with per-episode sources](docs/screenshots/episodes.jpg) |
| **Title page:** every source from your indexers, ranked, with one-click Play or Download | **Series:** pick an episode or grab a full-season pack |
| ![Search results grouped by title](docs/screenshots/search.jpg) | ![Video player with cast and external player controls](docs/screenshots/player.jpg) |
| **Search:** releases grouped under the title they belong to | **Player:** subtitles, speed, PiP, AirPlay, Chromecast, "Open in…" |
| ![Downloads with live progress](docs/screenshots/downloads.jpg) | ![Indexer selection](docs/screenshots/indexers.jpg) |
| **Downloads:** live progress, pause/resume, file picker, upload stuck at 0 B | **Indexers:** auto-discovered from Prowlarr, all on by default |
| ![Who's watching? profile picker](docs/screenshots/profiles.jpg) | ![Managing profiles in Settings](docs/screenshots/manage-profiles.jpg) |
| **Profiles:** pick who's watching; locked profiles ask for their PIN | **Manage profiles:** names, colours and PINs; the owner adds and removes them |

![TorrFlix on phones](docs/screenshots/mobile.jpg)

<sub>Screenshots use the built-in demo data (`VITE_MOCK=1 pnpm -C web dev`). Artwork comes from Cinemeta and belongs to its
respective rights holders; the player shows *Big Buck Bunny* © Blender Foundation (CC BY 3.0).</sub>

## Install

Download the binary for your platform from the releases page (or build it, see
[Development](#development)), then:

```sh
./torrflix            # first run writes an example torrflix.toml to your OS config dir
```

Open `http://localhost:8080`, create the admin account, then **Settings -> Prowlarr** and enter your
Prowlarr URL and API key. Everything else is optional.

### Profiles

Setup also creates the **owner profile**. Add more under **Settings -> Profiles** (up to 8), each with an
optional 4-digit PIN. After signing in, everyone picks their profile from "Who's watching?".

- **Per profile:** Continue Watching and resume positions.
- **Shared:** the download library, the streaming cache and all server settings.
- **Owner only:** Prowlarr, indexers, metadata keys, adding/removing profiles and deleting downloads.
  Other profiles can browse, play, download, pause and resume, and edit their own name, colour and PIN.

PINs keep household members out of each other's profiles; they are not a security boundary for the server
itself (anyone who can sign in can see the shared library). With `auth.disabled`, the proxy-authenticated
user lands on the same picker.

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
