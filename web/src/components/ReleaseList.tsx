import { Button, Chip, Spinner, toast, Tooltip } from '@heroui/react'
import { ArrowDown, ArrowUp, Play } from 'lucide-react'
import { useNavigate } from 'react-router'
import { useAddTorrent } from '@/data/hooks'
import type { MetaType, Quality, Release } from '@/data/types'
import { ago, bytes, cn } from '@/lib/format'
import { DownloadButton } from './DownloadButton'
import { Marquee } from '@/components/Marquee'

export function QualityChips({ q, compact }: { q: Quality; compact?: boolean }) {
  const res = q.resolution === '2160p' ? '4K' : q.resolution
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {q.lowQuality && (
        <Chip size="sm" color="danger" variant="soft">
          {q.source ?? 'Low quality'}
        </Chip>
      )}
      {res && (
        <Chip size="sm" variant={res === '4K' ? 'primary' : 'secondary'} color={res === '4K' ? 'accent' : 'default'} className="font-bold">
          {res}
        </Chip>
      )}
      {q.hdr && (
        <Chip size="sm" color="warning" variant="soft" className="font-semibold">
          {q.hdr === 'DV' ? 'Dolby Vision' : q.hdr}
        </Chip>
      )}
      {!compact && !q.lowQuality && q.source && (
        <Chip size="sm" variant="tertiary">
          {q.source}
        </Chip>
      )}
      {!compact && q.codec && (
        <Chip size="sm" variant="tertiary">
          {q.codec}
        </Chip>
      )}
      {!compact && q.audio && (
        <Chip size="sm" variant="tertiary">
          {q.audio}
        </Chip>
      )}
    </div>
  )
}

/** Fewer seeders than this and streaming will likely stall. */
const FEW_SEEDERS = 5

function Health({ seeders, leechers, mayBuffer }: { seeders: number; leechers: number; mayBuffer?: boolean }) {
  const tone = seeders >= 50 ? 'text-success' : seeders >= 8 ? 'text-warning' : 'text-danger'
  return (
    <div className="flex items-center gap-3 text-xs tabular-nums">
      <span className={cn('inline-flex items-center gap-0.5 font-semibold', tone)} title="Seeders">
        <ArrowUp className="size-3" />
        {seeders.toLocaleString()}
      </span>
      <span className="inline-flex items-center gap-0.5 text-muted" title="Leechers">
        <ArrowDown className="size-3" />
        {leechers.toLocaleString()}
      </span>
      {mayBuffer && <span className="text-danger">{seeders ? 'May buffer' : 'No seeders'}</span>}
    </div>
  )
}

interface Ctx {
  imdbId?: string
  type?: MetaType
  season?: number
  episode?: number
}

export function ReleaseRow({ r, ctx }: { r: Release; ctx: Ctx }) {
  const add = useAddTorrent()
  const navigate = useNavigate()
  const input = {
    guid: r.guid,
    indexerId: r.indexerId,
    imdbId: ctx.imdbId,
    type: ctx.type,
    season: ctx.season ?? r.season,
    episode: ctx.episode ?? r.episode,
    title: r.title,
  }

  const play = () =>
    add.mutate(
      { ...input, mode: 'play' },
      {
        onSuccess: (t) => {
          const f = t.files.find((x) => x.isVideo) ?? t.files[0]
          navigate(`/watch/${t.id}/${f?.index ?? 0}`)
        },
        onError: (e) => toast(`Couldn't start playback`, { description: e.message, variant: 'danger' }),
      },
    )
  const download = () =>
    add.mutate(
      { ...input, mode: 'download' },
      {
        onSuccess: () => toast('Download started', { description: r.title, variant: 'success' }),
        onError: (e) => toast(`Couldn't start download`, { description: e.message, variant: 'danger' }),
      },
    )
  const playing = add.isPending && add.variables?.mode === 'play'
  // Seeders only matter for what this server doesn't have yet: a downloaded, downloading or
  // cached copy plays from disk. None at all can't stream; a few likely stalls.
  const fresh = r.state === 'none' || r.state === 'error'
  const dead = fresh && r.seeders === 0
  const weak = fresh && r.seeders > 0 && r.seeders < FEW_SEEDERS

  return (
    <li className="group grid grid-cols-[minmax(0,1fr)] gap-3 rounded-xl border border-transparent px-4 py-3.5 transition-colors hover:border-border hover:bg-surface/70 @2xl:grid-cols-[minmax(0,1fr)_auto] @2xl:items-center">
      <div className="min-w-0 space-y-2">
        <Tooltip delay={600}>
          {/* Trigger must be width-bound or the name can't clip (and scroll on hover) on phones. */}
          <Tooltip.Trigger className="block w-full min-w-0">
            <Marquee className="font-mono text-[13px] text-foreground/90">{r.title}</Marquee>
          </Tooltip.Trigger>
          <Tooltip.Content className="max-w-lg break-all font-mono text-xs">{r.title}</Tooltip.Content>
        </Tooltip>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <QualityChips q={r.quality} />
          <span className="text-xs font-medium tabular-nums text-foreground/80">{bytes(r.size)}</span>
          <Health seeders={r.seeders} leechers={r.leechers} mayBuffer={dead || weak} />
          <span className="text-xs text-muted">
            {r.indexer} · {ago(r.publishDate)}
          </span>
        </div>
      </div>
      <div className="flex items-center gap-2 @2xl:justify-end">
        {!dead && (
          <Button
            size="sm"
            className={cn('min-w-24 font-bold', weak ? 'bg-white/10 text-foreground/75 hover:bg-white/15' : 'bg-white text-black hover:bg-white/85')}
            onPress={play}
            isDisabled={add.isPending}
            aria-label={weak ? `Play (only ${r.seeders} seeder${r.seeders > 1 ? 's' : ''}, may buffer)` : undefined}
          >
            {playing ? <Spinner size="sm" color="current" /> : <Play className="size-4 fill-current" />}
            Play
          </Button>
        )}
        <DownloadButton
          state={r.state}
          progress={r.progress}
          torrentId={r.torrentId}
          onDownload={download}
          isPending={add.isPending && add.variables?.mode === 'download'}
        />
      </div>
    </li>
  )
}

export function ReleaseList({ releases, ctx, empty }: { releases: Release[]; ctx: Ctx; empty?: React.ReactNode }) {
  if (!releases.length) return <>{empty}</>
  return (
    <ul className="@container divide-y divide-separator/60" aria-label="Available sources">
      {releases.map((r) => (
        <ReleaseRow key={r.guid} r={r} ctx={ctx} />
      ))}
    </ul>
  )
}
