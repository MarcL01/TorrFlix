import { Check, Play, Star } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import type { MetaItem, Torrent } from '@/data/types'
import { cn, pct } from '@/lib/format'
import { episodeLabel, titleHref } from '@/lib/media'
import { Artwork } from './Artwork'
import { ProgressRing } from './DownloadButton'
import { Marquee } from '@/components/Marquee'
import { canHover, useAutoplayTrailers } from '@/lib/trailer'
import { HoverPreview } from './Preview'
import { ImdbLink } from './ImdbLink'

/**
 * Portrait poster with a Netflix-style delayed hover lift: the card grows,
 * the art dims and an info panel (title, year, rating, genres) rises in.
 */
export function PosterCard({ item, torrent, href, className }: { item: MetaItem; torrent?: Torrent; href?: string; className?: string }) {
  const done = torrent?.status === 'completed'
  // Resting the mouse on a poster with a trailer opens the trailer preview.
  const auto = useAutoplayTrailers()
  const ref = useRef<HTMLAnchorElement>(null)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const [anchor, setAnchor] = useState<DOMRect | null>(null)
  const close = useCallback(() => setAnchor(null), [])
  useEffect(() => () => clearTimeout(timer.current), [])
  const hoverIn = () => {
    if (!item.trailer || !auto || !canHover()) return
    clearTimeout(timer.current)
    timer.current = setTimeout(() => ref.current && setAnchor(ref.current.getBoundingClientRect()), 700)
  }
  return (
    <>
      <Link
        ref={ref}
        onMouseEnter={hoverIn}
        onMouseLeave={() => clearTimeout(timer.current)}
        to={href ?? titleHref(item)}
        className={cn(
          'group/card relative block shrink-0 snap-start rounded-lg outline-none',
          'transition-transform duration-300 ease-out hover:z-20 hover:scale-[1.08] hover:delay-200 focus-visible:z-20 focus-visible:scale-[1.08]',
          'focus-visible:ring-2 focus-visible:ring-white/80 focus-visible:ring-offset-2 focus-visible:ring-offset-background',
          className,
        )}
        aria-label={`${item.name}${item.year ? ` (${item.year})` : ''}`}
      >
        <Artwork
          src={item.poster}
          alt={item.name}
          className="aspect-[2/3] w-full rounded-lg shadow-lg shadow-black/40 ring-1 ring-white/5"
        />
        {torrent && (
          <span
            className={cn(
              'absolute right-2 top-2 inline-flex items-center gap-1 rounded-full px-2 py-1 text-[11px] font-bold tabular-nums shadow backdrop-blur-md',
              done ? 'bg-success/90 text-success-foreground' : 'bg-black/70 text-white',
            )}
          >
            {done ? <Check className="size-3" strokeWidth={3} /> : <ProgressRing value={torrent.progress} size={12} stroke={2} className="text-accent" />}
            {done ? 'Saved' : pct(torrent.progress)}
          </span>
        )}
        <div
          className={cn(
            'pointer-events-none absolute inset-0 flex flex-col justify-end rounded-lg p-3 opacity-0',
            'bg-gradient-to-t from-black via-black/70 to-transparent transition-opacity duration-300',
            'group-hover/card:opacity-100 group-hover/card:delay-200 group-focus-visible/card:opacity-100 group-focus-within/card:opacity-100',
          )}
        >
          <div className="translate-y-2 space-y-1.5 transition-transform duration-300 group-hover/card:translate-y-0 group-hover/card:delay-200">
            <div className="flex items-center gap-2">
              <span className="grid size-8 place-items-center rounded-full bg-white text-black shadow-lg">
                <Play className="ml-0.5 size-4 fill-current" />
              </span>
            </div>
            <p className="line-clamp-2 text-sm font-bold leading-tight text-white">{item.name}</p>
            <div className="flex items-center gap-2 text-[11px] font-medium text-white/75">
              {item.rating != null && (
                // Clickable only while the panel shows on a hover-capable device (group-hover is
                // hover-only): a tap on a phone opens the title, not IMDb.
                <ImdbLink
                  inLink
                  imdbId={item.imdbId}
                  className="inline-flex items-center gap-0.5 text-warning outline-none group-hover/card:pointer-events-auto focus-visible:ring-1 focus-visible:ring-white/80"
                >
                  <Star className="size-3 fill-current" />
                  {item.rating.toFixed(1)}
                </ImdbLink>
              )}
              {item.year && <span>{item.year}</span>}
              <span className="rounded border border-white/30 px-1 text-[10px] uppercase tracking-wide">
                {item.type === 'series' ? 'Series' : 'Film'}
              </span>
            </div>
            {item.genres.length > 0 && (
              <Marquee className="text-[11px] text-white/60">{item.genres.slice(0, 3).join(' • ')}</Marquee>
            )}
          </div>
        </div>
      </Link>
      {/* Outside the link: clicks in the preview must not also open the card. */}
      {anchor && <HoverPreview item={item} anchor={anchor} onClose={close} />}
    </>
  )
}

/**
 * Landscape card with resume bar — "Continue Watching". It opens the title
 * (resume, start over, other episodes, sources); only a torrent with no title
 * behind it goes straight to the player.
 */
export function ContinueCard({ item, className }: { item: MetaItem; className?: string }) {
  const href = item.imdbId ? titleHref(item) : `/watch/${item.torrentId}/${item.fileIndex ?? 0}`
  const ep = item.season != null && item.episode != null ? episodeLabel(item.season, item.episode) : ''
  const upNext = !!ep && item.torrentId == null
  return (
    <Link
      to={href}
      className={cn(
        'group/card relative block shrink-0 snap-start overflow-hidden rounded-lg outline-none ring-1 ring-white/5',
        'transition-transform duration-300 hover:z-20 hover:scale-[1.05] hover:delay-150',
        'focus-visible:ring-2 focus-visible:ring-white/80',
        className,
      )}
      aria-label={`${upNext ? 'Up next' : 'Resume'}: ${item.name}${ep ? ` ${ep}` : ''}`}
    >
      <Artwork src={item.background ?? item.poster} alt={item.name} className="aspect-video w-full" />
      <div className="absolute inset-0 bg-gradient-to-t from-black/90 via-black/20 to-transparent" />
      <div className="absolute inset-0 grid place-items-center opacity-0 transition-opacity duration-300 group-hover/card:opacity-100">
        <span className="grid size-12 place-items-center rounded-full border-2 border-white/90 bg-black/50 backdrop-blur-sm">
          <Play className="ml-0.5 size-5 fill-white text-white" />
        </span>
      </div>
      <div className="absolute inset-x-0 bottom-0 space-y-2 p-3">
        <div className="min-w-0">
          <Marquee className="text-sm font-bold text-white text-shadow-hero">{item.name}</Marquee>
          {ep && <p className="text-xs font-medium text-white/70 text-shadow-hero">{upNext ? `Up next · ${ep}` : ep}</p>}
        </div>
        {!upNext && (
          <div className="h-1 overflow-hidden rounded-full bg-white/25">
            <div className="h-full rounded-full bg-accent" style={{ width: pct(item.progress) }} />
          </div>
        )}
      </div>
    </Link>
  )
}

export function PosterSkeleton({ className }: { className?: string }) {
  return <div className={cn('aspect-[2/3] shrink-0 rounded-lg skeleton-shine', className)} />
}
