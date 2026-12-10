import { Button, Chip, ListBox, Select, Spinner, toast } from '@heroui/react'
import { ArrowLeft, HardDriveDownload, ListVideo, Layers, Play, RotateCcw, Search, SearchX, Star } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { Artwork, TitleLogo } from '@/components/Artwork'
import { ReleaseList } from '@/components/ReleaseList'
import { EmptyState, ErrorState } from '@/components/States'
import { useAddTorrent, useMeta, useResearchReleases, useTitleLibrary, useTitleReleases } from '@/data/hooks'
import type { Episode, LibraryEntry, MetaType } from '@/data/types'
import { agoLong, cn, eta, pct } from '@/lib/format'
import { bestRelease, episodeLabel, nextEpisode, watchHref } from '@/lib/media'
import { Marquee } from '@/components/Marquee'
import { useHeroTrailer } from '@/components/Trailer'
import { ImdbLink } from '@/components/ImdbLink'

/** How far into an entry, 0..1 (a finished one counts as whole). */
const progressOf = (e?: LibraryEntry) => (!e ? 0 : e.finished ? 1 : e.durationSec > 0 ? Math.min(1, e.positionSec / e.durationSec) : 0)

function EpisodeRow({
  ep,
  season,
  active,
  entry,
  onSelect,
  onPlay,
}: {
  ep: Episode
  season: number
  active: boolean
  entry?: LibraryEntry
  onSelect: () => void
  onPlay: () => void
}) {
  const prog = progressOf(entry)
  const status = [
    entry?.finished ? 'Watched' : prog > 0 && entry ? `${eta(entry.durationSec - entry.positionSec)} left` : null,
    entry?.downloaded ? 'Downloaded' : null,
  ].filter(Boolean)
  return (
    // The thumbnail plays the episode; the rest of the row picks it (and shows its sources).
    <div
      onClick={onSelect}
      className={cn(
        'group grid w-full cursor-pointer grid-cols-[2rem_8rem_1fr] items-center gap-4 rounded-xl border px-3 py-3 text-left transition-colors sm:grid-cols-[2.5rem_10rem_1fr]',
        active ? 'border-white/20 bg-surface-secondary' : 'border-transparent hover:bg-surface',
      )}
    >
      <span className={cn('text-center text-2xl font-bold tabular-nums', active ? 'text-white' : 'text-muted')}>{ep.episode}</span>
      <button
        type="button"
        aria-label={`Play ${episodeLabel(season, ep.episode)}${entry && prog > 0 && !entry.finished ? ' (resume)' : ''}`}
        onClick={(e) => {
          e.stopPropagation()
          onPlay()
        }}
        className="group/thumb relative block rounded-md outline-none focus-visible:ring-2 focus-visible:ring-white/80"
      >
        <Artwork src={ep.thumbnail} alt={`S${season}E${ep.episode}`} className="aspect-video w-full rounded-md" />
        <span className="absolute inset-0 grid place-items-center opacity-0 transition-opacity group-hover/thumb:opacity-100 group-focus-visible/thumb:opacity-100">
          <span className="grid size-9 place-items-center rounded-full border border-white/80 bg-black/60">
            <Play className="ml-0.5 size-4 fill-white text-white" />
          </span>
        </span>
        {prog > 0 && (
          <span className="absolute inset-x-1.5 bottom-1.5 h-1 overflow-hidden rounded-full bg-black/60">
            <span className="block h-full rounded-full bg-accent" style={{ width: pct(prog) }} />
          </span>
        )}
      </button>
      <button type="button" onClick={onSelect} aria-pressed={active} className="min-w-0 space-y-1 text-left outline-none focus-visible:underline">
        <Marquee className="font-semibold">{ep.name}</Marquee>
        {status.length > 0 && <p className="text-xs font-medium text-accent">{status.join(' · ')}</p>}
        {ep.overview && <p className="line-clamp-2 text-sm text-muted">{ep.overview}</p>}
      </button>
    </div>
  )
}

/** One page per title: going from one title to another (a suggestion's link) starts fresh, not on the last one's episode. */
export default function TitlePage() {
  const { type, id } = useParams() as { type: MetaType; id: string }
  return <TitleView key={`${type}/${id}`} type={type} id={id} />
}

