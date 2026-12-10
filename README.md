# TorrFlix

A self-hosted, Netflix-style web app for finding, streaming and downloading torrents.
One CGo-free Go binary with the React UI embedded. Search goes through your own
[Prowlarr](https://prowlarr.com); TorrFlix **never seeds** (upload is disabled and inbound
connections are refused).

> Only use TorrFlix with content you have the right to download.

![TorrFlix on a laptop (profiles, home, title page with sources, episodes, search, Watch Now, player, downloads, settings), a TV (search with the on-screen keyboard) and phones (home, title, episodes, Watch Now, downloads)](docs/screenshots/torrflix.jpg)

<sub>Screenshot uses the built-in demo data (`VITE_MOCK=1 pnpm -C web dev`). Artwork comes from Cinemeta and belongs to its
respective rights holders; the player shows *Big Buck Bunny* © Blender Foundation (CC BY 3.0).</sub>

## Features

- **Netflix-style browsing**: billboard, rails, continue watching, title pages with episode pickers
- **Profiles**: a "Who's watching?" picker with 24 illustrated avatars (or your initial on a colour) and optional 4-digit PINs; everyone keeps their own Continue Watching and resume points, downloads are shared
- **Prowlarr-only search**: connect once, every indexer is discovered and searched; untick the ones you want skipped
- **Search suggestions**: titles (with posters) appear as you type, straight from Cinemeta, so indexers are only searched when you press Enter or pick one
- **Trailers**: the billboard and title pages fade into the trailer, and resting the mouse on a poster opens a preview; switch autoplay off per device in Settings → Account
- **Magnet links**: paste a magnet link or info hash into the search box to play or download it, or add it on the Downloads page; works even without Prowlarr
- **Stream or download**: play while downloading, or keep it; the Download button shows live progress and can't be clicked twice; remove a download but keep its files and they stay listed under *Kept on disk* until you delete them
- **Watch Now**: everything downloaded (or still downloading but already playable) in one place, with the most recent on Home
- **Save to your device**: grab any finished file, or a whole torrent as one `.zip`; subtitles and other text are compressed at the highest level, video is sent as is (it's already compressed)
- **Never seeds**: uploads disabled, inbound peers refused, torrents leave the swarm when complete
- **VPN kill switch**: optionally bind all torrent traffic to one interface (`wg0`, `tun0`, …); traffic waits while it's down
- **Cast from your own device**: Chromecast and AirPlay from the browser, or open in VLC / Infuse / IINA (or any player via `.m3u`)
- **Laptop, TV and phone**: smart TVs, streaming sticks and consoles get TV mode (the arrow keys move focus, search types on an on-screen keyboard; force it with `?tv=1` / `?tv=0`); on phones, add it to your Home Screen to use it like an app
- **One binary**: no Docker, no CGo; [starts on boot](#start-on-boot) on Linux, macOS and Windows

## Install

Download the binary for your platform from the
[latest release](https://github.com/MarcL01/TorrFlix/releases/latest) (or build it, see
[Development](#development)):

| Platform | File |
| --- | --- |
| Linux x86-64 | `torrflix_linux_amd64` |
| Linux ARM64 (Raspberry Pi 4/5, ...) | `torrflix_linux_arm64` |
| Windows x64 | `torrflix_windows_amd64.exe` |
| Windows ARM64 | `torrflix_windows_arm64.exe` |
| macOS Intel | `torrflix_macos_amd64` |
| macOS Apple silicon | `torrflix_macos_arm64` |

```sh
chmod +x torrflix_linux_amd64 && mv torrflix_linux_amd64 torrflix
./torrflix            # then open http://localhost:8470
```

Each release has a `sha256sums.txt`, and every binary carries a signed build-provenance
attestation: `gh attestation verify torrflix_linux_amd64 --repo MarcL01/TorrFlix`.

The Linux binaries are compressed with [UPX](https://upx.github.io) (about 10-12 MB instead of
about 40): they unpack themselves in memory when they start, which takes a fraction of a second
and about 40 MB of RAM while running. The Windows and macOS binaries are not packed (UPX can't
pack macOS binaries, and antivirus tools often flag packed Windows ones).

The first time, the browser opens a short setup:

1. **Sign-in:** create the admin account (or turn sign-in off when an authenticating reverse proxy
   sits in front).
2. **Storage:** downloads folder, streaming cache folder and cache size, with free space shown.
3. **Network:** optionally pick your VPN's interface from a list to keep all torrent traffic on it.

TorrFlix writes these to `torrflix.toml` (in your OS config dir, or the `--config` path) and
restarts itself; until then the torrent client stays off. Then go to **Settings -> Search** and
enter your Prowlarr URL and API key. Everything else is optional.

### Start on boot

Run TorrFlix in the background so it starts with the machine and restarts if it stops. Pick your OS:

<details>
<summary><b>Linux (systemd)</b>: Debian, Ubuntu, Fedora, Arch, Raspberry Pi OS, …</summary>

<br>

TorrFlix installs its own systemd unit. It runs as a dedicated user and keeps its config and
database in that user's home, `/var/lib/torrflix`.

```sh
# 1. Put the binary where it will live; the service runs it from this path.
sudo install -m 755 torrflix_linux_amd64 /usr/local/bin/torrflix     # or torrflix_linux_arm64

# 2. Create a system user to run it.
sudo useradd --system --create-home --home-dir /var/lib/torrflix --shell /usr/sbin/nologin torrflix

# 3. Install the service (enabled at boot) and start it.
sudo torrflix service install --user torrflix --config /var/lib/torrflix/torrflix.toml
sudo torrflix service start
```

Then open `http://<server-ip>:8470` for the first-run setup. If a firewall is on, allow the port
(for example `sudo ufw allow 8470/tcp`).

**Downloads folder.** The service user has to be able to write to it. The default is
`/var/lib/torrflix/Downloads/TorrFlix`. To use another disk, create the folder and hand it to the
service user *before* picking it in setup:

```sh
sudo mkdir -p /srv/media/torrflix && sudo chown torrflix: /srv/media/torrflix
```

For a folder another app shares (Jellyfin, Plex, Samba, …), add `torrflix` to that folder's group
instead: `sudo usermod -aG media torrflix`. The group also needs write access.

**Everyday commands**

| | |
| --- | --- |
| Logs | `journalctl -u torrflix -f` |
| Status | `systemctl status torrflix` |
| Stop / start / restart | `sudo torrflix service stop` (or `start`, `restart`) |
| Upgrade | `curl -fLo /tmp/torrflix https://github.com/MarcL01/TorrFlix/releases/latest/download/torrflix_linux_amd64 && sudo install -m 755 /tmp/torrflix /usr/local/bin/torrflix && sudo systemctl restart torrflix && torrflix version` (`_arm64` on ARM) |
| Remove | `sudo torrflix service stop && sudo torrflix service uninstall` (your files in `/var/lib/torrflix` stay) |

**Good to know**

- The unit is `/etc/systemd/system/torrflix.service`. It starts after the network is online and
  restarts TorrFlix if it exits.
- The unit grants `CAP_NET_RAW`, so binding torrent traffic to a VPN interface works without root.
  The interface doesn't have to be up at boot: TorrFlix waits for it.
- Environment overrides (`TORRFLIX_LISTEN=127.0.0.1:8470`, …) can go in `/etc/sysconfig/torrflix`,
  one `KEY=value` per line. The unit reads that file if it exists, even on Debian/Ubuntu. Restart
  after editing it.
- To change the unit's flags, `uninstall` and `install` again; editing the unit by hand also works.
- MKV files whose video and audio your device can decode play without ffmpeg: TorrFlix
  repackages them as HLS itself, keeping the original audio (5.1 included) and the embedded
  subtitles. That covers H.264 MKVs in any browser, and HEVC with Dolby Digital (Plus) on
  iPhone, iPad, Safari and Apple TV over AirPlay.
- Optional: install `ffmpeg` (`sudo apt install ffmpeg`) for the rest: video the device can't
  decode, like x265/HEVC in Firefox or most Linux browsers, is converted to H.264 while you watch,
  and audio it can't play (DTS, TrueHD) is converted to AAC. Converting video takes real CPU: a
  recent x86 handles 1080p easily, a Raspberry Pi doesn't. Restart TorrFlix after installing it.
- With an NVIDIA GPU (GTX 10-series or newer), video is converted on it instead: TorrFlix tests
  NVENC when it starts and uses it when it works, keeping decoding and resizing on the GPU too, so
  even 4K HEVC costs the CPU next to nothing. It needs the NVIDIA driver and an ffmpeg built with
  NVENC (Ubuntu's and Debian's packages are; so are the static builds from BtbN and gyan.dev).
  Settings → Server shows which encoder is in use. If the GPU is busy (consumer cards run a
  limited number of encodes at once) or can't decode a file, that conversion falls back to the CPU.
  VirtualBox can't pass a GPU through to a VM: run TorrFlix on the host, in a container with
  the NVIDIA Container Toolkit, or in a VM under Proxmox/KVM with PCIe passthrough.

</details>

<details>
<summary><b>macOS (launchd)</b></summary>

<br>

TorrFlix installs a LaunchAgent that starts when you log in and runs as you, with your usual
config and folders.

```sh
mkdir -p ~/Applications/TorrFlix
mv torrflix_macos_arm64 ~/Applications/TorrFlix/torrflix           # Intel: torrflix_macos_amd64
chmod +x ~/Applications/TorrFlix/torrflix
xattr -d com.apple.quarantine ~/Applications/TorrFlix/torrflix     # downloaded binaries are quarantined
~/Applications/TorrFlix/torrflix service install                   # no sudo: runs as you, at login
~/Applications/TorrFlix/torrflix service start
```

Then open <http://localhost:8470>.

- **Logs:** `~/torrflix.err.log`.
- **Stop or remove:** `torrflix service stop` and `torrflix service uninstall` (full path as above).
- **Upgrade:** replace the binary, run `xattr -d` on it again, then `torrflix service restart`.
- **Start at boot without logging in:** install with `sudo … service install --user <you>`. That
  makes a LaunchDaemon instead, which logs to `/var/log/torrflix.err.log`.

</details>

<details>
<summary><b>Windows (Task Scheduler)</b></summary>

<br>

`torrflix service` isn't available on Windows. A scheduled task does the same job: it starts at
boot with no window, runs as your account, and restarts TorrFlix if it stops. In an **elevated**
PowerShell:

```powershell
$dir = "$env:LOCALAPPDATA\TorrFlix"
New-Item -ItemType Directory -Force $dir | Out-Null
Move-Item .\torrflix_windows_amd64.exe "$dir\torrflix.exe"    # ARM: torrflix_windows_arm64.exe
Unblock-File "$dir\torrflix.exe"
$exe = "$dir\torrflix.exe"

# Let other devices on your home network reach it (no prompt appears when it runs hidden).
New-NetFirewallRule -DisplayName "TorrFlix" -Direction Inbound -Program $exe -Action Allow -Profile Private

$task = New-ScheduledTask `
  -Action    (New-ScheduledTaskAction -Execute $exe -WorkingDirectory $dir) `
  -Trigger   (New-ScheduledTaskTrigger -AtStartup) `
  -Principal (New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType S4U) `
  -Settings  (New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 `
                -RestartInterval (New-TimeSpan -Minutes 1) -StartWhenAvailable `
                -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries)
Register-ScheduledTask -TaskName "TorrFlix" -InputObject $task
Start-ScheduledTask -TaskName "TorrFlix"
```

Then open <http://localhost:8470>.

- **Stop / start:** `Stop-ScheduledTask TorrFlix` / `Start-ScheduledTask TorrFlix`.
- **Upgrade:** stop the task, replace `torrflix.exe`, run `Unblock-File` on it, then start the task.
- **Remove:** `Unregister-ScheduledTask TorrFlix` and `Remove-NetFirewallRule -DisplayName TorrFlix`.
- **Logs:** the hidden task has no console. To watch logs, stop the task and run `torrflix.exe` in
  a terminal.
- **Network shares:** the hidden (S4U) task can't use your saved network-share logins, so keep the
  downloads folder on a local drive. Or open the task in Task Scheduler and switch it to "Run only
  when user is logged on".

</details>

### Profiles

Setup also creates the **owner profile**. Add more under **Settings -> Profiles** (up to 8), each with an
avatar (one of 24 characters, or your initial on a colour) and an optional 4-digit PIN. After signing in, everyone picks their profile from "Who's watching?".

- **Per profile:** Continue Watching and resume positions.
- **Shared:** the download library, the streaming cache and all server settings.
- **Owner only:** Prowlarr, indexers, metadata keys, adding/removing profiles and deleting downloads.
  Other profiles can browse, play, download, pause and resume, and edit their own name, colour and PIN.

PINs keep household members out of each other's profiles; they are not a security boundary for the server
itself (anyone who can sign in can see the shared library). With `auth.disabled`, the proxy-authenticated
user lands on the same picker.

## Configuration

Config is TOML (`--config path`, `$TORRFLIX_CONFIG`, `./torrflix.toml`, then the OS config dir).
First-run setup creates it; see [`torrflix.example.toml`](torrflix.example.toml) for every key.
Restart TorrFlix after editing it. Every key can be overridden with an
environment variable `TORRFLIX_<SECTION>_<KEY>` (e.g. `TORRFLIX_TORRENT_INTERFACE=wg0`,
`TORRFLIX_LISTEN=127.0.0.1:8470`); setup shows those as locked.

| Key | Default | Meaning |
| --- | --- | --- |
| `listen` | `0.0.0.0:8470` | HTTP listen address |
| `public_address` | empty | External base URL for cast / m3u / external-player links; derived from the request when empty |
| `trusted_proxies` | loopback | CIDRs whose `X-Forwarded-*` headers are honoured. `X-Forwarded-For` is read from the right: the client is the nearest address that isn't a trusted proxy |
| `allowed_hosts` | empty | While `auth.disabled` is on or first-run setup is pending, TorrFlix only answers to IP addresses, `localhost`, single-label and local names (`*.local`, `*.lan`, `*.home.arpa`, `*.internal`, `*.ts.net`), this machine's host name and `public_address`; other host names get **421** (this blocks DNS-rebinding attacks from web pages). List any other name you open it by, e.g. `["flix.example.com", "*.example.net"]` (`TORRFLIX_ALLOWED_HOSTS=flix.example.com,*.example.net`) |
| `data_dir` | OS data dir | Database (`torrflix.bolt`), cached `.torrent` files and (by default) the streaming cache |
| `auth.disabled` | `false` | Disable login. Only behind an authenticating reverse proxy |
| `auth.session_ttl` | `720h` | Session lifetime |
| `torrent.interface` | empty | Bind **all** torrent traffic to this interface (VPN kill switch) |
| `torrent.downloads_dir` | `~/Downloads/TorrFlix` | Where downloads live |
| `torrent.cache_dir` | `<data_dir>/plays` | Streaming cache: what you watch without downloading, plus video converted for the browser (`.converted`): once a title starts, the whole file is converted into it as fast as the torrent delivers, so seeking and rewatching are served from disk |
| `torrent.plays_cache_max` | `20GiB` | Size cap for the streaming cache (oldest evicted first); converted video gets a quarter of it on top (at least 1 GiB), least recently watched dropped first. Removing something from the cache always deletes its data, and leftovers no torrent owns are swept away |
| `torrent.max_connections` | `200` | Peer connections per torrent |
| `torrent.download_rate_limit` | empty | e.g. `10MiB` (per second); empty = unlimited |
| `torrent.dht`, `torrent.pex` | `true` | Peer discovery |
| `ffmpeg.path` | empty | ffmpeg for files the device can't decode (video converted to H.264, audio to AAC); looked up on `PATH` when empty, with `ffprobe` next to it. Not needed for MKVs the device can decode |
| `ffmpeg.hwaccel` | `auto` | Encoder for converted video: `auto` uses an NVIDIA GPU (NVENC) when one passes a test at startup and the CPU otherwise; `nvenc` is the same but logs a warning when the GPU can't be used; `none` always uses the CPU |
| `ffmpeg.max_resolution` | `1080p` | Largest video TorrFlix converts to: `720p`, `1080p`, `1440p` or `2160p` (`4k`). Wider video is scaled down to it (by width, so widescreen films keep their shape). Lower converts faster and streams lighter, good for a CPU-only server; `1440p` suits a GPU. Video the device plays as-is isn't converted, so it isn't affected |

There is no inbound listen port: TorrFlix only makes outbound peer connections.

Prowlarr, TMDB and Trakt keys are stored in the database and set in the UI. Once saved they are
write-only: the UI shows a mask and a **Replace** button, and the API never returns them.

## Reverse proxy

Streaming and the event stream need response buffering off.

Caddy:

```
flix.example.com {
    reverse_proxy 127.0.0.1:8470 {
        flush_interval -1
    }
}
```

nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8470;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

Cloudflare Tunnel (`cloudflared` on the same machine; loopback is trusted by default):

```yaml
ingress:
  - hostname: flix.example.com
    service: http://127.0.0.1:8470
  - service: http_status:404
```

Point TorrFlix at Prowlarr's local address (`http://127.0.0.1:9696`), not a public tunnel
hostname: Prowlarr can take up to a minute fetching a release from a Cloudflare-protected
indexer, and Cloudflare gives up on a request after 100 seconds.

Keep the proxy address in `trusted_proxies` and set `public_address` if you use cast or
external players.

## VPN / network interface binding

Set `torrent.interface = "wg0"` (Linux/WireGuard), `"tun0"` (OpenVPN), `"utun4"` (macOS), or the
adapter name on Windows. Every torrent socket (peers, uTP, DHT, trackers, DNS for them) is pinned
to that interface. When it goes down, torrent traffic stops and resumes when it returns; there is
no fallback to the default route. Prowlarr and metadata requests are not torrent traffic and use
the normal route.

* **Linux**: `SO_BINDTODEVICE`. Needs `CAP_NET_RAW` (the [Linux service](#start-on-boot) grants it) or root.
  Verify with `ss -tunp | grep torrflix`.
* **macOS**: `IP_BOUND_IF`. Verify with `lsof -i -a -p $(pgrep torrflix)`.
* **Windows**: best effort (`IP_UNICAST_IF` plus binding the interface address). Verify with
  `netstat -ano | findstr <pid>`. Use a firewall rule for a hard guarantee.

## Development

Requirements: Go 1.27+, Node 24 (what CI uses) and pnpm (the version is pinned in `web/package.json`).

```sh
go run ./cmd/torrflix --config ./torrflix.toml   # backend on :8470
pnpm -C web install && pnpm -C web dev           # UI on :5173, proxies the API and stream routes
go run ./cmd/torrflix openapi > web/openapi.json && pnpm -C web gen:api   # after API changes
```

Builds use `CGO_ENABLED=0` and `-tags nosqlite,nowebtorrent` (the torrent library's optional SQLite
storage and WebTorrent's WebRTC stack are left out).
The database is one [bbolt](https://github.com/etcd-io/bbolt) file, `<data_dir>/torrflix.bolt`
([`internal/store`](internal/store)): JSON records, a bucket per kind. To change its layout, append a
step to `migrations` in `internal/store/db.go` (never edit one that shipped); the file is copied to
`torrflix.bolt.bak-v<N>` before an upgrade runs.

### CI, locally

Every CI step is a Go command in [`tools/ci`](tools/ci), so what passes on your machine passes on
GitHub:

```sh
go run ./tools/ci check     # everything CI runs: gofmt, vet, tests, OpenAPI drift, web lint + build, all cross-compiles
go run ./tools/ci test      # just the Go tests
go run ./tools/ci build     # release binaries + sha256sums.txt into dist/ (add --upx <path to upx> to pack Linux, as releases do)
```

### Releasing

Releases are cut from `main` by pushing a `v*` tag; the
[Release workflow](.github/workflows/release.yml) re-runs `check`, builds the six binaries,
attests them and publishes the GitHub Release with generated notes.

```sh
go run ./tools/ci release patch --dry-run   # show what would happen
go run ./tools/ci release patch             # or minor / major / v1.2.3 / v1.3.0-rc.1
```

`release` refuses unless the tree is clean, you're on `main` in sync with `origin`, and CI passed
on that commit; then it asks for confirmation, creates an annotated tag and pushes it.

### Repository security

The repo is public, so CI is locked down (applied with `go run ./tools/ci repo --apply`; run it
without `--apply` to see every setting):

- **Fork PRs never run unattended.** Workflows from anyone outside the repo wait for a maintainer
  to click *Approve and run*. They use `pull_request` (never `pull_request_target`), so even
  approved runs get a read-only token and no secrets.
- **Least privilege.** The default `GITHUB_TOKEN` is read-only; only the release job can write,
  and only for tags. Checkouts don't persist credentials.
- **Pinned actions.** Only GitHub's own actions and `pnpm/action-setup` are allowed, each pinned to
  a commit SHA (enforced by the repo); Dependabot keeps the pins current.
- **Protected `main`.** Changes land through a PR with passing `check` and `test` jobs; no
  force-pushes or deletion. Admins can bypass.
- **Protected release tags.** Only admins can create, move or delete `v*` tags.

## Contributing

PRs are welcome. Run `go run ./tools/ci check` before pushing. CI on a first-time
contributor's PR starts after a maintainer approves it. Report security issues privately via
**Security -> Report a vulnerability**.

## License

Licensed under either of

* Apache License, Version 2.0 ([LICENSE-APACHE](LICENSE-APACHE))
* MIT license ([LICENSE-MIT](LICENSE-MIT))

at your option.

### Contribution

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in
this project by you, as defined in the Apache-2.0 license, shall be dual licensed as above,
without any additional terms or conditions.
