import { Button, Chip, ListBox, Select, Spinner, toast } from '@heroui/react'
import { ArrowLeft, Layers, Play, RotateCcw, SearchX, Star } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { Artwork, TitleLogo } from '@/components/Artwork'
import { ReleaseList } from '@/components/ReleaseList'
import { EmptyState, ErrorState } from '@/components/States'
import { useAddTorrent, useMeta, useTitleReleases } from '@/data/hooks'
import type { Episode, MetaType } from '@/data/types'
import { cn } from '@/lib/format'
import { bestRelease } from '@/lib/media'
import { Marquee } from '@/components/Marquee'

function EpisodeRow({ ep, season, active, onSelect }: { ep: Episode; season: number; active: boolean; onSelect: () => void }) {
  return (
    <button
      type="button"
      onClick={onSelect}
      aria-pressed={active}
      className={cn(
        'group grid w-full grid-cols-[2rem_8rem_1fr] items-center gap-4 rounded-xl border px-3 py-3 text-left transition-colors sm:grid-cols-[2.5rem_10rem_1fr]',
        active ? 'border-white/20 bg-surface-secondary' : 'border-transparent hover:bg-surface',
      )}
    >
      <span className={cn('text-center text-2xl font-bold tabular-nums', active ? 'text-white' : 'text-muted')}>{ep.episode}</span>
      <div className="relative">
        <Artwork src={ep.thumbnail} alt={`S${season}E${ep.episode}`} className="aspect-video w-full rounded-md" />
        <span className="absolute inset-0 grid place-items-center opacity-0 transition-opacity group-hover:opacity-100">
          <span className="grid size-9 place-items-center rounded-full border border-white/80 bg-black/60">
            <Play className="ml-0.5 size-4 fill-white text-white" />
          </span>
        </span>
      </div>
      <div className="min-w-0 space-y-1">
        <Marquee className="font-semibold">{ep.name}</Marquee>
        {ep.overview && <p className="line-clamp-2 text-sm text-muted">{ep.overview}</p>}
      </div>
    </button>
  )
}

