import { Clapperboard, Maximize2, Pause, Play, RotateCcw, Volume2, VolumeX, X } from 'lucide-react'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { cn } from '@/lib/format'
import { useAutoplayTrailers } from '@/lib/trailer'

const ORIGIN = 'https://www.youtube-nocookie.com'
// YouTube shows its own pause button, title and logo for the first seconds of
// an autoplay (until they auto-hide), so the trailer stays hidden until then.
const REVEAL_AT = 3.6

/** loading → playing → ended; `failed` when no trailer would play (blocked, removed, region-locked). */
export type TrailerPhase = 'loading' | 'playing' | 'ended' | 'failed'

/* Hover previews pause the billboard behind them, so only one trailer plays. */
let previews = 0
const previewSubs = new Set<() => void>()
export function previewOpened(open: boolean) {
  previews += open ? 1 : -1
  previewSubs.forEach((f) => f())
}
const usePreviewOpen = () =>
  useSyncExternalStore(
    (f) => (previewSubs.add(f), () => void previewSubs.delete(f)),
    () => previews > 0,
  )

/** Where a trailer is: which of its videos, how many seconds in. */
export type TrailerPos = { id: string; t: number }
type PlayerRequest = { ids: string[]; start?: TrailerPos; title?: string }

/* The full trailer player: one for the whole app (see TrailerPlayerHost). */
let player: PlayerRequest | null = null
const playerSubs = new Set<() => void>()
/** Opens the trailer full screen with YouTube's own controls (null closes it). */
export function openTrailerPlayer(r: PlayerRequest | null) {
  player = r
  playerSubs.forEach((f) => f())
}
const useTrailerPlayer = () =>
  useSyncExternalStore(
    (f) => (playerSubs.add(f), () => void playerSubs.delete(f)),
    () => player,
  )

/**
 * A YouTube trailer as a moving backdrop: no YouTube controls, title bar or
 * logo (cropped off, and only revealed once YouTube hides its own overlay),
 * clicks pass through. It fades back out a few seconds before the end, so YouTube's end
 * screen never shows; ids that won't play are skipped. Paused while scrolled
 * away or in a hidden tab.
 */
