import { ApiError } from '@/data/client'
import type { MetaItem, Release } from '@/data/types'

export const titleHref = (i: Pick<MetaItem, 'type' | 'imdbId'>) => `/title/${i.type}/${i.imdbId}`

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