export default function TitlePage() {
  const { type, id } = useParams() as { type: MetaType; id: string }
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const meta = useMeta(type, id)
  const d = meta.data
  const isSeries = type === 'series'

  // User's pick; until they choose, default to the first season's first episode.
  // episode === undefined means "full season" (packs).
  const [pick, setPick] = useState<{ season: number; episode?: number } | null>(null)
  const season = isSeries ? (pick?.season ?? d?.seasons[0]?.number ?? (d ? 1 : undefined)) : undefined
  const episode = isSeries ? (pick ? pick.episode : 1) : undefined
  const setSeason = (s: number) => setPick({ season: s, episode: 1 })
  const setEpisode = (e?: number) => {
    if (season == null) return
    setPick({ season, episode: e })
    // Below lg, Sources stack under a long episode list — bring them into view.
    if (window.matchMedia('(max-width: 1023px)').matches)
      requestAnimationFrame(() => sourcesRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }))
  }

  const releases = useTitleReleases(type, id, isSeries ? season : undefined, isSeries ? episode : undefined, !isSeries || season != null)
  const list = useMemo(() => releases.data?.titles.flatMap((t) => t.releases) ?? [], [releases.data])
  const best = bestRelease(list)
  const add = useAddTorrent()
  const sourcesRef = useRef<HTMLElement>(null)

  const playBest = () => {
    if (!best) {
      sourcesRef.current?.scrollIntoView({ behavior: 'smooth' })
      return
    }
    add.mutate(
      { guid: best.guid, indexerId: best.indexerId, mode: 'play', imdbId: id, type, season, episode, title: best.title },
      {
        onSuccess: (t) => navigate(`/watch/${t.id}/${(t.files.find((f) => f.isVideo) ?? t.files[0])?.index ?? 0}`),
        onError: (e) => toast('Couldn’t start playback', { description: e.message, variant: 'danger' }),
      },
    )
  }

  // Billboard "Play" lands here with ?play=1 → auto-start once sources are in.
  const autoplayed = useRef(false)
  useEffect(() => {
    if (params.get('play') === '1' && best && !autoplayed.current) {
      autoplayed.current = true
      setParams((p) => {
        p.delete('play')
        return p
      }, { replace: true })
      playBest()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [best, params])

  if (meta.isLoading)
    return (
      <div>
        <div className="h-[70vh] skeleton-shine" />
      </div>
    )
  if (meta.error || !d) return <ErrorState className="pt-40" error={meta.error} onRetry={() => meta.refetch()} />

  const seasonObj = d.seasons.find((s) => s.number === season)
  const epLabel = isSeries && season != null ? (episode != null ? `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}` : `Season ${season}`) : ''

  return (
    <div className="pb-24">
      <section className="relative min-h-[72vh] w-full overflow-hidden">
        <Artwork src={d.background ?? d.poster} alt="" eager className="absolute inset-0 size-full" />
        <div className="fade-left absolute inset-0" />
        <div className="fade-bottom absolute inset-x-0 bottom-0 h-3/5" />
        <Button isIconOnly variant="ghost" aria-label="Back" onPress={() => navigate(-1)} className="absolute left-[var(--gutter)] top-20 z-10 bg-black/40 text-white backdrop-blur lg:top-24">
          <ArrowLeft className="size-5" />
        </Button>
        {/* pt clears the fixed nav + back button so tall content never slides under them on phones */}
        <div className="relative flex min-h-[72vh] flex-col justify-end gap-4 px-[var(--gutter)] pb-8 pt-36 sm:gap-5 sm:pb-10 sm:max-w-[min(48rem,66vw)] lg:pt-40">
          <TitleLogo src={d.logo} name={d.name} className="animate-fade-up" />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm font-medium text-white/85">
            {d.rating != null && (
              <span className="inline-flex items-center gap-1 font-bold text-success">
                <Star className="size-4 fill-current" /> {d.rating.toFixed(1)}
              </span>
            )}
            {d.year && <span>{d.year}</span>}
            {d.runtime && <span>{d.runtime}</span>}
            <span className="rounded border border-white/40 px-1.5 text-xs uppercase tracking-wider">{isSeries ? `${d.seasons.length} Seasons` : 'Film'}</span>
            <span className="text-white/65">{d.genres.join(' • ')}</span>
          </div>
          {d.description && <p className="max-w-2xl text-base leading-relaxed text-white/90 text-shadow-hero sm:text-lg">{d.description}</p>}
          <div className="space-y-1 text-sm">
            {d.cast.length > 0 && (
              <p className="text-white/60">
                Starring: <span className="text-white/90">{d.cast.join(', ')}</span>
              </p>
            )}
            {d.director.length > 0 && (
              <p className="text-white/60">
                {isSeries ? 'Created by' : 'Director'}: <span className="text-white/90">{d.director.join(', ')}</span>
              </p>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-1">
            <Button size="lg" className="min-w-36 bg-white px-7 text-base font-bold text-black hover:bg-white/80" onPress={playBest} isDisabled={releases.isLoading || add.isPending}>
              {add.isPending || releases.isLoading ? <Spinner size="sm" color="current" /> : <Play className="size-6 fill-current" />}
              {releases.isLoading ? 'Finding sources' : best ? `Play${epLabel ? ` ${epLabel}` : ''}` : 'Choose source'}
            </Button>
            {best && (
              <span className="text-xs text-white/60">
                Best match: {best.quality.resolution ?? 'unknown'} · {best.seeders} seeders
              </span>
            )}
          </div>
        </div>
      </section>

      <div className="mx-auto grid max-w-[110rem] gap-10 px-[var(--gutter)] lg:grid-cols-[minmax(0,26rem)_1fr]">
        {isSeries && (
          <section aria-label="Episodes" className="space-y-4">
            <div className="flex items-center justify-between gap-3">
              <h2 className="text-2xl font-bold">Episodes</h2>
              {d.seasons.length > 0 && (
                <Select
                  aria-label="Season"
                  className="w-40"
                  selectedKey={season != null ? String(season) : null}
                  onSelectionChange={(k) => setSeason(Number(k))}
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {d.seasons.map((s) => (
                        <ListBox.Item key={s.number} id={String(s.number)} textValue={`Season ${s.number}`}>
                          Season {s.number}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              )}
            </div>
            <button
              type="button"
              onClick={() => setEpisode(undefined)}
              aria-pressed={episode == null}
              className={cn(
                'flex w-full items-center gap-3 rounded-xl border px-4 py-3 text-left transition-colors',
                episode == null ? 'border-white/20 bg-surface-secondary' : 'border-dashed border-white/15 hover:bg-surface',
              )}
            >
              <Layers className="size-5 text-accent" />
              <div>
                <p className="font-semibold">Full season {season}</p>
                <p className="text-xs text-muted">Season packs — download every episode at once</p>
              </div>
            </button>
            <div className="space-y-1">
              {seasonObj?.episodes.map((ep) => (
                <EpisodeRow key={ep.episode} ep={ep} season={season!} active={episode === ep.episode} onSelect={() => setEpisode(ep.episode)} />
              ))}
            </div>
          </section>
        )}

        <section ref={sourcesRef} aria-label="Sources" className={cn('space-y-4 scroll-mt-24', !isSeries && 'lg:col-span-2')}>
          <div className="flex flex-wrap items-end justify-between gap-3">
            <div>
              <h2 className="text-2xl font-bold">
                Sources {epLabel && <span className="text-muted">· {epLabel}</span>}
              </h2>
              <p className="text-sm text-muted">
                {releases.data
                  ? `${list.length} from Prowlarr · ${(releases.data.tookMs / 1000).toFixed(1)}s`
                  : releases.error
                    ? 'Search unavailable'
                    : 'Searching Prowlarr…'}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {releases.data?.indexerErrors.length ? (
                <Chip size="sm" color="warning" variant="soft">
                  {releases.data.indexerErrors.length} indexer{releases.data.indexerErrors.length > 1 ? 's' : ''} failed
                </Chip>
              ) : null}
              <Button size="sm" variant="ghost" onPress={() => releases.refetch()} isDisabled={releases.isFetching}>
                <RotateCcw className={cn('size-4', releases.isFetching && 'animate-spin')} /> Refresh
              </Button>
            </div>
          </div>
          <div className="rounded-2xl bg-surface/60 p-1 ring-1 ring-white/5">
            {releases.isLoading ? (
              <div className="space-y-2 p-3">
                {Array.from({ length: 5 }, (_, i) => (
                  <div key={i} className="h-16 rounded-lg skeleton-shine" />
                ))}
              </div>
            ) : releases.error ? (
              <ErrorState error={releases.error} onRetry={() => releases.refetch()} />
            ) : (
              <ReleaseList
                releases={list}
                ctx={{ imdbId: id, type, season, episode }}
                empty={
                  <EmptyState icon={SearchX} title="No sources found">
                    None of your indexers returned results{epLabel ? ` for ${epLabel}` : ''}. Try refreshing or enabling more indexers.
                  </EmptyState>
                }
              />
            )}
          </div>
        </section>
      </div>
    </div>
  )
}
