import { ChevronDown, Maximize2, Play, Star, Volume2, VolumeX } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Link, useNavigate } from 'react-router'
import type { MetaItem } from '@/data/types'
import { titleHref } from '@/lib/media'
import { Artwork } from './Artwork'
import { ImdbLink } from './ImdbLink'
import { Marquee } from './Marquee'
import { openTrailerPlayer, previewOpened, RoundButton, Trailer } from './Trailer'
import type { TrailerPhase, TrailerPos } from './Trailer'

// Unmuting one preview keeps the next ones unmuted too, as on Netflix.
let previewMuted = true

const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(v, Math.max(lo, hi)))

/**
 * Netflix-style hover preview: a wider card grows out of the poster under the
 * mouse, plays the title's trailer (muted) over its backdrop, and offers Play
 * and More info. It closes when the mouse leaves it, on scroll or on Escape.
 */
export function HoverPreview({ item, anchor, onClose }: { item: MetaItem; anchor: DOMRect; onClose: () => void }) {
  const navigate = useNavigate()
  const [muted, setMuted] = useState(previewMuted)
  const [phase, setPhase] = useState<TrailerPhase>('loading')
  const pos = useRef<TrailerPos | undefined>(undefined)

  useEffect(() => {
    previewOpened(true)
    return () => previewOpened(false)
  }, [])
  useEffect(() => {
    const close = () => onClose()
    const key = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('scroll', close, { capture: true, passive: true })
    window.addEventListener('resize', close)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('scroll', close, { capture: true })
      window.removeEventListener('resize', close)
      window.removeEventListener('keydown', key)
    }
  }, [onClose])

  const vw = window.innerWidth
  const vh = window.innerHeight
  const w = Math.min(Math.max(anchor.width * 1.9, 320), vw - 24)
  const h = (w * 9) / 16 + 132
  const left = clamp(anchor.left + anchor.width / 2 - w / 2, 12, vw - w - 12)
  const top = clamp(anchor.top + anchor.height / 2 - h / 2, 12, vh - h - 12)
  const href = titleHref(item)
  const toggleMute = () => {
    previewMuted = !muted
    setMuted(!muted)
  }

  return createPortal(
    <div
      role="dialog"
      aria-label={`Preview: ${item.name}`}
      onMouseLeave={onClose}
      style={{ left, top, width: w }}
      className="fixed z-[60] origin-center animate-[preview-in_220ms_ease-out_both] overflow-hidden rounded-xl bg-surface shadow-2xl shadow-black/80 ring-1 ring-white/10"
    >
      <Link to={href} className="relative block aspect-video" aria-label={`Open ${item.name}`}>
        <Artwork src={item.background ?? item.poster} alt="" eager className="absolute inset-0 size-full" />
        {item.trailer && <Trailer ids={[item.trailer]} muted={muted} onPhase={setPhase} onTime={(p) => (pos.current = p)} />}
        <div className="pointer-events-none absolute inset-x-0 bottom-0 h-1/3 bg-gradient-to-t from-surface to-transparent" />
      </Link>
      <div className="space-y-2 p-3.5 pt-1">
        <div className="flex items-center gap-2">
          <button
            type="button"
            aria-label={`Play ${item.name}`}
            title="Play"
            onClick={() => navigate(`${href}?play=1`)}
            className="grid size-10 place-items-center rounded-full bg-white text-black transition hover:bg-white/80 sm:size-11"
          >
            <Play className="ml-0.5 size-5 fill-current" />
          </button>
          {phase === 'playing' && (
            <>
              <RoundButton label={muted ? 'Unmute' : 'Mute'} onPress={toggleMute}>
                {muted ? <VolumeX className="size-5" /> : <Volume2 className="size-5" />}
              </RoundButton>
              <RoundButton
                label="Watch the trailer full screen"
                onPress={() => {
                  openTrailerPlayer({ ids: [item.trailer!], start: pos.current, title: item.name })
                  onClose()
                }}
              >
                <Maximize2 className="size-5" />
              </RoundButton>
            </>
          )}
          <RoundButton label="More info" onPress={() => navigate(href)} className="ml-auto">
            <ChevronDown className="size-5" />
          </RoundButton>
        </div>
        <Marquee className="text-base font-bold text-white">{item.name}</Marquee>
        <div className="flex items-center gap-2 text-xs font-medium text-white/75">
          {item.rating != null && (
            <ImdbLink imdbId={item.imdbId} className="inline-flex items-center gap-0.5 font-bold text-success">
              <Star className="size-3 fill-current" />
              {item.rating.toFixed(1)}
            </ImdbLink>
          )}
          {item.year && <span>{item.year}</span>}
          <span className="rounded border border-white/40 px-1 text-[10px] uppercase tracking-wide">{item.type === 'series' ? 'Series' : 'Film'}</span>
        </div>
        {item.genres.length > 0 && (
          <p className="truncate text-xs text-white/60">{item.genres.slice(0, 3).join(' • ')}</p>
        )}
      </div>
    </div>,
    document.body,
  )
}
