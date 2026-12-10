import { Alert, Button, Chip, Tabs, toast } from '@heroui/react'
import { ChevronDown, RotateCcw, SearchX, Star } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { Artwork } from '@/components/Artwork'
import { PosterCard, PosterSkeleton } from '@/components/Cards'
import { titleHref } from '@/lib/media'
import { ReleaseList } from '@/components/ReleaseList'
import { MagnetPanel } from '@/components/Magnet'
import { EmptyState, ErrorState, ProwlarrCta } from '@/components/States'
import { useHome, useIndexers, useProwlarr, useResearch, useSearch } from '@/data/hooks'
import type { MetaType, TitleGroup } from '@/data/types'
import { agoLong, cn } from '@/lib/format'
import { parseMagnet } from '@/lib/magnet'
import { isTV } from '@/lib/tv'
import { TvKeyboard } from '@/components/TvKeyboard'
import { ImdbLink } from '@/components/ImdbLink'
import { SuggestionList, suggestionText, useSuggestions } from '@/components/Suggestions'

type Filter = 'all' | MetaType

function TitleBlock({ t }: { t: TitleGroup }) {
  const [expanded, setExpanded] = useState(false)
  const shown = expanded ? t.releases : t.releases.slice(0, 3)
  return (
    <article className="relative overflow-hidden rounded-2xl bg-surface ring-1 ring-white/5 animate-fade-up">
      {t.background && (
        <>
          <Artwork src={t.background} alt="" className="absolute inset-0 size-full opacity-25 blur-[2px]" />
          <div className="absolute inset-0 bg-gradient-to-r from-surface via-surface/95 to-surface/70" />
        </>
      )}
      <div className="relative grid gap-5 p-4 sm:grid-cols-[8.5rem_1fr] sm:p-5">
        <Link to={t.imdbId ? titleHref({ type: t.type, imdbId: t.imdbId }) : '#'} className="hidden sm:block">
          <Artwork src={t.poster} alt={t.name} className="aspect-[2/3] w-full rounded-lg shadow-xl ring-1 ring-white/10 transition-transform hover:scale-[1.03]" />
        </Link>
        <div className="min-w-0 space-y-3">
          <header className="space-y-1.5">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <h2 className="text-xl font-extrabold tracking-tight sm:text-2xl">
                {t.imdbId ? (
                  <Link to={titleHref({ type: t.type, imdbId: t.imdbId })} className="hover:underline">
                    {t.name}
                  </Link>
                ) : (
                  t.name
                )}
              </h2>
              <Chip size="sm" variant="tertiary" className="uppercase tracking-wide">
                {t.type === 'series' ? 'Series' : 'Film'}
              </Chip>
            </div>
            <div className="flex flex-wrap items-center gap-x-3 text-sm text-muted">
              {t.year && <span>{t.year}</span>}
              {t.rating != null && (
                <ImdbLink imdbId={t.imdbId} className="inline-flex items-center gap-1 font-semibold text-warning">
                  <Star className="size-3.5 fill-current" /> {t.rating.toFixed(1)}
                </ImdbLink>
              )}
              {t.genres.length > 0 && <span>{t.genres.slice(0, 3).join(' • ')}</span>}
              <span className="font-medium text-foreground/70">
                {t.releases.length} source{t.releases.length === 1 ? '' : 's'}
              </span>
            </div>
            {t.description && <p className="line-clamp-2 max-w-3xl text-sm leading-relaxed text-foreground/75">{t.description}</p>}
          </header>
          <div className="-mx-4 sm:-mx-3">
            <ReleaseList releases={shown} ctx={{ imdbId: t.imdbId, type: t.type }} />
          </div>
          {t.releases.length > 3 && (
            <Button size="sm" variant="ghost" onPress={() => setExpanded((e) => !e)} className="text-muted">
              <ChevronDown className={cn('size-4 transition-transform', expanded && 'rotate-180')} />
              {expanded ? 'Show fewer' : `All ${t.releases.length} sources`}
            </Button>
          )}
        </div>
      </div>
    </article>
  )
}

