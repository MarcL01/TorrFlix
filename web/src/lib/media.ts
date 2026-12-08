import { ApiError } from '@/data/client'
import type { LibraryEntry, MetaDetail, MetaItem, Release, Torrent } from '@/data/types'

export const titleHref = (i: Pick<MetaItem, 'type' | 'imdbId'>) => `/title/${i.type}/${i.imdbId}`

/** A downloaded title: its title page, or (a download matched to no title) straight to its video. */
export const watchNowHref = (i: Pick<MetaItem, 'type' | 'imdbId'>, t?: Torrent) => {
  if (i.imdbId) return titleHref(i)
  const v = t?.files.find((f) => f.isVideo && f.selected) ?? t?.files.find((f) => f.isVideo)
  return t && v ? `/watch/${t.id}/${v.index}` : '/downloads'
}

/** "S01E03". */
export const episodeLabel = (season: number, episode: number) =>
  `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`

/** The player for a library entry; `fromStart` ignores the saved position. */
export const watchHref = (e: Pick<LibraryEntry, 'torrentId' | 'fileIndex'>, fromStart = false) =>
  `/watch/${e.torrentId}/${e.fileIndex}${fromStart ? '?from=start' : ''}`

/** The episode after season/episode in the listing (specials aside), if any. */
export function nextEpisode(seasons: MetaDetail['seasons'], season: number, episode: number) {
  const all = seasons
    .filter((s) => s.number > 0)
    .flatMap((s) => s.episodes.map((e) => ({ season: s.number, episode: e.episode })))
    .sort((a, b) => a.season - b.season || a.episode - b.episode)
  return all.find((e) => e.season > season || (e.season === season && e.episode > episode))
}

/** Pick the source most likely to stream well: healthy swarm, sane size, best resolution. */
export function bestRelease(rs: Release[]): Release | undefined {
  const resScore = (r?: string) => (r === '2160p' ? 3 : r === '1080p' ? 4 : r === '720p' ? 2 : 1) // 1080p streams best
  return [...rs]
    .filter((r) => !r.quality.lowQuality && r.seeders > 0)
    .sort((a, b) => resScore(b.quality.resolution) * Math.log2(b.seeders + 2) - resScore(a.quality.resolution) * Math.log2(a.seeders + 2))[0]
}

export function isProwlarrMissing(e: unknown) {
  return e instanceof ApiError && (e.status === 412 || Boolean(e.type?.includes('prowlarr-not-configured')))
}
