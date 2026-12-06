import { useState } from 'react'
import { img } from '@/data/client'
import { cn } from '@/lib/format'

const POSITIONED = /(?:^|\s)(?:absolute|fixed|sticky)(?:\s|$)/

/** Deterministic, pleasant gradient for titles without artwork. */
function fallbackGradient(seed: string) {
  let h = 0
  for (const c of seed) h = (h * 31 + c.charCodeAt(0)) % 360
  return `linear-gradient(135deg, oklch(0.32 0.09 ${h}) 0%, oklch(0.18 0.04 ${(h + 40) % 360}) 100%)`
}

interface ArtProps {
  src?: string
  alt: string
  className?: string
  /** Shown centered when the image is missing or fails. */
  fallbackLabel?: string
  eager?: boolean
}

export function Artwork({ src, alt, className, fallbackLabel, eager }: ArtProps) {
  const [state, setState] = useState<'loading' | 'ok' | 'error'>(src ? 'loading' : 'error')
  const url = img(src)
  // Callers often pass `absolute`; adding `relative` too would win in Tailwind's
  // stylesheet order and collapse the box, so only add it when unpositioned.
  const positioned = POSITIONED.test(className ?? '')
  return (
    <div className={cn(!positioned && 'relative', 'overflow-hidden bg-surface', className)}>
      {state !== 'ok' && (
        <div
          className={cn('absolute inset-0 grid place-items-center p-3 text-center', state === 'loading' && 'skeleton-shine')}
          style={state === 'error' ? { background: fallbackGradient(alt) } : undefined}
        >
          {state === 'error' && (
            <span className="line-clamp-3 text-sm font-bold text-white/90 text-shadow-hero">{fallbackLabel ?? alt}</span>
          )}
        </div>
      )}
      {url && state !== 'error' && (
        <img
          src={url}
          alt={alt}
          loading={eager ? 'eager' : 'lazy'}
          decoding="async"
          draggable={false}
          onLoad={() => setState('ok')}
          onError={() => setState('error')}
          className={cn(
            'absolute inset-0 size-full object-cover transition-opacity duration-500',
            state === 'ok' ? 'opacity-100' : 'opacity-0',
          )}
        />
      )}
    </div>
  )
}

/** Title logo image (Cinemeta/TMDB) with a typographic fallback. */
export function TitleLogo({ src, name, className }: { src?: string; name: string; className?: string }) {
  const [failed, setFailed] = useState(!src)
  if (failed)
    return (
      <h1 className={cn('text-4xl font-black tracking-tight text-white text-shadow-hero sm:text-6xl', className)}>{name}</h1>
    )
  return (
    <img
      src={img(src)}
      alt={name}
      onError={() => setFailed(true)}
      className={cn('max-h-28 w-auto max-w-[80%] object-contain object-left [filter:drop-shadow(0_0_1px_rgb(255_255_255/0.5))_drop-shadow(0_0_18px_rgb(255_255_255/0.22))_drop-shadow(0_4px_24px_rgb(0_0_0/0.6))] sm:max-h-36', className)}
    />
  )
}
