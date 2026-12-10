import { Tabs } from '@heroui/react'
import { MonitorPlay } from 'lucide-react'
import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router'
import { PosterCard, PosterSkeleton } from '@/components/Cards'
import { EmptyState, ErrorState } from '@/components/States'
import { useTorrents, useWatchNow } from '@/data/hooks'
import type { MetaType } from '@/data/types'
import { watchNowHref } from '@/lib/media'

type Filter = 'all' | MetaType

/** Everything downloaded or downloading that can be streamed, laid out like Movies/Series. */
export default function WatchNowPage() {
  const [params, setParams] = useSearchParams()
  const type = (params.get('type') as Filter) || 'all'
  const { data, isLoading, error, refetch } = useWatchNow()
  const { data: torrents } = useTorrents()
  const byId = useMemo(() => new Map((torrents ?? []).map((t) => [t.id, t])), [torrents])
  const items = useMemo(() => (data ?? []).filter((i) => type === 'all' || i.type === type), [data, type])
  const setType = (k: Filter) => {
    const sp = new URLSearchParams(params)
    if (k === 'all') sp.delete('type')
    else sp.set('type', k)
    setParams(sp, { replace: true })
  }

  return (
    <div className="mx-auto max-w-[110rem] space-y-6 px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))]">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <p className="text-sm font-medium text-muted">Downloaded and ready to stream</p>
          <h1 className="text-3xl font-black tracking-tight sm:text-4xl">Watch Now</h1>
        </div>
        <Tabs selectedKey={type} onSelectionChange={(k) => setType(k as Filter)} variant="secondary">
          <Tabs.ListContainer>
            <Tabs.List aria-label="Type">
              {(['all', 'movie', 'series'] as const).map((k) => (
                <Tabs.Tab key={k} id={k}>
                  {k === 'all' ? 'All' : k === 'movie' ? 'Movies' : 'Series'}
                  <Tabs.Indicator />
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs.ListContainer>
        </Tabs>
      </div>

      {error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : !isLoading && items.length === 0 ? (
        <EmptyState
          icon={MonitorPlay}
          title={data?.length ? `No ${type === 'movie' ? 'movies' : 'series'} downloaded` : 'Nothing to watch yet'}
          action={
            <Link to="/search" className="text-sm font-semibold text-accent hover:underline">
              Find something to watch →
            </Link>
          }
        >
          Hit Download on any source and it shows up here as soon as it can be streamed, even before it finishes.
        </EmptyState>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-3 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(10.5rem,1fr))]">
          {isLoading
            ? Array.from({ length: 12 }, (_, i) => <PosterSkeleton key={i} />)
            : items.map((i) => {
                const t = i.torrentId != null ? byId.get(i.torrentId) : undefined
                return <PosterCard key={i.imdbId || `t${i.torrentId}`} item={i} torrent={t} href={watchNowHref(i, t)} />
              })}
        </div>
      )}
    </div>
  )
}
