import { ChevronRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { useSuggest } from '@/data/hooks'
import type { MetaItem, MetaType } from '@/data/types'
import { cn } from '@/lib/format'
import { parseMagnet } from '@/lib/magnet'
import { titleHref } from '@/lib/media'
import { Artwork } from './Artwork'

/**
 * What a picked suggestion searches Prowlarr for: a movie's name and year
 * (release names carry the year, and it keeps remakes apart), a series' name
 * alone (its releases are named by season and episode instead).
 */
export function suggestionText(it: MetaItem) {
  return it.type === 'movie' && it.year ? `${it.name} ${it.year}` : it.name
}

function useDebounced<T>(v: T, ms: number) {
  const [d, setD] = useState(v)
  useEffect(() => {
    const t = setTimeout(() => setD(v), ms)
    return () => clearTimeout(t)
  }, [v, ms])
  return d
}

/**
 * Cinemeta titles for what is being typed, asked for once typing pauses.
 * `items` is empty while the text is too short or a magnet link.
 */
export function useSuggestions(text: string, type: 'all' | MetaType, enabled = true) {
  const t = text.trim()
  const ok = enabled && t.length > 1 && !parseMagnet(t)
  const q = useDebounced(ok ? t : '', 250)
  const { data } = useSuggest(ok ? q : '', type)
  if (!ok || !q || !data) return []
  // Answers for an earlier, shorter text still fit while typing on ("dun" → "dune");
  // those for other text (a different word, or a picked title) don't.
  return t.toLowerCase().startsWith(data.q.toLowerCase()) ? data.items : []
}

/** The typed text in bold where the name contains it. */
function Highlight({ text, q }: { text: string; q: string }) {
  const i = q ? text.toLowerCase().indexOf(q.toLowerCase()) : -1
  if (i < 0) return <>{text}</>
  return (
    <>
      {text.slice(0, i)}
      <b className="font-extrabold text-white">{text.slice(i, i + q.length)}</b>
      {text.slice(i + q.length)}
    </>
  )
}

/**
 * Titles to pick from while searching. Picking one only rewrites the search
 * text; the chevron opens the title's page instead. Mouse presses don't take
 * focus, so a text field above it keeps the keyboard.
 */
export function SuggestionList({
  id,
  items,
  query,
  active = -1,
  onPick,
  onHover,
  tv,
  className,
}: {
  id?: string
  items: MetaItem[]
  query: string
  /** The row the arrow keys are on (the text field keeps focus). */
  active?: number
  onPick: (it: MetaItem) => void
  onHover?: (i: number) => void
  /** TV: bigger rows that take focus themselves. */
  tv?: boolean
  className?: string
}) {
  if (!items.length) return null
  const content = (it: MetaItem) => (
    <>
      <Artwork src={it.poster} alt="" className={cn('aspect-[2/3] shrink-0 rounded', tv ? 'w-12' : 'w-9')} />
      <span className="min-w-0">
        <span className={cn('block truncate font-semibold text-white/85', tv ? 'text-lg' : 'text-sm')}>
          <Highlight text={it.name} q={query.trim()} />
        </span>
        <span className={cn('block text-white/55', tv ? 'text-sm' : 'text-xs')}>
          {[it.year, it.type === 'series' ? 'Series' : 'Movie'].filter(Boolean).join(' · ')}
        </span>
      </span>
    </>
  )
  const chevron = 'mr-1 grid size-8 shrink-0 place-items-center rounded-full text-white/50 outline-none transition hover:bg-white/15 hover:text-white'

  // TV: plain buttons and links the remote's arrows move between (TV navigation leaves listboxes alone).
  if (tv)
    return (
      <ul id={id} aria-label="Suggestions" className={cn('space-y-0.5', className)}>
        {items.map((it) => (
          <li key={it.imdbId} className="flex items-center rounded-lg transition-colors hover:bg-white/10">
            <button
              type="button"
              onClick={() => onPick(it)}
              className="flex min-w-0 flex-1 items-center gap-3 rounded-lg p-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-white/80"
            >
              {content(it)}
            </button>
            <Link to={titleHref(it)} aria-label={`Open ${it.name}`} title="Open title page" className={cn(chevron, 'focus-visible:ring-2 focus-visible:ring-white/80')}>
              <ChevronRight className="size-4" />
            </Link>
          </li>
        ))}
      </ul>
    )

  // A listbox under a text field, which keeps focus and the arrows (the field's owner
  // opens the active title's page on Right). Options hold nothing focusable: the chevron
  // is the mouse's way to the page.
  // Mouse presses don't take focus from the field.
  const keep = (e: React.MouseEvent) => e.preventDefault()
  return (
    <ul id={id} role="listbox" aria-label="Suggestions" className={cn('space-y-0.5', className)}>
      {items.map((it, i) => (
        <li
          key={it.imdbId}
          id={id ? `${id}-${i}` : undefined}
          role="option"
          aria-selected={i === active}
          onMouseEnter={() => onHover?.(i)}
          onMouseDown={keep}
          onClick={() => onPick(it)}
          className={cn('group/s flex cursor-pointer items-center rounded-lg transition-colors', i === active ? 'bg-white/15' : 'hover:bg-white/10')}
        >
          <div className="flex min-w-0 flex-1 items-center gap-3 p-1.5">{content(it)}</div>
          <Link
            to={titleHref(it)}
            tabIndex={-1}
            aria-hidden
            title="Open title page (→)"
            onClick={(e) => e.stopPropagation()}
            className={cn(chevron, 'opacity-0 group-hover/s:opacity-100 pointer-coarse:opacity-100', i === active && 'opacity-100')}
          >
            <ChevronRight className="size-4" />
          </Link>
        </li>
      ))}
    </ul>
  )
}
