import { useEffect, useRef, useState } from 'react'
import { cn } from '@/lib/format'

/** Hovering (or focusing) any of these around the text starts the scroll too. */
const HOST = 'li, a, button, label, tr, article, [role="row"], [role="option"], [role="menuitem"], [role="gridcell"], [data-marquee-host]'
const GAP = 40 // px between the end of the text and its looping copy
const SPEED = 45 // px per second

const reducedMotion = () => typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

/**
 * Single-line text that ends in "…" when it doesn't fit. While it (or the row,
 * link or button it sits in) is hovered or focused, a cut-off text scrolls in a
 * seamless loop so the whole thing can be read; leaving snaps it back to the start.
 */
export function Marquee({ children, className, title }: { children: React.ReactNode; className?: string; title?: string }) {
  const box = useRef<HTMLSpanElement>(null)
  const text = useRef<HTMLSpanElement>(null)
  const [shift, setShift] = useState(0)

  useEffect(() => {
    const el = box.current
    if (!el) return
    const host = el.parentElement?.closest<HTMLElement>(HOST) ?? el
    const start = () => {
      if (reducedMotion() || el.scrollWidth <= el.clientWidth + 1 || !text.current) return
      setShift(text.current.offsetWidth + GAP)
    }
    const stop = () => setShift(0)
    const blur = (e: FocusEvent) => !host.contains(e.relatedTarget as Node | null) && stop()
    host.addEventListener('pointerenter', start)
    host.addEventListener('pointerleave', stop)
    host.addEventListener('focusin', start)
    host.addEventListener('focusout', blur)
    return () => {
      host.removeEventListener('pointerenter', start)
      host.removeEventListener('pointerleave', stop)
      host.removeEventListener('focusin', start)
      host.removeEventListener('focusout', blur)
    }
  }, [])

  return (
    <span ref={box} title={title} className={cn('block min-w-0 overflow-hidden whitespace-nowrap', !shift && 'text-ellipsis', className)}>
      {shift ? (
        <span
          className="marquee-track"
          style={{ '--marquee-shift': `${shift}px`, '--marquee-duration': `${Math.max(3, shift / SPEED)}s` } as React.CSSProperties}
        >
          <span ref={text}>{children}</span>
          <span aria-hidden style={{ paddingLeft: GAP }}>
            {children}
          </span>
        </span>
      ) : (
        <span ref={text}>{children}</span>
      )}
    </span>
  )
}