export function Trailer({
  ids,
  muted,
  paused,
  immersive,
  onPhase,
  onActive,
  onTime,
  className,
}: {
  ids: string[]
  muted: boolean
  paused?: boolean
  /** Fill the whole screen over the page (Netflix TV's idle mode). It takes the clicks, so the first one only wakes the page. */
  immersive?: boolean
  onPhase?: (p: TrailerPhase) => void
  /** Whether it is playing on screen right now (not paused, scrolled away or hidden). */
  onActive?: (active: boolean) => void
  onTime?: (pos: TrailerPos) => void
  className?: string
}) {
  const [idx, setIdx] = useState(0)
  const [phase, setPhase] = useState<TrailerPhase>('loading')
  const [ready, setReady] = useState(false)
  const frame = useRef<HTMLIFrameElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(true)
  const id = ids[idx]
  // The embed starts muted or not as asked when it loads; later changes are commands.
  const mutedRef = useRef(muted)
  mutedRef.current = muted
  const onPhaseRef = useRef(onPhase)
  onPhaseRef.current = onPhase
  const onTimeRef = useRef(onTime)
  onTimeRef.current = onTime
  const onActiveRef = useRef(onActive)
  onActiveRef.current = onActive
  useEffect(() => onPhaseRef.current?.(phase), [phase])

  const send = (func: string, args: unknown[] = []) =>
    frame.current?.contentWindow?.postMessage(JSON.stringify({ event: 'command', func, args, id: 1, channel: 'widget' }), ORIGIN)

  useEffect(() => {
    if (!id) return
    setPhase('loading')
    setReady(false)
    let heard = false
    let done = false
    let duration = 0
    let started = false
    const playing = { v: false }
    const next = () => {
      if (done) return
      done = true
      if (idx + 1 < ids.length) setIdx(idx + 1)
      else setPhase('failed')
    }
    const finish = () => {
      if (done) return
      done = true
      setPhase('ended')
      send('pauseVideo')
    }
    const onMsg = (e: MessageEvent) => {
      if (!frame.current || e.source !== frame.current.contentWindow) return
      let m: { event?: string; info?: unknown }
      try {
        m = typeof e.data === 'string' ? JSON.parse(e.data) : e.data
      } catch {
        return
      }
      if (!heard) {
        heard = true
        send('addEventListener', ['onStateChange'])
        send('addEventListener', ['onError'])
        setReady(true)
      }
      if (m.event === 'onError') return next()
      const info = (m.info ?? {}) as { playerState?: number; currentTime?: number; duration?: number }
      const state = m.event === 'onStateChange' ? (m.info as number) : info.playerState
      if (info.duration) duration = info.duration
      if (info.currentTime != null) onTimeRef.current?.({ id, t: info.currentTime })
      if (state === 1) started = true
      if (started && !playing.v && (info.currentTime ?? 0) >= REVEAL_AT) {
        playing.v = true
        setPhase('playing')
      }
      if (state === 0) finish()
      // YouTube's end screen covers the last seconds: leave before it.
      if (duration > 10 && info.currentTime != null && info.currentTime > duration - 3) finish()
    }
    window.addEventListener('message', onMsg)
    // The player only reports to a page that says it is listening.
    const hello = setInterval(() => {
      if (heard) return clearInterval(hello)
      frame.current?.contentWindow?.postMessage(JSON.stringify({ event: 'listening', id: 1, channel: 'widget' }), ORIGIN)
    }, 250)
    // Autoplay blocked, or stuck: try the next one, else stay on the backdrop.
    const giveUp = setTimeout(() => !playing.v && next(), 20_000)
    return () => {
      window.removeEventListener('message', onMsg)
      clearInterval(hello)
      clearTimeout(giveUp)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id])

  useEffect(() => {
    if (!ready) return
    if (muted) send('mute')
    else {
      send('unMute')
      send('setVolume', [100])
    }
  }, [muted, ready])

  useEffect(() => {
    const el = box.current
    if (!el) return
    const io = new IntersectionObserver(([e]) => setVisible(e.intersectionRatio > 0.25), { threshold: [0, 0.25, 0.5] })
    io.observe(el)
    const vis = () => setVisible(document.visibilityState === 'visible' && el.getBoundingClientRect().bottom > 0)
    document.addEventListener('visibilitychange', vis)
    return () => {
      io.disconnect()
      document.removeEventListener('visibilitychange', vis)
    }
  }, [])
  // Only on a change: a needless playVideo makes YouTube flash its play/pause sign.
  const hold = paused || !visible
  const held = useRef(false)
  useEffect(() => {
    if (!ready || phase !== 'playing' || hold === held.current) return
    held.current = hold
    send(hold ? 'pauseVideo' : 'playVideo')
  }, [hold, ready, phase])
  const active = phase === 'playing' && !hold
  useEffect(() => onActiveRef.current?.(active), [active])

  if (!id) return null
  const params = new URLSearchParams({
    autoplay: '1',
    mute: mutedRef.current ? '1' : '0',
    controls: '0',
    disablekb: '1',
    fs: '0',
    iv_load_policy: '3',
    cc_load_policy: '0',
    playsinline: '1',
    rel: '0',
    enablejsapi: '1',
    origin: window.location.origin,
  })
  // Cover the box at 16:9, then a little more (YouTube's overlays have a fixed size, so partly
  // in pixels) so its title bar and logo fall outside it. Full screen it fits the screen
  // instead (a phone held upright would otherwise show a sliver).
  const h = `calc(${immersive ? 'min' : 'max'}(100cqh, 56.25cqw) * 1.2 + 48px)`
  return (
    <div
      ref={box}
      aria-hidden
      className={cn(
        'overflow-hidden [container-type:size] transition-opacity duration-1000',
        immersive ? 'fixed inset-0 z-[70] cursor-none bg-black animate-[trailer-in_700ms_ease-out_both]' : 'pointer-events-none absolute inset-0',
        phase === 'playing' && !hold ? 'opacity-100' : 'opacity-0',
        className,
      )}
    >
      <iframe
        ref={frame}
        key={id}
        title="Trailer"
        src={`${ORIGIN}/embed/${id}?${params}`}
        allow="autoplay; encrypted-media; picture-in-picture"
        referrerPolicy="strict-origin-when-cross-origin"
        tabIndex={-1}
        style={{ height: h, width: `calc(${h} * 16 / 9)` }}
        className="pointer-events-none absolute left-1/2 top-1/2 max-w-none -translate-x-1/2 -translate-y-1/2 border-0"
      />
    </div>
  )
}

/** Mount once: shows the trailer opened with openTrailerPlayer. */
export function TrailerPlayerHost() {
  const req = useTrailerPlayer()
  return req ? <TrailerPlayer req={req} onClose={() => openTrailerPlayer(null)} /> : null
}

/** The trailer full screen, with sound and YouTube's own controls (pause, seek, captions, volume). */
function TrailerPlayer({ req, onClose }: { req: PlayerRequest; onClose: () => void }) {
  const close = useRef<HTMLButtonElement>(null)
  const id = req.start?.id ?? req.ids[0]
  useEffect(() => {
    close.current?.focus()
    const key = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', key)
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', key)
      document.body.style.overflow = overflow
    }
  }, [onClose])
  const params = new URLSearchParams({
    autoplay: '1',
    controls: '1',
    fs: '1',
    iv_load_policy: '3',
    playsinline: '1',
    rel: '0',
    start: String(Math.floor(req.start?.t ?? 0)),
    origin: window.location.origin,
  })
  return createPortal(
    <div
      role="dialog"
      aria-modal
      aria-label={req.title ? `Trailer: ${req.title}` : 'Trailer'}
      className="fixed inset-0 z-[80] flex flex-col bg-black pb-[env(safe-area-inset-bottom)] animate-[trailer-in_250ms_ease-out_both]"
    >
      <div className="flex h-16 shrink-0 items-center gap-3 pl-[max(1rem,env(safe-area-inset-left))] pr-[max(1rem,env(safe-area-inset-right))] pt-[env(safe-area-inset-top)]">
        <p className="min-w-0 flex-1 truncate text-base font-semibold text-white/90">{req.title ? `${req.title} · Trailer` : 'Trailer'}</p>
        <button
          ref={close}
          type="button"
          aria-label="Close trailer"
          title="Close (Esc)"
          onClick={onClose}
          className="grid size-11 shrink-0 place-items-center rounded-full text-white transition hover:bg-white/15 focus-visible:outline-2 focus-visible:outline-white"
        >
          <X className="size-6" />
        </button>
      </div>
      <div className="grid min-h-0 flex-1 place-items-center">
        <iframe
          key={id}
          title={req.title ? `${req.title} trailer` : 'Trailer'}
          src={`${ORIGIN}/embed/${id}?${params}`}
          allow="autoplay; encrypted-media; picture-in-picture; fullscreen"
          allowFullScreen
          referrerPolicy="strict-origin-when-cross-origin"
          className="aspect-video w-[min(100vw,calc((100dvh-4rem-env(safe-area-inset-top)-env(safe-area-inset-bottom))*16/9))] border-0"
        />
      </div>
    </div>,
    document.body,
  )
}