function SearchingSkeleton({ indexers }: { indexers?: number }) {
  return (
    <div className="space-y-4">
      <p className="flex items-center gap-2 text-sm text-muted">
        <span className="relative flex size-2">
          <span className="absolute inline-flex size-full animate-ping rounded-full bg-accent opacity-75" />
          <span className="relative inline-flex size-2 rounded-full bg-accent" />
        </span>
        Searching {indexers ? `${indexers} indexers` : 'your indexers'} via Prowlarr…
      </p>
      {[0, 1, 2].map((i) => (
        <div key={i} className="grid gap-5 rounded-2xl bg-surface p-5 sm:grid-cols-[8.5rem_1fr]">
          <div className="hidden aspect-[2/3] rounded-lg skeleton-shine sm:block" />
          <div className="space-y-3">
            <div className="h-6 w-1/3 rounded skeleton-shine" />
            <div className="h-4 w-1/2 rounded skeleton-shine" />
            {[0, 1, 2].map((j) => (
              <div key={j} className="h-14 rounded-lg skeleton-shine" />
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}

function Browse({ type }: { type: Filter }) {
  const { data, isLoading } = useHome()
  const items = useMemo(() => {
    const seen = new Set<string>()
    return (data?.rows ?? [])
      .filter((r) => r.kind === 'catalog')
      .flatMap((r) => r.items)
      .filter((i) => (type === 'all' || i.type === type) && !seen.has(i.imdbId) && seen.add(i.imdbId))
  }, [data, type])
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-3 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(10.5rem,1fr))]">
      {isLoading
        ? Array.from({ length: 12 }, (_, i) => <PosterSkeleton key={i} />)
        : items.map((i) => <PosterCard key={i.imdbId} item={i} />)}
    </div>
  )
}

export default function SearchPage() {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const q = params.get('q') ?? ''
  const type = (params.get('type') as Filter) || 'all'
  const magnet = useMemo(() => parseMagnet(params.get('magnet') ?? q), [params, q])
  const noProwlarr = useProwlarr().data?.connected === false
  const search = useSearch(magnet || noProwlarr ? '' : q, type)
  const research = useResearch(q, type)
  const { data: indexers } = useIndexers()
  const active = indexers?.filter((i) => i.searchable && !i.excluded).length

  // TV: an on-screen keyboard types the query (no text field, so no TV
  // keyboard). It searches only on its Search key: every search asks all the
  // indexers, so half-typed words mustn't.
  const tv = isTV()
  const [draft, setDraft] = useState(q)
  // Titles for the half-typed word come from Cinemeta, so they can show as you type.
  const suggestions = useSuggestions(draft !== q ? draft : '', type, tv && !noProwlarr)
  const setQuery = (v: string) => {
    const sp = new URLSearchParams(params)
    if (v.trim()) sp.set('q', v.trim())
    else sp.delete('q')
    navigate(`/search?${sp}`, { replace: true })
  }

  const setType = (t: Filter) => {
    const sp = new URLSearchParams(params)
    if (t === 'all') sp.delete('type')
    else sp.set('type', t)
    navigate(`/search?${sp}`, { replace: true })
  }

  if (magnet)
    return (
      <div className="mx-auto max-w-4xl space-y-6 px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))]">
        <div className="space-y-1">
          <p className="text-sm font-medium text-muted">Open</p>
          <h1 className="text-3xl font-black tracking-tight sm:text-4xl">Magnet link</h1>
        </div>
        <MagnetPanel key={magnet.infoHash} m={magnet} />
      </div>
    )

  const res = search.data
  const page = (
    <div className={cn('min-w-0 space-y-6', !tv && 'mx-auto max-w-[110rem] px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))]')}>
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <p className="text-sm font-medium text-muted">{q ? 'Results for' : 'Browse'}</p>
          <h1 className="text-3xl font-black tracking-tight sm:text-4xl">
            {q ? <span>“{q}”</span> : type === 'movie' ? 'Movies' : type === 'series' ? 'Series' : 'Everything'}
          </h1>
          {res && q && !noProwlarr && (
            <p className="text-sm text-muted">
              {res.titles.length} title{res.titles.length === 1 ? '' : 's'} · {res.titles.reduce((a, t) => a + t.releases.length, 0) + res.unmatched.length} sources ·{' '}
              {res.cached && res.searchedAt ? `results from ${agoLong(res.searchedAt)}` : `${(res.tookMs / 1000).toFixed(1)}s`}
              {res.cached && (
                <button
                  type="button"
                  onClick={() => research.mutate(undefined, { onError: (e) => toast('Search failed', { description: e.message, variant: 'danger' }) })}
                  disabled={research.isPending}
                  className="ml-3 inline-flex items-center gap-1 font-medium text-foreground/80 hover:text-foreground disabled:opacity-60"
                >
                  <RotateCcw className={cn('size-3.5', research.isPending && 'animate-spin')} /> Search again
                </button>
              )}
            </p>
          )}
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

      {res?.indexerErrors.length ? (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>Some indexers didn’t respond</Alert.Title>
            <Alert.Description>
              {res.indexerErrors.map((e) => `${e.indexer}: ${e.error}`).join(' · ')}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      ) : null}

      {!q ? (
        <Browse type={type} />
      ) : noProwlarr ? (
        <ProwlarrCta />
      ) : search.isLoading ? (
        <SearchingSkeleton indexers={active} />
      ) : search.error ? (
        <ErrorState error={search.error} onRetry={() => search.refetch()} />
      ) : res && res.titles.length + res.unmatched.length === 0 ? (
        <EmptyState icon={SearchX} title={`Nothing found for “${q}”`}>
          Try a different spelling, fewer words, or check that your indexers are enabled in Settings.
        </EmptyState>
      ) : res ? (
        <div className={cn('space-y-4 transition-opacity', search.isFetching && 'opacity-60')}>
          {res.titles.map((t) => (
            <TitleBlock key={t.key} t={t} />
          ))}
          {res.unmatched.length > 0 && (
            <section className="space-y-2 pt-6">
              <h2 className="text-lg font-bold">Other releases</h2>
              <p className="text-sm text-muted">Couldn’t be matched to a title — still playable and downloadable.</p>
              <div className="rounded-2xl bg-surface p-1 ring-1 ring-white/5">
                <ReleaseList releases={res.unmatched} ctx={{}} />
              </div>
            </section>
          )}
        </div>
      ) : null}
    </div>
  )
  if (!tv) return page
  return (
    <div className="mx-auto grid max-w-[110rem] items-start gap-8 px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))] lg:grid-cols-[20rem_minmax(0,1fr)]">
      <aside className="space-y-3 lg:sticky lg:top-28">
        <div aria-live="polite" className="flex h-14 items-center gap-0.5 overflow-hidden rounded-lg bg-white/10 px-4 text-2xl font-semibold">
          {draft ? <span className="truncate">{draft}</span> : <span className="text-muted">Search</span>}
          <span className="h-7 w-0.5 animate-pulse bg-accent" />
        </div>
        <TvKeyboard onChange={setDraft} onSubmit={() => setQuery(draft)} autoFocus />
        {draft.trim() && draft.trim() !== q && <p className="text-center text-sm text-muted">Press Search to find it</p>}
        <SuggestionList
          tv
          items={suggestions}
          query={draft}
          onPick={(it) => {
            const t = suggestionText(it)
            setDraft(t)
            setQuery(t)
            // The list goes away with the pick: the remote carries on from the keyboard's Search key.
            document.querySelector<HTMLElement>('[data-key="search"]')?.focus()
          }}
        />
      </aside>
      {page}
    </div>
  )
}