function TitleView({ type, id }: { type: MetaType; id: string }) {
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const meta = useMeta(type, id)
  const d = meta.data
  // Every trailer Cinemeta lists, in order: one that won't play falls through to the next.
  const trailer = useHeroTrailer(d?.trailers.map((t) => t.youtubeId) ?? [], { manual: true, title: d?.name })
  const isSeries = type === 'series'

  // What is already in the library and how far this profile got.
  const lib = useTitleLibrary(type, id)
  const entries = useMemo(() => lib.data?.entries ?? [], [lib.data])
  const resume = lib.data?.resume
  // Where a series opens: the episode being watched, or the next one after a finished one.
  const landing = useMemo(() => {
    if (!isSeries || !d || !resume?.season || !resume.episode) return undefined
    const here = { season: resume.season, episode: resume.episode }
    return resume.finished ? (nextEpisode(d.seasons, here.season, here.episode) ?? here) : here
  }, [isSeries, d, resume])

  // User's pick; until they choose, the landing episode, else the first season's first episode.
  // episode === undefined means "full season" (packs).
  const [pick, setPick] = useState<{ season: number; episode?: number } | null>(null)
  const firstSeason = d?.seasons.find((s) => s.number > 0)?.number ?? d?.seasons[0]?.number
  const season = isSeries ? (pick?.season ?? landing?.season ?? firstSeason ?? (d ? 1 : undefined)) : undefined
  const episode = isSeries ? (pick ? pick.episode : (landing?.episode ?? 1)) : undefined
  const entryFor = (s?: number, e?: number) => entries.find((x) => x.season === s && x.episode === e)
  // The library's copy of what is selected (a film's, or the selected episode's).
  const sel = isSeries ? (episode != null ? entryFor(season, episode) : undefined) : entries[0]
  const resumable = !!sel && sel.positionSec > 5 && !sel.finished
  const setSeason = (s: number) => setPick({ season: s, episode: 1 })
  const setEpisode = (e?: number) => {
    if (season == null) return
    setPick({ season, episode: e })
    // Below lg, Sources stack under a long episode list — bring them into view.
    if (window.matchMedia('(max-width: 1023px)').matches)
      requestAnimationFrame(() => sourcesRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }))
  }

  // Wait for the library so the search is for the episode the page lands on.
  // What the library already has plays from there: Prowlarr is only asked
  // for more sources on request (saved results still show).
  const sSeason = isSeries ? season : undefined
  const sEpisode = isSeries ? episode : undefined
  const releases = useTitleReleases(type, id, sSeason, sEpisode, (!isSeries || season != null) && !lib.isPending, !!sel)
  const research = useResearchReleases(type, id, sSeason, sEpisode)
  const searched = !!releases.data?.searchedAt
  const searchAgain = () =>
    research.mutate(undefined, { onError: (e) => toast('Search failed', { description: e.message, variant: 'danger' }) })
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

  // What is in the library plays from there (resuming); anything else from the best source.
  const play = () => (sel ? navigate(watchHref(sel, sel.finished)) : playBest())

  // An episode's thumbnail plays it: from the library, else once its sources are in.
  const wantPlay = useRef(false)
  const playEpisode = (e: number) => {
    if (season == null) return
    const en = entryFor(season, e)
    if (en) {
      navigate(watchHref(en, en.finished))
      return
    }
    setPick({ season, episode: e })
    wantPlay.current = true
  }

  // Billboard "Play" lands here with ?play=1 → auto-start once the library (and, if needed, sources) are in.
  const autoplayed = useRef(false)
  useEffect(() => {
    if (lib.isPending) return
    if (params.get('play') === '1' && !autoplayed.current && (sel || (best && !releases.isFetching))) {
      autoplayed.current = true
      setParams((p) => {
        p.delete('play')
        return p
      }, { replace: true })
      play()
    } else if (wantPlay.current && releases.status !== 'pending' && !releases.isFetching) {
      wantPlay.current = false
      playBest() // or, with no sources (or no search), scroll to them
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [best, params, lib.isPending, releases.status, releases.isFetching])

  if (meta.isLoading)
    return (
      <div>
        <div className="h-[70vh] skeleton-shine" />
      </div>
    )
  if (meta.error || !d) return <ErrorState className="pt-40" error={meta.error} onRetry={() => meta.refetch()} />

  const seasonObj = d.seasons.find((s) => s.number === season)
  const epLabel = isSeries && season != null ? (episode != null ? episodeLabel(season, episode) : `Season ${season}`) : ''
  const toSources = () => sourcesRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })

  return (
    <div className="pb-24">
      <section className="relative min-h-[72vh] w-full overflow-hidden">
        <Artwork src={d.background ?? d.poster} alt="" eager className="absolute inset-0 size-full" />
        {trailer.layer}
        <div className="fade-left absolute inset-0" />
        <div className="fade-bottom absolute inset-x-0 bottom-0 h-3/5" />
        <Button isIconOnly variant="ghost" aria-label="Back" onPress={() => navigate(-1)} className="absolute left-[var(--gutter)] top-[calc(5rem+env(safe-area-inset-top))] z-10 bg-black/40 text-white backdrop-blur lg:top-[calc(6rem+env(safe-area-inset-top))]">
          <ArrowLeft className="size-5" />
        </Button>
        {trailer.controls && (
          // Phones: across from the back button (the buttons fill the bottom); wider: bottom right, clear of the text.
          <div className="absolute right-[var(--gutter)] top-[calc(5rem+env(safe-area-inset-top))] z-10 sm:bottom-10 sm:top-auto">{trailer.controls}</div>
        )}
        {/* pt clears the fixed nav + back button so tall content never slides under them on phones */}
        <div className="relative flex min-h-[72vh] flex-col justify-end gap-4 px-[var(--gutter)] pb-8 pt-36 sm:gap-5 sm:pb-10 sm:max-w-[min(48rem,66vw)] lg:pt-40">
          <TitleLogo src={d.logo} name={d.name} className="animate-fade-up" />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm font-medium text-white/85">
            {d.rating != null && (
              <ImdbLink imdbId={d.imdbId} className="inline-flex items-center gap-1 font-bold text-success">
                <Star className="size-4 fill-current" /> {d.rating.toFixed(1)}
              </ImdbLink>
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
          {sel ? (
            <div className="space-y-3 pt-1">
              <div className="flex flex-wrap items-center gap-3">
                <Button size="lg" className="min-w-36 bg-white px-7 text-base font-bold text-black hover:bg-white/80" onPress={play}>
                  <Play className="size-6 fill-current" />
                  {resumable ? 'Resume' : 'Play'}
                  {epLabel ? ` ${epLabel}` : ''}
                </Button>
                {resumable && (
                  <Button size="lg" variant="secondary" className="bg-white/20 font-semibold text-white backdrop-blur hover:bg-white/30" onPress={() => navigate(watchHref(sel, true))}>
                    <RotateCcw className="size-5" /> Start over
                  </Button>
                )}
                <Button size="lg" variant="ghost" className="font-semibold text-white hover:bg-white/10" onPress={toSources}>
                  <ListVideo className="size-5" /> Sources
                </Button>
              </div>
              {resumable ? (
                <div className="flex items-center gap-3 text-sm text-white/75">
                  <span className="h-1 w-40 overflow-hidden rounded-full bg-white/25">
                    <span className="block h-full rounded-full bg-accent" style={{ width: pct(progressOf(sel)) }} />
                  </span>
                  {sel.durationSec > 0 && <span>{eta(sel.durationSec - sel.positionSec)} left</span>}
                </div>
              ) : (
                <p className="text-xs text-white/60">{sel.finished ? 'Watched' : sel.downloaded ? 'Downloaded' : 'In your library'}</p>
              )}
            </div>
          ) : (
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
          )}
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
                <EpisodeRow
                  key={ep.episode}
                  ep={ep}
                  season={season!}
                  active={episode === ep.episode}
                  entry={entryFor(season, ep.episode)}
                  onSelect={() => setEpisode(ep.episode)}
                  onPlay={() => playEpisode(ep.episode)}
                />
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
                {research.isPending
                  ? 'Searching Prowlarr…'
                  : releases.data?.searchedAt
                    ? `${list.length} from Prowlarr · ${releases.data.cached ? `results from ${agoLong(releases.data.searchedAt)}` : 'just now'}`
                    : releases.data
                      ? 'In your library · not searched'
                      : releases.error
                        ? 'Search unavailable'
                        : 'Searching Prowlarr…'}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {releases.data?.indexerErrors.length ? (
                // Failed, or still searching (those results are saved for next time); hover for which.
                <Chip size="sm" color="warning" variant="soft" title={releases.data.indexerErrors.map((e) => `${e.indexer}: ${e.error}`).join(' · ')}>
                  {releases.data.indexerErrors.length} indexer{releases.data.indexerErrors.length > 1 ? 's' : ''} missing
                </Chip>
              ) : null}
              {(searched || releases.error) && (
                <Button size="sm" variant="ghost" onPress={searchAgain} isDisabled={releases.isFetching || research.isPending}>
                  <RotateCcw className={cn('size-4', research.isPending && 'animate-spin')} /> Search again
                </Button>
              )}
            </div>
          </div>
          <div className="rounded-2xl bg-surface/60 p-1 ring-1 ring-white/5">
            {releases.isLoading || (research.isPending && !searched) ? (
              <div className="space-y-2 p-3">
                {Array.from({ length: 5 }, (_, i) => (
                  <div key={i} className="h-16 rounded-lg skeleton-shine" />
                ))}
              </div>
            ) : releases.error ? (
              <ErrorState error={releases.error} onRetry={searchAgain} />
            ) : !searched ? (
              <EmptyState
                icon={HardDriveDownload}
                title="Already in your library"
                action={
                  <Button size="sm" onPress={searchAgain}>
                    <Search className="size-4" /> Find more sources
                  </Button>
                }
              >
                Play it from above. Want another copy, or a better one? Search your indexers.
              </EmptyState>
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
