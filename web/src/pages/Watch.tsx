import 'castable-video'
import { Button, Dropdown, Label, Spinner, toast } from '@heroui/react'
import { ArrowLeft, Copy, ExternalLink, FileVideo, MonitorPlay, Users, Zap } from 'lucide-react'
import {
  MediaAirplayButton,
  MediaCaptionsButton,
  MediaCastButton,
  MediaControlBar,
  MediaController,
  MediaFullscreenButton,
  MediaLoadingIndicator,
  MediaMuteButton,
  MediaPipButton,
  MediaPlayButton,
  MediaPlaybackRateButton,
  MediaSeekBackwardButton,
  MediaSeekForwardButton,
  MediaTimeDisplay,
  MediaTimeRange,
  MediaVolumeRange,
} from 'media-chrome/react'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { Artwork } from '@/components/Artwork'
import { ErrorState } from '@/components/States'
import { usePlayback, useSaveProgress, useTorrent } from '@/data/hooks'
import { useLiveEvents } from '@/data/live'
import type { Playback } from '@/data/types'
import { cn, pct, speed } from '@/lib/format'
import { attachMseStream, mseSupports, needsMse } from '@/lib/mse'
import { attachHlsJs, isHlsNetworkError, packagePath } from '@/lib/package'
import { attachRemuxClock, canPlayHls, remuxMime, remuxSrc, videoMode } from '@/lib/remux'
import { Marquee } from '@/components/Marquee'

const abs = (u: string) => new URL(u, window.location.origin).toString()

/**
 * External players reachable from the *client's* device — they can also cast to DLNA TVs.
 *
 * No `vlc://http://…` links: browsers parse "http" in there as the host and drop the
 * empty port, so VLC receives "http//…" and can't open it. Desktop VLC doesn't
 * register vlc:// anyway, so desktops get the .m3u playlist (VLC opens those);
 * iOS uses VLC's x-callback link, which carries the stream URL percent-encoded.
 */
function externalPlayers(p: Playback) {
  const url = abs(p.castUrl)
  const enc = encodeURIComponent(url)
  const ua = navigator.userAgent
  const isAndroid = /Android/i.test(ua)
  const isIOS = /iPhone|iPad|iPod/i.test(ua) || (/Macintosh/i.test(ua) && navigator.maxTouchPoints > 1)
  const isMac = /Macintosh/i.test(ua) && !isIOS
  const desktop = !isAndroid && !isIOS
  return [
    isAndroid && { id: 'vlc-android', label: 'VLC', href: `intent:${url}#Intent;package=org.videolan.vlc;type=video/*;end` },
    isIOS && { id: 'vlc-ios', label: 'VLC', href: `vlc-x-callback://x-callback-url/stream?url=${enc}` },
    (isIOS || isMac) && { id: 'infuse', label: 'Infuse', href: `infuse://x-callback-url/play?url=${enc}` },
    isMac && { id: 'iina', label: 'IINA', href: `iina://weblink?url=${enc}` },
    { id: 'm3u', label: desktop ? 'VLC (opens a .m3u playlist)' : 'Download playlist (.m3u)', href: abs(p.m3uUrl) },
  ].filter(Boolean) as { id: string; label: string; href: string }[]
}

function OpenInMenu({ p, className }: { p: Playback; className?: string }) {
  const players = useMemo(() => externalPlayers(p), [p])
  return (
    <Dropdown>
      <Button size="sm" variant="ghost" className={cn('text-white hover:bg-white/10', className)} aria-label="Open in external player">
        <ExternalLink className="size-4" />
        <span className="hidden sm:inline">Open in…</span>
      </Button>
      <Dropdown.Popover placement="top end" className="min-w-60">
        <Dropdown.Menu
          onAction={async (k) => {
            if (k === 'copy') {
              await navigator.clipboard.writeText(abs(p.castUrl))
              toast('Stream link copied', { description: 'Valid for 12 hours. Paste it into any player.', variant: 'success' })
              return
            }
            const t = players.find((x) => x.id === k)
            if (t) window.location.href = t.href
          }}
        >
          {players.map((x) => (
            <Dropdown.Item key={x.id} id={x.id} textValue={x.label}>
              {x.id === 'm3u' ? <FileVideo className="size-4" /> : <MonitorPlay className="size-4" />}
              <Label>{x.label}</Label>
            </Dropdown.Item>
          ))}
          <Dropdown.Item id="copy" textValue="Copy stream link">
            <Copy className="size-4" />
            <Label>Copy stream link</Label>
          </Dropdown.Item>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  )
}

