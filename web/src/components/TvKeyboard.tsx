import { Delete, Search, Space, X } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { ReactNode } from 'react'
import { cn } from '@/lib/format'
import { moveFocus } from '@/lib/tv'

const ROWS = ['abcdef', 'ghijkl', 'mnopqr', 'stuvwx', 'yz1234', '567890']

/**
 * The on-screen keyboard of TV mode (Netflix-style): a letter grid driven by
 * the remote's arrows and OK. It types through `onChange`, so no text field ever
 * takes focus and the TV's own keyboard never opens. A physical keyboard
 * still works while it has focus.
 */
export function TvKeyboard({
  onChange,
  onSubmit,
  autoFocus,
  className,
}: {
  /** Gets an update of the text (as React's setState takes), so keys pressed faster than a render all land. */
  onChange: (update: (v: string) => string) => void
  onSubmit: () => void
  autoFocus?: boolean
  className?: string
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (autoFocus) ref.current?.querySelector<HTMLButtonElement>('[data-key="a"]')?.focus()
  }, [autoFocus])

  const type = (s: string) => onChange((v) => (v + s).replace(/^\s+/, '').replace(/\s{2,}/g, ' '))
  const erase = () => onChange((v) => v.slice(0, -1))
  const onKeyDown = (e: React.KeyboardEvent) => {
    const k = e.key
    if (k.startsWith('Arrow')) {
      // Within the grid; past its edge, on to the rest of the page.
      if (moveFocus(e.target as Element, k as 'ArrowUp', ref.current!) || moveFocus(e.target as Element, k as 'ArrowUp')) e.preventDefault()
    } else if (k === 'Backspace') {
      erase()
      e.preventDefault()
    } else if (k.length === 1 && /[\p{L}\p{N}'\-:.!&]/u.test(k) && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // Typing on a real keyboard: the Search key takes focus, so Enter
      // searches (Enter and Space otherwise press the focused key, as a
      // remote's OK does).
      type(k.toLowerCase())
      ref.current?.querySelector<HTMLButtonElement>('[data-key="search"]')?.focus()
      e.preventDefault()
    } else if (k === ' ' && (e.target as HTMLElement).dataset.key === 'search') {
      type(' ') // typing a space there, not searching
      e.preventDefault()
    }
  }

  const key = (label: ReactNode, onPress: () => void, opts: { id?: string; wide?: boolean; full?: boolean; aria?: string; accent?: boolean } = {}) => (
    <button
      type="button"
      key={opts.id}
      data-key={opts.id}
      aria-label={opts.aria}
      onClick={onPress}
      className={cn(
        'grid h-11 place-items-center rounded-md text-lg font-semibold uppercase outline-none transition-colors',
        'bg-white/5 text-white/85 hover:bg-white/15 focus-visible:bg-white focus-visible:text-black focus:bg-white focus:text-black',
        opts.wide && 'col-span-2 text-sm normal-case',
        opts.full && 'col-span-6 text-sm normal-case',
        opts.accent && 'bg-accent/80 text-accent-foreground',
      )}
    >
      {label}
    </button>
  )

  return (
    // The grid moves focus with the arrows itself.
    <div ref={ref} data-own-arrows role="group" aria-label="On-screen keyboard" onKeyDown={onKeyDown} className={cn('grid grid-cols-6 gap-1.5', className)}>
      {key(<Space className="size-5" />, () => type(' '), { id: 'space', wide: true, aria: 'Space' })}
      {key(<Delete className="size-5" />, erase, { id: 'delete', wide: true, aria: 'Delete' })}
      {key(<X className="size-5" />, () => onChange(() => ''), { id: 'clear', wide: true, aria: 'Clear' })}
      {ROWS.flatMap((row) => [...row].map((c) => key(c, () => type(c), { id: c })))}
      {key(
        <span className="inline-flex items-center gap-2">
          <Search className="size-4" /> Search
        </span>,
        onSubmit,
        { id: 'search', full: true, aria: 'Search', accent: true },
      )}
    </div>
  )
}
