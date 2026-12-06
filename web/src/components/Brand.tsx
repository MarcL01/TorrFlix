import { cn } from '@/lib/format'

/** TorrFlix wordmark — condensed, heavy, crimson with a subtle vertical sheen. */
export function Logo({ className, compact }: { className?: string; compact?: boolean }) {
  return (
    <span
      aria-label="TorrFlix"
      className={cn(
        'inline-flex select-none items-baseline font-black uppercase leading-none tracking-[-0.04em]',
        'bg-gradient-to-b from-brand-bright via-brand to-[oklch(0.48_0.2_22)] bg-clip-text text-transparent',
        'drop-shadow-[0_2px_10px_oklch(0.6_0.225_24/0.35)]',
        className,
      )}
      style={{ fontStretch: '75%' }}
    >
      {compact ? 'T' : 'TorrFlix'}
    </span>
  )
}

/** Square monogram used for avatars / empty art. */
export function Monogram({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        'grid size-9 place-items-center rounded-md bg-gradient-to-br from-brand-bright to-[oklch(0.45_0.2_22)] font-black text-white shadow-lg shadow-brand/30',
        className,
      )}
    >
      T
    </span>
  )
}
