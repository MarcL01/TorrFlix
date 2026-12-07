import { Button } from '@heroui/react'
import { AlertOctagon, Plug, RotateCcw } from 'lucide-react'
import { useNavigate } from 'react-router'
import { MagnetBox } from '@/components/Magnet'
import { useIsOwner } from '@/data/hooks'
import { cn } from '@/lib/format'
import { isProwlarrMissing } from '@/lib/media'

export function EmptyState({
  icon: Icon,
  title,
  children,
  action,
  className,
}: {
  icon: React.ComponentType<{ className?: string }>
  title: string
  children?: React.ReactNode
  action?: React.ReactNode
  className?: string
}) {
  return (
    <div className={cn('mx-auto flex max-w-md flex-col items-center gap-4 px-6 py-16 text-center', className)}>
      <span className="grid size-16 place-items-center rounded-2xl bg-surface-secondary ring-1 ring-white/5">
        <Icon className="size-7 text-muted" />
      </span>
      <div className="space-y-1.5">
        <h3 className="text-lg font-bold">{title}</h3>
        {children && <p className="text-sm leading-relaxed text-muted">{children}</p>}
      </div>
      {action}
    </div>
  )
}

export function ProwlarrCta({ className }: { className?: string }) {
  const navigate = useNavigate()
  const isOwner = useIsOwner()
  return (
    <EmptyState
      icon={Plug}
      title="Connect Prowlarr to search"
      className={className}
      action={
        <>
          {isOwner && (
            <Button className="font-semibold" onPress={() => navigate('/settings')}>
              Set up Prowlarr
            </Button>
          )}
          <div className="w-full space-y-2 border-t border-white/5 pt-4">
            <p className="text-sm text-muted">Or open a magnet link directly:</p>
            <MagnetBox className="mx-auto" />
          </div>
        </>
      }
    >
      {isOwner
        ? 'TorrFlix searches exclusively through Prowlarr. Enter its URL and API key once — every indexer is picked up automatically.'
        : 'TorrFlix searches through Prowlarr, which isn’t connected yet. Ask the owner profile to set it up in Settings → Search.'}
    </EmptyState>
  )
}

export function ErrorState({ error, onRetry, className }: { error: unknown; onRetry?: () => void; className?: string }) {
  if (isProwlarrMissing(error)) return <ProwlarrCta className={className} />
  const msg = error instanceof Error ? error.message : 'Something went wrong.'
  return (
    <EmptyState
      icon={AlertOctagon}
      title="Couldn’t load this"
      className={className}
      action={
        onRetry && (
          <Button variant="secondary" onPress={onRetry}>
            <RotateCcw className="size-4" /> Try again
          </Button>
        )
      }
    >
      {msg}
    </EmptyState>
  )
}
