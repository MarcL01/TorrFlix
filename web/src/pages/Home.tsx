import { Button } from '@heroui/react'
import { Info, Play, Star } from 'lucide-react'
import { useMemo } from 'react'
import { Link, useNavigate } from 'react-router'
import { Artwork, TitleLogo } from '@/components/Artwork'
import { ContinueCard, PosterCard, PosterSkeleton } from '@/components/Cards'
import { titleHref, watchNowHref } from '@/lib/media'
import { ErrorState } from '@/components/States'
import { Rail } from '@/components/Rail'
import { useHeroTrailer } from '@/components/Trailer'
import { ImdbLink } from '@/components/ImdbLink'
import { cn } from '@/lib/format'
import { useHome, useTorrents } from '@/data/hooks'
import type { MetaItem } from '@/data/types'

function Billboard({ item }: { item: MetaItem }) {
  const navigate = useNavigate()
  const trailer = useHeroTrailer(item.trailer ? [item.trailer] : [], { title: item.name })
  return (
    <section className="relative h-[78vh] min-h-[520px] w-full overflow-hidden sm:h-[88vh]" aria-label={`Featured: ${item.name}`}>
      <Artwork src={item.background ?? item.poster} alt="" eager className="absolute inset-0 size-full scale-105 animate-[fade-up_1.2s_ease-out_both]" />
      {trailer.layer}
      <div className="fade-left absolute inset-0" />
      <div className="fade-bottom absolute inset-x-0 bottom-0 h-2/5" />
      <div className="absolute inset-x-0 bottom-[14%] space-y-5 px-[var(--gutter)] sm:bottom-[22%] sm:max-w-[min(42rem,60vw)]">
        {/* While the trailer plays the logo shrinks and the blurb steps aside, as on Netflix. */}
        <div className={cn('origin-bottom-left transition-transform duration-700', trailer.playing && 'scale-[0.7]')}>
          <TitleLogo src={item.logo} name={item.name} className="animate-fade-up" />
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm font-medium text-white/85 [animation-delay:120ms] animate-fade-up">
          {item.rating != null && (
            <ImdbLink imdbId={item.imdbId} className="inline-flex items-center gap-1 font-bold text-success">
              <Star className="size-4 fill-current" /> {item.rating.toFixed(1)}
            </ImdbLink>
          )}
          {item.year && <span>{item.year}</span>}
          <span className="rounded border border-white/40 px-1.5 text-xs uppercase tracking-wider">
            {item.type === 'series' ? 'Series' : 'Film'}
          </span>
          {item.genres.slice(0, 3).map((g, i) => (
            <span key={g} className="text-white/70">
              {i > 0 && <span className="mr-3 text-white/30">•</span>}
              {g}
            </span>
          ))}
        </div>
        {item.description && (
          <p
            className={cn(
              'transition-[opacity,max-height] duration-700',
              trailer.playing ? 'max-h-0 opacity-0' : 'max-h-40 opacity-100',
              'line-clamp-3 max-w-xl text-base leading-relaxed text-white/90 text-shadow-hero [animation-delay:200ms] animate-fade-up sm:text-lg',
            )}
          >
            {item.description}
          </p>
        )}
        {/* Phones: the trailer's buttons get their own row (beside Play and More Info they'd cover them). */}
        {trailer.controls && <div className="sm:hidden">{trailer.controls}</div>}
        <div className="flex items-center gap-3 pt-1 [animation-delay:280ms] animate-fade-up">
          <Button
            size="lg"
            className="bg-white px-7 text-base font-bold text-black hover:bg-white/80"
            onPress={() => navigate(`${titleHref(item)}?play=1`)}
          >
            <Play className="size-6 fill-current" /> Play
          </Button>
          <Button size="lg" className="bg-white/20 px-6 text-base font-semibold text-white backdrop-blur-md hover:bg-white/30" onPress={() => navigate(titleHref(item))}>
            <Info className="size-6" /> More Info
          </Button>
        </div>
      </div>
      {trailer.controls && <div className="absolute bottom-[22%] right-[var(--gutter)] z-10 hidden sm:block">{trailer.controls}</div>}
    </section>
  )
}

function HomeSkeleton() {
  return (
    <div>
      <div className="h-[78vh] min-h-[520px] skeleton-shine sm:h-[88vh]" />
      <div className="-mt-24 space-y-10 px-[var(--gutter)]">
        {[0, 1].map((r) => (
          <div key={r} className="space-y-4">
            <div className="h-5 w-48 rounded skeleton-shine" />
            <div className="flex gap-3 overflow-hidden">
              {Array.from({ length: 8 }, (_, i) => (
                <PosterSkeleton key={i} className="w-[clamp(8.5rem,14vw,12.5rem)]" />
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

const posterW = 'w-[clamp(8.5rem,14vw,12.5rem)]'

export default function HomePage() {
  const { data, isLoading, error, refetch } = useHome()
  const { data: torrents } = useTorrents()
  const byId = useMemo(() => new Map((torrents ?? []).map((t) => [t.id, t])), [torrents])

  if (isLoading) return <HomeSkeleton />
  if (error || !data) return <ErrorState className="pt-40" error={error} onRetry={() => refetch()} />

  return (
    <div className="pb-16">
      {data.hero ? <Billboard item={data.hero} /> : <div className="h-28" />}
      <div className={data.hero ? 'relative z-10 -mt-4 space-y-2 sm:-mt-[10vh] lg:-mt-[16vh]' : 'space-y-2'}>
        {data.rows
          .filter((r) => r.items.length > 0)
          .map((row) => (
            <Rail
              key={row.id}
              title={row.title}
              action={
                row.kind === 'downloads' ? (
                  <Link to="/watch-now" className="text-sm font-semibold text-accent-soft-foreground hover:underline">
                    View all
                  </Link>
                ) : undefined
              }
            >
              {row.items.map((it) =>
                row.kind === 'continue' ? (
                  <ContinueCard key={`${it.imdbId}-${it.torrentId}`} item={it} className="w-[clamp(15rem,24vw,21rem)]" />
                ) : (
                  <PosterCard
                    key={`${row.id}-${it.imdbId}`}
                    item={it}
                    torrent={row.kind === 'downloads' && it.torrentId != null ? byId.get(it.torrentId) : undefined}
                    href={row.kind === 'downloads' ? watchNowHref(it, it.torrentId != null ? byId.get(it.torrentId) : undefined) : undefined}
                    className={posterW}
                  />
                ),
              )}
            </Rail>
          ))}
      </div>
    </div>
  )
}