/** The round outlined button Netflix puts at the billboard's edge. */
export function RoundButton({ label, onPress, children, className }: { label: string; onPress: () => void; children: ReactNode; className?: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onPress}
      className={cn(
        'grid size-10 shrink-0 place-items-center rounded-full border border-white/60 bg-black/30 text-white backdrop-blur-sm transition',
        'hover:border-white hover:bg-white/15 focus-visible:outline-2 focus-visible:outline-white sm:size-11',
        className,
      )}
    >
      {children}
    </button>
  )
}

// Left alone this long while its trailer plays, a hero goes full screen (as Netflix on a TV).
const IMMERSE_AFTER = 10_000
const WAKE_EVENTS = ['pointermove', 'pointerdown', 'keydown', 'wheel', 'touchstart', 'scroll'] as const

/**
 * The trailer behind a hero (Home billboard, title page): the backdrop shows
 * first, then the muted trailer fades in over it. `layer` goes right above the
 * backdrop image, `controls` wherever the pause / mute / full-screen buttons
 * belong. Left alone for a while, the trailer fills the screen until the
 * mouse, a key, a tap or the wheel brings the page back. With autoplay off,
 * `controls` offers the trailer instead, in the full player.
 */
export function useHeroTrailer(
  ids: string[],
  { delay = 600, manual = false, title }: { delay?: number; manual?: boolean; title?: string } = {},
) {
  const auto = useAutoplayTrailers()
  const previewOpen = usePreviewOpen()
  const playerOpen = useTrailerPlayer() != null
  const [run, setRun] = useState(0)
  const [muted, setMuted] = useState(true)
  const [userPaused, setUserPaused] = useState(false)
  const [phase, setPhase] = useState<TrailerPhase | 'idle'>('idle')
  const [active, setActive] = useState(false)
  const [immersive, setImmersive] = useState(false)
  const pos = useRef<TrailerPos | undefined>(undefined)
  const key = ids.join(',')

  useEffect(() => {
    setRun(0)
    setPhase('idle')
    setMuted(true)
    setUserPaused(false)
    pos.current = undefined
    if (!auto || !key) return
    const t = setTimeout(() => setRun(1), delay)
    return () => clearTimeout(t)
  }, [auto, key, delay])

  // Idle while it plays on screen: full screen. Any activity wakes the page; that
  // first click or key press only wakes it (it would land on whatever is underneath).
  const immersed = useRef(false)
  immersed.current = immersive
  useEffect(() => {
    if (!active) {
      setImmersive(false)
      return
    }
    let timer = setTimeout(() => setImmersive(true), IMMERSE_AFTER)
    const wake = (e: Event) => {
      if (immersed.current && (e.type === 'pointerdown' || e.type === 'keydown')) {
        e.preventDefault()
        e.stopPropagation()
      }
      setImmersive(false)
      clearTimeout(timer)
      timer = setTimeout(() => setImmersive(true), IMMERSE_AFTER)
    }
    WAKE_EVENTS.forEach((t) => window.addEventListener(t, wake, { capture: true }))
    return () => {
      clearTimeout(timer)
      WAKE_EVENTS.forEach((t) => window.removeEventListener(t, wake, { capture: true }))
    }
  }, [active])

  const start = (withSound: boolean) => {
    setMuted(!withSound)
    setUserPaused(false)
    setPhase('loading')
    pos.current = undefined
    setRun((r) => r + 1)
  }
  const full = (from?: TrailerPos) => openTrailerPlayer({ ids, start: from, title })

  const layer = run > 0 && phase !== 'failed' && (
    <Trailer
      key={run}
      ids={ids}
      muted={muted}
      paused={previewOpen || playerOpen || userPaused}
      immersive={immersive}
      onPhase={setPhase}
      onActive={setActive}
      onTime={(p) => (pos.current = p)}
    />
  )
  const fullButton = (from?: TrailerPos) => (
    <RoundButton label="Watch the trailer full screen" onPress={() => full(from)}>
      <Maximize2 className="size-5" />
    </RoundButton>
  )
  let controls: ReactNode = null
  if (phase === 'playing')
    controls = (
      <div className="flex items-center gap-2">
        <RoundButton label={userPaused ? 'Play trailer' : 'Pause trailer'} onPress={() => setUserPaused((p) => !p)}>
          {userPaused ? <Play className="ml-0.5 size-5 fill-current" /> : <Pause className="size-5 fill-current" />}
        </RoundButton>
        <RoundButton label={muted ? 'Unmute trailer' : 'Mute trailer'} onPress={() => setMuted((m) => !m)}>
          {muted ? <VolumeX className="size-5" /> : <Volume2 className="size-5" />}
        </RoundButton>
        {fullButton(pos.current)}
      </div>
    )
  else if (phase === 'ended')
    controls = (
      <div className="flex items-center gap-2">
        <RoundButton label="Replay trailer" onPress={() => start(!muted)}>
          <RotateCcw className="size-5" />
        </RoundButton>
        {fullButton()}
      </div>
    )
  else if (manual && key && !auto && run === 0)
    controls = (
      <button
        type="button"
        onClick={() => full()}
        className="inline-flex h-10 items-center gap-2 rounded-full border border-white/60 bg-black/30 px-4 text-sm font-semibold text-white backdrop-blur-sm transition hover:border-white hover:bg-white/15"
      >
        <Clapperboard className="size-4" /> Trailer
      </button>
    )
  return { layer, controls, playing: phase === 'playing' && !userPaused }
}
