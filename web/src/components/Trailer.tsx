import { Clapperboard, RotateCcw, Volume2, VolumeX } from 'lucide-react'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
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
  onPhase,
  className,
}: {
  ids: string[]
  muted: boolean
  paused?: boolean
  onPhase?: (p: TrailerPhase) => void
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
  return (
    <div
      ref={box}
      aria-hidden
      className={cn(
        'pointer-events-none absolute inset-0 overflow-hidden [container-type:size] transition-opacity duration-1000',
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
        // Cover the box at 16:9, then a little more (YouTube's overlays have a fixed size,
        // so partly in pixels) so its title bar and logo fall outside it.
        style={{ height: 'calc(max(100cqh, 56.25cqw) * 1.2 + 48px)', width: 'calc((max(100cqh, 56.25cqw) * 1.2 + 48px) * 16 / 9)' }}
        className="absolute left-1/2 top-1/2 max-w-none -translate-x-1/2 -translate-y-1/2 border-0"
      />
    </div>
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

/**
 * The trailer behind a hero (Home billboard, title page): the backdrop shows
 * first, then the muted trailer fades in over it. `layer` goes right above the
 * backdrop image, `controls` wherever the mute / replay button belongs.
 * With autoplay off, `controls` offers the trailer instead (with sound).
 */
export function useHeroTrailer(ids: string[], { delay = 600, manual = false }: { delay?: number; manual?: boolean } = {}) {
  const auto = useAutoplayTrailers()
  const previewOpen = usePreviewOpen()
  const [run, setRun] = useState(0)
  const [muted, setMuted] = useState(true)
  const [phase, setPhase] = useState<TrailerPhase | 'idle'>('idle')
  const key = ids.join(',')

  useEffect(() => {
    setRun(0)
    setPhase('idle')
    setMuted(true)
    if (!auto || !key) return
    const t = setTimeout(() => setRun(1), delay)
    return () => clearTimeout(t)
  }, [auto, key, delay])

  const start = (withSound: boolean) => {
    setMuted(!withSound)
    setPhase('loading')
    setRun((r) => r + 1)
  }

  const layer = run > 0 && phase !== 'failed' && (
    <Trailer key={run} ids={ids} muted={muted} paused={previewOpen} onPhase={setPhase} />
  )
  let controls: ReactNode = null
  if (phase === 'playing')
    controls = (
      <RoundButton label={muted ? 'Unmute trailer' : 'Mute trailer'} onPress={() => setMuted((m) => !m)}>
        {muted ? <VolumeX className="size-5" /> : <Volume2 className="size-5" />}
      </RoundButton>
    )
  else if (phase === 'ended')
    controls = (
      <RoundButton label="Replay trailer" onPress={() => start(!muted)}>
        <RotateCcw className="size-5" />
      </RoundButton>
    )
  else if (manual && key && !auto && run === 0)
    controls = (
      <button
        type="button"
        onClick={() => start(true)}
        className="inline-flex h-10 items-center gap-2 rounded-full border border-white/60 bg-black/30 px-4 text-sm font-semibold text-white backdrop-blur-sm transition hover:border-white hover:bg-white/15"
      >
        <Clapperboard className="size-4" /> Trailer
      </button>
    )
  return { layer, controls, playing: phase === 'playing' }
}
