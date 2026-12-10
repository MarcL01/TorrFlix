import type { ReactNode } from 'react'
import { cn } from '@/lib/format'
import { isTV } from '@/lib/tv'

/**
 * A rating that opens the title on IMDb in a new tab. On a TV (no browser
 * tabs to come back from) and without an IMDb id it is plain text.
 * `inLink`: inside another link (a poster card), where a nested <a> is not
 * allowed; the click opens IMDb instead of the card.
 */
export function ImdbLink({ imdbId, className, inLink, children }: { imdbId?: string; className?: string; inLink?: boolean; children: ReactNode }) {
  if (!imdbId?.startsWith('tt') || isTV()) return <span className={className}>{children}</span>
  const url = `https://www.imdb.com/title/${imdbId}/`
  const look = cn(className, 'cursor-pointer underline-offset-2 hover:underline')
  if (inLink) {
    const open = (e: React.SyntheticEvent) => {
      e.preventDefault()
      e.stopPropagation()
      window.open(url, '_blank', 'noopener,noreferrer')
    }
    // Takes clicks only where the caller's className turns pointer events on (when it shows).
    return (
      <span
        role="link"
        tabIndex={0}
        title="Open on IMDb"
        className={look}
        onClick={open}
        onKeyDown={(e) => e.key === 'Enter' && open(e)}
      >
        {children}
      </span>
    )
  }
  return (
    <a href={url} target="_blank" rel="noopener noreferrer" title="Open on IMDb" className={look}>
      {children}
    </a>
  )
}
