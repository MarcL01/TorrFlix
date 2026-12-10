import { Button, Spinner, Tooltip, toast } from '@heroui/react'
import { AlertTriangle, Check, Download, HardDriveDownload, Pause, RotateCcw, ShieldAlert } from 'lucide-react'
import { useNavigate } from 'react-router'
import { usePromoteTorrent } from '@/data/hooks'
import type { ReleaseState } from '@/data/types'
import { cn, pct } from '@/lib/format'

export function ProgressRing({ value, size = 18, stroke = 2.5, className }: { value: number; size?: number; stroke?: number; className?: string }) {
  const r = (size - stroke) / 2
  const c = 2 * Math.PI * r
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className={cn('-rotate-90', className)} aria-hidden>
      <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="currentColor" strokeOpacity={0.2} strokeWidth={stroke} />
      <circle
        cx={size / 2}
        cy={size / 2}
        r={r}
        fill="none"
        stroke="currentColor"
        strokeWidth={stroke}
        strokeLinecap="round"
        strokeDasharray={c}
        strokeDashoffset={c * (1 - Math.min(1, Math.max(0, value)))}
        className="transition-[stroke-dashoffset] duration-700 ease-out"
      />
    </svg>
  )
}

interface Props {
  state: ReleaseState
  progress?: number
  torrentId?: number
  onDownload: () => void
  isPending?: boolean
  size?: 'sm' | 'md' | 'lg'
  className?: string
}

/**
 * One button whose label always reflects reality: it can never be pressed
 * twice to start the same download, and it shows live progress from SSE.
 */
export function DownloadButton({ state, progress = 0, torrentId, onDownload, isPending, size = 'sm', className }: Props) {
  const navigate = useNavigate()
  const promote = usePromoteTorrent()
  const toDownloads = () => navigate(torrentId ? `/downloads#t${torrentId}` : '/downloads')
  const base = cn('min-w-[8.5rem] justify-center font-semibold tabular-nums', className)

  if (isPending || state === 'queued')
    return (
      <Button size={size} variant="secondary" isDisabled className={base} aria-live="polite">
        <Spinner size="sm" color="current" />
        Starting…
      </Button>
    )

  switch (state) {
    case 'downloading':
      return (
        <Tooltip delay={300}>
          <Button size={size} variant="secondary" className={cn(base, 'text-accent-soft-foreground')} onPress={toDownloads} aria-label={`Downloading ${pct(progress)} — view in Downloads`}>
            <ProgressRing value={progress} className="text-accent" />
            {pct(progress)}
            <span className="text-muted">Downloading</span>
          </Button>
          <Tooltip.Content>Already downloading — open Downloads</Tooltip.Content>
        </Tooltip>
      )
    case 'paused':
      return (
        <Button size={size} variant="secondary" className={base} onPress={toDownloads}>
          <Pause className="size-4" />
          Paused · {pct(progress)}
        </Button>
      )
    case 'waiting_interface':
      return (
        <Tooltip delay={200}>
          <Button size={size} variant="secondary" className={cn(base, 'text-warning')} onPress={toDownloads}>
            <ShieldAlert className="size-4" />
            Waiting for VPN
          </Button>
          <Tooltip.Content>The torrent interface is down. Downloads resume automatically.</Tooltip.Content>
        </Tooltip>
      )
    case 'completed':
      return (
        <Button size={size} variant="secondary" className={cn(base, 'text-success')} onPress={toDownloads}>
          <Check className="size-4" strokeWidth={3} />
          Downloaded
        </Button>
      )
    case 'playing':
      // Stream-only cache → offer to keep it as a permanent download.
      return (
        <Tooltip delay={300}>
          <Button
            size={size}
            variant="secondary"
            className={base}
            isDisabled={promote.isPending || torrentId == null}
            onPress={() => torrentId != null && promote.mutate(torrentId, { onError: (e) => toast('Couldn’t keep it', { description: e.message, variant: 'danger' }) })}
          >
            {promote.isPending ? <Spinner size="sm" color="current" /> : <HardDriveDownload className="size-4" />}
            Keep · {pct(progress)}
          </Button>
          <Tooltip.Content>Streaming cache — keep it as a permanent download</Tooltip.Content>
        </Tooltip>
      )
    case 'error':
      return (
        <Button size={size} variant="danger-soft" className={base} onPress={onDownload}>
          <RotateCcw className="size-4" />
          Retry
        </Button>
      )
    default:
      return (
        <Button size={size} variant="secondary" className={base} onPress={onDownload}>
          <Download className="size-4" />
          Download
        </Button>
      )
  }
}

export function StateHint({ state }: { state: ReleaseState }) {
  if (state !== 'error') return null
  return (
    <span className="inline-flex items-center gap-1 text-xs text-danger">
      <AlertTriangle className="size-3" /> Failed
    </span>
  )
}