function Unplayable({ p, reason }: { p: Playback; reason: string }) {
  const players = externalPlayers(p)
  return (
    <div className="absolute inset-0 z-20 grid place-items-center bg-black/80 p-6 backdrop-blur-sm">
      <div className="max-w-md space-y-5 text-center">
        <FileVideo className="mx-auto size-10 text-muted" />
        <div className="space-y-2">
          <h2 className="text-xl font-bold">This one plays better in a real player</h2>
          <p className="text-sm leading-relaxed text-muted">{reason}</p>
        </div>
        <div className="flex flex-wrap justify-center gap-2">
          {players.map((x) => (
            <a key={x.id} href={x.href} className="rounded-lg bg-white px-4 py-2 text-sm font-bold text-black transition hover:bg-white/80">
              {x.label}
            </a>
          ))}
        </div>
        <p className="text-xs text-muted">VLC can also cast to DLNA / smart TVs on your network.</p>
      </div>
    </div>
  )
}

/** hls.js plays through MediaSource; H.264 there is the baseline. */
const hlsJsOk = () => typeof window.MediaSource !== 'undefined' && MediaSource.isTypeSupported('video/mp4; codecs="avc1.42E01E"')

export default function WatchPage() {
  const params = useParams()
  const torrentId = Number(params.torrentId)
  const fileIndex = Number(params.fileIndex)
  const navigate = useNavigate()
  const pb = usePlayback(torrentId, fileIndex)
  const [waiting, setWaiting] = useState(true)
  // The swarm stats shown while it buffers: live peers and speed, and the file's share polled.
  useLiveEvents()
  const torrent = useTorrent(torrentId, waiting ? 2000 : false)
  const save = useSaveProgress()
  const videoRef = useRef<HTMLVideoElement | null>(null)
  const [failed, setFailed] = useState(false)
  const lastSave = useRef(0)
  const lastSample = useRef<{ positionSec: number; durationSec: number } | null>(null)

  // ?from=start (the title page's "Start over") ignores the saved position.
  const [search] = useSearchParams()
  const fromStart = search.get('from') === 'start'
  const p = useMemo(() => (pb.data && fromStart ? { ...pb.data, resumeAt: undefined } : pb.data), [pb.data, fromStart])
  const [webkit] = useState(needsMse)
  // Files the browser can't open, but whose codecs it decodes (an MKV of H.264,
  // or HEVC on Apple devices), are repackaged as HLS without ffmpeg: native on
  // Safari/iOS, hls.js elsewhere. Full timeline, seeking, original audio.
  const [pkgFailed, setPkgFailed] = useState(false)
  const pkg = useMemo(() => (p && !p.browserPlayable && !pkgFailed ? packagePath(p, webkit) : undefined), [p, webkit, pkgFailed])
  // The rest go through ffmpeg, preferably as HLS: a VOD playlist of segments
  // with the whole timeline, natively on Safari/iOS (AirPlay too) and through
  // hls.js elsewhere. A seek keeps the picture until the new part is ready,
  // what loaded stays buffered, and the server keeps converted segments, so
  // going back is instant. Without HLS it is the live remux:
  //  - MSE (Safari/iOS): the live stream fed through a MediaSource.
  //  - a plain live stream (other browsers).
  // Those show the whole timeline when the duration is known and seek by
  // restarting the remux at `start` (see attachRemuxClock).
  const remux = !!p && !p.browserPlayable && !pkg && !!p.remuxUrl
  const [hlsFailed, setHlsFailed] = useState(false)
  const hlsWay = !remux || !p?.hlsUrl || hlsFailed ? undefined : webkit ? (canPlayHls() ? 'native' : undefined) : hlsJsOk() ? 'hlsjs' : undefined
  const [forceH264, setForceH264] = useState(false)
  const mode = remux ? (forceH264 ? 'h264' : videoMode(p, hlsWay === 'native' ? undefined : webkit || hlsWay ? mseSupports : undefined)) : undefined
  const viaHls = !!hlsWay && (mode === 'h264' || !!p?.hlsCopy)
  const viaHlsJs = viaHls && hlsWay === 'hlsjs'
  const viaMse = remux && webkit && !viaHls
  const clocked = remux && !viaHls && !!p.durationSec
  const [seekTo, setSeekTo] = useState<number | null>(null)
  const start = clocked ? (seekTo ?? (p.resumeAt && p.resumeAt < p.durationSec! - 30 ? p.resumeAt : 0)) : 0
  const src = !p
    ? undefined
    : p.browserPlayable
      ? p.streamUrl
      : pkg
        ? p.packageUrl
        : viaHls
          ? `${p.hlsUrl}${mode}/index.m3u8`
          : mode && remuxSrc(p, mode, start, { aac: viaMse })
  const pendingSeek = useRef<number | null>(null)
  const offset = useRef(0)
  const keepPaused = useRef(false)
  const resumed = useRef(false)
  const fallback = useRef<(e?: unknown) => boolean>(() => false)
  useLayoutEffect(() => {
    offset.current = start
    fallback.current = (e) => {
      if (pkg) {
        // The device turned the original codecs down after all: try ffmpeg.
        const t = videoRef.current?.currentTime || null
        pendingSeek.current = t
        setSeekTo(t)
        setPkgFailed(true)
        return true
      }
      if (!remux) return false
      const t = videoRef.current?.currentTime ?? start
      if (viaHls && (mode === 'h264' || isHlsNetworkError(e))) {
        // The server's HLS doesn't load: fall back to the live remux (clocked,
        // as HLS is only offered when the duration is known).
        setSeekTo(t)
        setHlsFailed(true)
        return true
      }
      if (mode === 'h264') return false
      // Copied video the browser turned down after all: convert it instead.
      if (clocked) setSeekTo(t)
      else pendingSeek.current = t
      setForceH264(true)
      return true
    }
  })

  useEffect(() => {
    const v = videoRef.current
    if (!v || !clocked) return
    return attachRemuxClock(v, p.durationSec!, () => offset.current, (t) => {
      keepPaused.current = v.paused
      offset.current = t
      setSeekTo(t)
    })
  }, [p, clocked])

  useEffect(() => {
    const v = videoRef.current
    if (!v || !src || !(pkg === 'hlsjs' || viaHlsJs)) return
    // Load from where playback starts, not from the beginning and then jump.
    const at = pendingSeek.current ?? (!resumed.current && p?.resumeAt && p.durationSec && p.resumeAt < p.durationSec - 30 ? p.resumeAt : undefined)
    return attachHlsJs(v, src, (e) => fallback.current(e) || setFailed(true), { converted: viaHlsJs, startPosition: at })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pkg, viaHlsJs, src])

  useEffect(() => {
    const v = videoRef.current
    if (!v || !viaMse || !src || !mode || !p) return
    return attachMseStream(v, src, remuxMime(p, mode), () => fallback.current() || setFailed(true))
  }, [p, viaMse, src, mode])

  useEffect(() => {
    const v = videoRef.current
    if (!v || !p) return
    lastSample.current = null // a new file (or player) starts with no reading
    // Where playback is. The length is the file's own (header or ffprobe) when the
    // server knows it: a converted stream's element only knows how much has loaded
    // so far, which made a few minutes in look like the end. A conversion of
    // unknown length saves 0: it resumes, but never counts as finished.
    const sample = () => {
      const pos = v.currentTime
      if (!Number.isFinite(pos)) return null
      let dur = p.durationSec && p.durationSec > 0 ? p.durationSec : 0
      if (!dur && !remux) {
        if (!v.duration || !Number.isFinite(v.duration)) return null
        dur = v.duration
      }
      return { positionSec: dur ? Math.min(pos, dur) : pos, durationSec: dur }
    }
    const send = (s: { positionSec: number; durationSec: number } | null, force: boolean) => {
      if (!s) return
      const now = Date.now()
      if (!force && now - lastSave.current < 10_000) return
      lastSave.current = now
      save.mutate({ torrentId, fileIndex, ...s })
    }
    const report = (force = false) => {
      const s = sample()
      if (s) lastSample.current = s
      send(s, force)
    }
    const onMeta = () => {
      // A clocked remux already starts at the resume point.
      if (pendingSeek.current != null && !clocked) v.currentTime = pendingSeek.current
      else if (!resumed.current && !clocked && p.resumeAt && p.resumeAt < v.duration - 30) v.currentTime = p.resumeAt
      pendingSeek.current = null
      resumed.current = true
      if (keepPaused.current) v.pause()
      else v.play().catch(() => {})
      keepPaused.current = false
    }
    const onTime = () => report()
    const onPause = () => report(true)
    const onWait = () => setWaiting(true)
    const onPlaying = () => setWaiting(false)
    const onErr = () => fallback.current() || setFailed(true)
    v.addEventListener('loadedmetadata', onMeta)
    v.addEventListener('timeupdate', onTime)
    v.addEventListener('pause', onPause)
    v.addEventListener('waiting', onWait)
    v.addEventListener('playing', onPlaying)
    v.addEventListener('error', onErr)
    window.addEventListener('pagehide', onPause)
    return () => {
      // Leaving: the stream, hls.js or the remux clock may already be torn down
      // (their effects clean up first), so the element's numbers aren't the
      // film's any more. Save the last reading taken while playing instead.
      send(lastSample.current, true)
      v.removeEventListener('loadedmetadata', onMeta)
      v.removeEventListener('timeupdate', onTime)
      v.removeEventListener('pause', onPause)
      v.removeEventListener('waiting', onWait)
      v.removeEventListener('playing', onPlaying)
      v.removeEventListener('error', onErr)
      window.removeEventListener('pagehide', onPause)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [p, clocked, remux, torrentId, fileIndex])

  // The seek bar shows every buffered stretch, not only the one under the
  // playhead (all media-chrome draws), so what loaded ahead stays visible after
  // jumping back. index.css paints --tf-buffered over the whole track.
  useEffect(() => {
    const v = videoRef.current
    const bar = v?.closest('media-controller')?.querySelector<HTMLElement>('media-time-range')
    if (!v || !bar || !p) return
    let queued = false
    const draw = () => {
      queued = false
      const d = p.durationSec || v.duration
      if (!d || !Number.isFinite(d)) return
      const b = v.buffered
      const stops: string[] = []
      for (let i = 0; i < b.length; i++) {
        const from = ((b.start(i) / d) * 100).toFixed(2)
        const to = ((Math.min(b.end(i), d) / d) * 100).toFixed(2)
        stops.push(`transparent ${from}%, var(--media-time-range-buffered-color) ${from}% ${to}%, transparent ${to}%`)
      }
      bar.style.setProperty('--tf-buffered', stops.length ? `linear-gradient(to right, ${stops.join(', ')})` : 'none')
    }
    const later = () => {
      if (queued) return
      queued = true
      requestAnimationFrame(draw)
    }
    const events = ['progress', 'timeupdate', 'seeking', 'durationchange', 'emptied']
    events.forEach((e) => v.addEventListener(e, later))
    draw()
    return () => events.forEach((e) => v.removeEventListener(e, later))
  }, [p])

  if (pb.error) return <ErrorState className="pt-40" error={pb.error} onRetry={() => pb.refetch()} />

  const t = torrent.data
  const file = t?.files.find((f) => f.index === fileIndex)

  return (
    <div className="fixed inset-0 bg-black">
      {!p ? (
        <div className="grid size-full place-items-center">
          <div className="flex flex-col items-center gap-4 text-center">
            <Spinner size="xl" color="accent" />
            <p className="text-sm text-muted">Connecting to peers…</p>
          </div>
        </div>
      ) : (
        <MediaController autohide="3" className="size-full" defaultSubtitles>
          <castable-video
            slot="media"
            ref={videoRef}
            src={viaMse || pkg === 'hlsjs' || viaHlsJs ? undefined : src}
            cast-src={abs(p.castUrl)}
            cast-content-type={p.mime}
            poster={p.background}
            playsInline
            autoPlay
            preload="auto"
          >
            {p.subtitles.map((s, i) => (
              <track
                key={s.url}
                kind="subtitles"
                src={start > 0 ? `${s.url}?shift=${start.toFixed(3)}` : s.url}
                label={s.label}
                srcLang={s.lang}
                default={i === 0}
              />
            ))}
          </castable-video>

          {/* Top chrome */}
          <div slot="top-chrome" className="flex w-full items-center gap-3 bg-gradient-to-b from-black/80 to-transparent px-[max(1rem,env(safe-area-inset-left))] pb-10 pt-[calc(1rem+env(safe-area-inset-top))] sm:px-8">
            <Button isIconOnly variant="ghost" aria-label="Back" className="text-white hover:bg-white/10" onPress={() => navigate(-1)}>
              <ArrowLeft className="size-6" />
            </Button>
            <div className="min-w-0">
              <Marquee className="text-lg font-bold text-white sm:text-xl">{p.title}</Marquee>
              {file && <Marquee className="text-xs text-white/55">{file.name}</Marquee>}
            </div>
          </div>

          {/* Center: buffering with live swarm stats */}
          <div slot="centered-chrome" className="pointer-events-none flex flex-col items-center gap-3">
            <MediaLoadingIndicator noAutohide />
            {waiting && t && t.status !== 'completed' && (
              <div className="flex items-center gap-4 rounded-full bg-black/60 px-4 py-1.5 text-xs font-medium text-white/85 backdrop-blur">
                <span className="inline-flex items-center gap-1">
                  <Users className="size-3.5" /> {t.peers} peers
                </span>
                <span className="inline-flex items-center gap-1">
                  <Zap className="size-3.5" /> {speed(t.downRate)}
                </span>
                {file && <span>{pct(file.bytesCompleted / Math.max(1, file.size))} cached</span>}
              </div>
            )}
          </div>

          {/* Bottom chrome */}
          <div className="w-full bg-gradient-to-t from-black/90 via-black/50 to-transparent px-[max(0.5rem,env(safe-area-inset-left))] pb-[calc(0.5rem+env(safe-area-inset-bottom))] pt-16 sm:px-6 sm:pb-[calc(1rem+env(safe-area-inset-bottom))]">
            <MediaControlBar className="w-full">
              <MediaTimeRange className="h-6 flex-1" />
              <MediaTimeDisplay showDuration remaining className="text-sm tabular-nums" />
            </MediaControlBar>
            <MediaControlBar className="w-full items-center">
              <MediaPlayButton className="size-12 p-2" />
              <MediaSeekBackwardButton seekOffset={10} className="hidden size-11 p-2 sm:inline-flex" />
              <MediaSeekForwardButton seekOffset={10} className="hidden size-11 p-2 sm:inline-flex" />
              {/* Phones: hardware volume keys; keep the bar to essentials. */}
              <MediaMuteButton className="hidden size-11 p-2 sm:inline-flex" />
              <MediaVolumeRange className="hidden w-24 sm:flex" />
              <span className="flex-1" />
              <OpenInMenu p={p} className="mr-1" />
              <MediaCaptionsButton className="size-11 p-2" />
              <MediaPlaybackRateButton rates={[0.75, 1, 1.25, 1.5]} className="hidden size-11 p-2 text-sm sm:inline-flex" />
              <MediaAirplayButton className="size-11 p-2" />
              <MediaCastButton className="size-11 p-2" />
              <MediaPipButton className="hidden size-11 p-2 sm:inline-flex" />
              <MediaFullscreenButton className="size-11 p-2" />
            </MediaControlBar>
          </div>
        </MediaController>
      )}

      {p && !src && (
        <>
          <Artwork src={p.background} alt="" className="absolute inset-0 size-full opacity-30" />
          <Unplayable
            p={p}
            reason="This device can’t decode this file’s video or audio (often HEVC, DTS or TrueHD) and ffmpeg isn’t available on the server to convert it."
          />
        </>
      )}
      {p && src && failed && (
        <Unplayable p={p} reason="Playback failed in the browser — the codec is probably unsupported. Open it in an external player instead." />
      )}
    </div>
  )
}
