import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { cn } from '@/lib/format'

/**
 * Horizontal, snap-scrolling row. Vertical padding leaves room for the
 * hover-lift of cards (overflow-x clips the y axis too). Chevrons page by
 * one viewport and only appear on hover with something to scroll to.
 */
export function Rail({ title, children, action, className }: { title: string; children: React.ReactNode; action?: React.ReactNode; className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const [edge, setEdge] = useState({ start: true, end: false })

  const update = useCallback(() => {
    const el = ref.current
    if (!el) return
    setEdge({ start: el.scrollLeft < 8, end: el.scrollLeft + el.clientWidth >= el.scrollWidth - 8 })
  }, [])

  useEffect(() => {
    update()
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(update)
    ro.observe(el)
    return () => ro.disconnect()
  }, [update])

  const page = (dir: 1 | -1) => ref.current?.scrollBy({ left: dir * ref.current.clientWidth * 0.85, behavior: 'smooth' })

  return (
    <section className={cn('group/rail relative', className)} aria-label={title}>
      <div className="flex items-end justify-between px-[var(--gutter)]">
        <h2 className="text-lg font-bold tracking-tight text-foreground/95 sm:text-xl">{title}</h2>
        {action}
      </div>
      <div className="relative">
        <div
          ref={ref}
          onScroll={update}
          className="no-scrollbar flex snap-x snap-mandatory scroll-px-[var(--gutter)] gap-2.5 overflow-x-auto px-[var(--gutter)] py-5 sm:gap-3"
        >
          {children}
        </div>
        {(['start', 'end'] as const).map((side) => (
          <button
            key={side}
            type="button"
            aria-label={side === 'start' ? 'Scroll left' : 'Scroll right'}
            onClick={() => page(side === 'start' ? -1 : 1)}
            className={cn(
              'absolute inset-y-5 z-30 hidden w-[calc(var(--gutter)-4px)] min-w-9 place-items-center text-white sm:grid',
              'bg-black/55 opacity-0 backdrop-blur-[2px] transition-opacity duration-200 hover:bg-black/75',
              'group-hover/rail:opacity-100 focus-visible:opacity-100',
              side === 'start' ? 'left-0 rounded-r-md' : 'right-0 rounded-l-md',
              edge[side] && '!pointer-events-none !opacity-0',
            )}
          >
            {side === 'start' ? <ChevronLeft className="size-7" /> : <ChevronRight className="size-7" />}
          </button>
        ))}
      </div>
    </section>
  )
}
