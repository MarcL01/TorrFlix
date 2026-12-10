import { useEffect } from 'react'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { api, ApiError } from './client'
import type {
  AddTorrentInput,
  HomeCatalog,
  KeptDownload,
  Indexer,
  MetaDetail,
  MetaItem,
  MetaType,
  MetadataSettings,
  Playback,
  Profile,
  ProfileInput,
  ProwlarrSettings,
  ProwlarrTestResult,
  Release,
  ReleaseState,
  SearchResult,
  TitleLibrary,
  SetupStatus,
  SetupInput,
  SetupResult,
  NetInterface,
  DirCheck,
  SystemInfo,
  StartJob,
  Torrent,
  TorrentStatus,
  User,
} from './types'

export const qk = {
  setup: ['setup'] as const,
  me: ['me'] as const,
  system: ['system'] as const,
  home: ['home'] as const,
  watchNow: ['watch-now'] as const,
  search: (q: string, type: string) => ['search', q, type] as const,
  suggest: (q: string, type: string) => ['suggest', q, type] as const,
  meta: (type: MetaType, id: string) => ['meta', type, id] as const,
  library: (type: MetaType, id: string) => ['library', type, id] as const,
  releases: (type: MetaType, id: string, season?: number, episode?: number) =>
    ['releases', type, id, season ?? null, episode ?? null] as const,
  torrents: ['torrents'] as const,
  torrent: (id: number) => ['torrent', id] as const,
  kept: ['kept'] as const,
  prowlarr: ['settings', 'prowlarr'] as const,
  metadata: ['settings', 'metadata'] as const,
  indexers: ['indexers'] as const,
  profiles: ['profiles'] as const,
}

const ACTIVE: TorrentStatus[] = ['resolving', 'fetching_metadata', 'queued', 'downloading']
export const isActive = (s: TorrentStatus) => ACTIVE.includes(s)

/* ── Session ─────────────────────────────────────────────── */

export const useSetupStatus = () =>
  useQuery({ queryKey: qk.setup, queryFn: () => api<SetupStatus>('GET', '/api/setup'), staleTime: 60_000 })

export const useMe = () =>
  useQuery({
    queryKey: qk.me,
    queryFn: () => api<User>('GET', '/api/auth/me'),
    retry: (n, e) => !(e instanceof ApiError && e.status === 401) && n < 1,
    staleTime: 5 * 60_000,
  })

export function useSetup() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (b: SetupInput) => {
      const before = b.config ? (await api<{ bootId: string }>('GET', '/api/health')).bootId : ''
      const res = await api<SetupResult>('POST', '/api/setup', b)
      if (res.restarting) await waitForRestart(before)
      return res
    },
    onSuccess: async (res) => {
      if (res.restarting) {
        // A new server process: start from a clean cache.
        qc.removeQueries()
        await qc.fetchQuery({ queryKey: qk.setup, queryFn: () => api<SetupStatus>('GET', '/api/setup') })
        return
      }
      if (res.user) qc.setQueryData(qk.me, res.user)
      qc.setQueryData<SetupStatus>(qk.setup, (s) => (s ? { ...s, needsSetup: false, needsAccount: false } : s))
    },
  })
}

/** Resolves once /api/health answers with a bootId other than `before` (the server restarted). */
async function waitForRestart(before: string, timeoutMs = 90_000) {
  const until = Date.now() + timeoutMs
  while (Date.now() < until) {
    await new Promise((r) => setTimeout(r, 600))
    try {
      const h = await api<{ bootId: string }>('GET', '/api/health')
      if (h.bootId && h.bootId !== before) return
    } catch {
      // Down while restarting.
    }
  }
  throw new Error('TorrFlix didn’t come back after restarting. Check the server log, then reload this page.')
}

export const useSetupInterfaces = (enabled: boolean) =>
  useQuery({
    queryKey: ['setup', 'interfaces'],
    queryFn: () => api<{ interfaces: NetInterface[] }>('GET', '/api/setup/interfaces').then((r) => r.interfaces),
    enabled,
    staleTime: 10_000,
  })

export const useCheckDir = (path: string, enabled: boolean) =>
  useQuery({
    queryKey: ['setup', 'dir', path],
    queryFn: () => api<DirCheck>('POST', '/api/setup/check-dir', { path }),
    enabled: enabled && path.trim() !== '',
    placeholderData: keepPreviousData,
    staleTime: 5_000,
  })

export function useLogin() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: { username: string; password: string }) => api<User>('POST', '/api/auth/login', b),
    onSuccess: (u) => qc.setQueryData(qk.me, u),
  })
}

export function useLogout() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api<void>('POST', '/api/auth/logout'),
    onSettled: () => {
      qc.clear()
      window.location.assign('/login')
    },
  })
}

/* ── Profiles ────────────────────────────────────────────── */

export const useProfiles = () =>
  useQuery({ queryKey: qk.profiles, queryFn: () => api<Profile[]>('GET', '/api/profiles') })

/** The active profile (null until picked). */
export const useProfile = () => useMe().data?.profile ?? null
export const useIsOwner = () => useProfile()?.isOwner ?? false

export function useSelectProfile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, pin }: { id: number; pin?: string }) =>
      api<Profile>('POST', `/api/profiles/${id}/select`, pin ? { pin } : {}),
    onSuccess: (p) => {
      // Continue Watching, resume points and anything else per-profile must not leak across.
      qc.removeQueries({ predicate: (q) => !['setup', 'me', 'profiles'].includes(String(q.queryKey[0])) })
      qc.setQueryData<User>(qk.me, (u) => (u ? { ...u, profile: p } : u))
    },
  })
}

export function useCreateProfile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: ProfileInput) => api<Profile>('POST', '/api/profiles', b),
    onSuccess: (p) => qc.setQueryData<Profile[]>(qk.profiles, (l) => (l ? [...l, p] : [p])),
  })
}

export function useUpdateProfile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, ...b }: { id: number; name?: string; avatar?: ProfileInput['avatar']; pin?: string }) =>
      api<Profile>('PUT', `/api/profiles/${id}`, b),
    onSuccess: (p) => {
      qc.setQueryData<Profile[]>(qk.profiles, (l) => l?.map((x) => (x.id === p.id ? p : x)))
      qc.setQueryData<User>(qk.me, (u) => (u?.profile?.id === p.id ? { ...u, profile: p } : u))
    },
  })
}

export function useDeleteProfile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api<void>('DELETE', `/api/profiles/${id}`),
    onSuccess: (_v, id) => qc.setQueryData<Profile[]>(qk.profiles, (l) => l?.filter((x) => x.id !== id)),
  })
}

export const useSystem = () =>
  useQuery({ queryKey: qk.system, queryFn: () => api<SystemInfo>('GET', '/api/system'), refetchInterval: 30_000 })

/* ── Browse ──────────────────────────────────────────────── */

export const useHome = () =>
  useQuery({ queryKey: qk.home, queryFn: () => api<HomeCatalog>('GET', '/api/catalog/home'), staleTime: 5 * 60_000 })

/**
 * Asks Prowlarr again for a search the server answers from saved results
 * (source=refresh), and puts the fresh answer where the page reads it.
 */
function useResearchKey(key: readonly unknown[], url: (source: 'refresh') => string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api<SearchResult>('GET', url('refresh')),
    onSuccess: (d) => qc.setQueryData(key, d),
  })
}

const searchURL = (q: string, type: 'all' | MetaType, source: string) =>
  `/api/search?q=${encodeURIComponent(q)}&type=${type}&source=${source}`

/** A text search; saved results come back if it was searched before (see `searchedAt`, `cached`). */
export const useSearch = (q: string, type: 'all' | MetaType) =>
  useQuery({
    queryKey: qk.search(q, type),
    queryFn: () => api<SearchResult>('GET', searchURL(q, type, 'auto')),
    enabled: q.trim().length > 1,
    placeholderData: keepPreviousData,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })

/** Titles matching what is being typed, from Cinemeta (never asks Prowlarr). */
export const useSuggest = (q: string, type: 'all' | MetaType) =>
  useQuery({
    queryKey: qk.suggest(q, type),
    // Tagged with its query: the previous answer shows while the next loads only if it still fits.
    queryFn: () => api<{ items: MetaItem[] }>('GET', `/api/meta/suggest?${new URLSearchParams({ q, type })}`).then((r) => ({ q, items: r.items })),
    enabled: q.length > 1,
    placeholderData: keepPreviousData,
    staleTime: 10 * 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })

export const useMeta = (type: MetaType, id: string) =>
  useQuery({
    queryKey: qk.meta(type, id),
    queryFn: () => api<MetaDetail>('GET', `/api/meta/${type}/${id}`),
    staleTime: 60 * 60_000,
  })

/** What the library holds of a title and how far this profile got; always fresh (it changes as you watch). */
export const useTitleLibrary = (type: MetaType, id: string) =>
  useQuery({
    queryKey: qk.library(type, id),
    queryFn: () => api<TitleLibrary>('GET', `/api/meta/${type}/${id}/library`),
    refetchOnMount: 'always',
  })

/** Searches Prowlarr again for `useSearch(q, type)`. */
export const useResearch = (q: string, type: 'all' | MetaType) => useResearchKey(qk.search(q, type), (s) => searchURL(q, type, s))

const releasesURL = (type: MetaType, id: string, season: number | undefined, episode: number | undefined, source: string) => {
  const p = new URLSearchParams({ source })
  if (season != null) p.set('season', String(season))
  if (episode != null) p.set('episode', String(episode))
  return `/api/meta/${type}/${id}/releases?${p}`
}

/**
 * A title's sources. Saved results come back if it was searched before;
 * with `savedOnly` (the library already has it) Prowlarr isn't asked at all,
 * and `searchedAt` is absent when nothing was saved.
 */
export const useTitleReleases = (type: MetaType, id: string, season?: number, episode?: number, enabled = true, savedOnly = false) =>
  useQuery({
    queryKey: qk.releases(type, id, season, episode),
    queryFn: () => api<SearchResult>('GET', releasesURL(type, id, season, episode, savedOnly ? 'cache' : 'auto')),
    enabled,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })

/** Searches Prowlarr again for `useTitleReleases(type, id, season, episode)`. */
export const useResearchReleases = (type: MetaType, id: string, season?: number, episode?: number) =>
  useResearchKey(qk.releases(type, id, season, episode), (s) => releasesURL(type, id, season, episode, s))

/* ── Torrents ────────────────────────────────────────────── */

export const useTorrents = () =>
  useQuery({
    queryKey: qk.torrents,
    queryFn: () => api<Torrent[]>('GET', '/api/torrents'),
    // SSE patches this cache live; polling is only a safety net while something is moving.
    refetchInterval: (q) => (q.state.data?.some((t) => isActive(t.status)) ? 4000 : 30_000),
  })

/** `pollMs`: also refetch that often (live events carry peers and speed, but not each file's progress). */
export const useTorrent = (id: number, pollMs: number | false = false) =>
  useQuery({ queryKey: qk.torrent(id), queryFn: () => api<Torrent>('GET', `/api/torrents/${id}`), refetchInterval: pollMs })

/** A torrent just added from a magnet: polls until peers have sent its file list. */
export const useTorrentFiles = (id: number | undefined) =>
  useQuery({
    queryKey: qk.torrent(id ?? 0),
    queryFn: () => api<Torrent>('GET', `/api/torrents/${id}`),
    enabled: id != null,
    refetchInterval: (q) => {
      const t = q.state.data
      return !t || (t.files.length === 0 && t.status !== 'error') ? 1500 : false
    },
  })

/** Patch every cached release that refers to this torrent (search + title pages). */
export function patchReleaseState(
  qc: QueryClient,
  match: { guid?: string; infoHash?: string; torrentId?: number },
  patch: Partial<Pick<Release, 'state' | 'torrentId' | 'progress'>>,
) {
  const keys = Object.keys(patch) as (keyof typeof patch)[]
  const hit = (r: Release) =>
    ((match.guid && r.guid === match.guid) ||
      (match.infoHash && r.infoHash === match.infoHash) ||
      (match.torrentId != null && r.torrentId === match.torrentId)) &&
    keys.some((k) => r[k] !== patch[k])
  // Runs for every torrent on every progress tick: lists (and caches) nothing changes in stay as they are.
  const fixAll = (rs: Release[]) => (rs.some(hit) ? rs.map((r) => (hit(r) ? { ...r, ...patch } : r)) : rs)
  for (const prefix of ['search', 'releases']) {
    for (const [key, d] of qc.getQueriesData<SearchResult>({ queryKey: [prefix] })) {
      if (!d) continue
      const titles = d.titles.map((t) => {
        const releases = fixAll(t.releases)
        return releases === t.releases ? t : { ...t, releases }
      })
      const unmatched = fixAll(d.unmatched)
      if (unmatched !== d.unmatched || titles.some((t, i) => t !== d.titles[i])) qc.setQueryData<SearchResult>(key, { ...d, titles, unmatched })
    }
  }
}

export function stateFromTorrent(t: Pick<Torrent, 'status' | 'mode'>): ReleaseState {
  switch (t.status) {
    case 'completed':
      return 'completed'
    case 'paused':
      return 'paused'
    case 'error':
      return 'error'
    case 'waiting_interface':
      return 'waiting_interface'
    case 'downloading':
      return t.mode === 'play' ? 'playing' : 'downloading'
    case 'removed':
      return 'none'
    default:
      return 'queued'
  }
}

/**
 * Starts a release as a background job and checks back until it's done. Getting a
 * release from Prowlarr can take a minute, longer than a proxy such as Cloudflare
 * keeps one request open; each check-back waits at most 20 s on the server.
 */
async function startFromRelease(b: AddTorrentInput): Promise<Torrent> {
  let job = await api<StartJob>('POST', '/api/torrent-starts', b)
  // The server gives up on a start after 3 minutes; 20 checks of 20 s cover that.
  for (let i = 0; !job.done && i < 20; i++) job = await api<StartJob>('GET', `/api/torrent-starts/${job.id}`)
  if (job.error) throw new ApiError({ status: job.error.status, type: job.error.type, detail: job.error.detail })
  if (!job.torrent) throw new ApiError({ status: 504, detail: 'Starting this took too long. Try again.' })
  return job.torrent
}

export function useAddTorrent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: AddTorrentInput) => (b.guid ? startFromRelease(b) : api<Torrent>('POST', '/api/torrents', b)),
    // Optimistic: the button flips to "Starting…" the instant it's pressed.
    onMutate: (b) => {
      if (b.mode === 'download' && b.guid) patchReleaseState(qc, { guid: b.guid }, { state: 'queued', progress: 0 })
    },
    onSuccess: (t, b) => {
      if (b.guid)
        patchReleaseState(qc, { guid: b.guid }, { state: stateFromTorrent(t), torrentId: t.id, progress: t.progress })
      qc.setQueryData<Torrent[]>(qk.torrents, (l) => (l ? [t, ...l.filter((x) => x.id !== t.id)] : [t]))
      qc.invalidateQueries({ queryKey: qk.home })
    },
    onError: (_e, b) => {
      if (b.guid) patchReleaseState(qc, { guid: b.guid }, { state: 'none', progress: undefined })
    },
  })
}

function useTorrentAction(action: 'pause' | 'resume' | 'promote') {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api<Torrent>('POST', `/api/torrents/${id}/${action}`),
    onSuccess: (t) => {
      qc.setQueryData<Torrent[]>(qk.torrents, (l) => l?.map((x) => (x.id === t.id ? t : x)))
      qc.setQueryData(qk.torrent(t.id), t)
      patchReleaseState(qc, { torrentId: t.id }, { state: stateFromTorrent(t), progress: t.progress })
    },
  })
}
export const usePauseTorrent = () => useTorrentAction('pause')
export const useResumeTorrent = () => useTorrentAction('resume')
export const usePromoteTorrent = () => useTorrentAction('promote')

export function useDeleteTorrent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, deleteFiles }: { id: number; deleteFiles: boolean }) =>
      api<void>('DELETE', `/api/torrents/${id}?deleteFiles=${deleteFiles}`),
    onSuccess: (_v, { id }) => {
      qc.setQueryData<Torrent[]>(qk.torrents, (l) => l?.filter((x) => x.id !== id))
      patchReleaseState(qc, { torrentId: id }, { state: 'none', torrentId: undefined, progress: undefined })
      qc.invalidateQueries({ queryKey: qk.home })
      qc.invalidateQueries({ queryKey: qk.kept })
      qc.invalidateQueries({ queryKey: qk.system })
    },
  })
}

/** Downloads that can be streamed now, one card per title, most recently added or watched first. */
export function useWatchNow() {
  const qc = useQueryClient()
  const { data: torrents } = useTorrents()
  // Refetch when a download is added, removed, or gets its file list / finishes.
  const sig = (torrents ?? []).map((t) => `${t.id}:${t.status}:${t.files.length}`).join(',')
  useEffect(() => {
    qc.invalidateQueries({ queryKey: qk.watchNow })
  }, [sig, qc])
  return useQuery({ queryKey: qk.watchNow, queryFn: () => api<MetaItem[]>('GET', '/api/catalog/watch-now') })
}

/** A signed link that saves a file (or, without one, every finished file as a zip) with no login cookie. */
export const useDownloadLink = (id: number, file: number | undefined, enabled: boolean) =>
  useQuery({
    queryKey: ['download-link', id, file ?? -1],
    queryFn: () => api<{ url: string }>('POST', `/api/torrents/${id}/download-link?file=${file ?? -1}`).then((r) => r.url),
    enabled,
    staleTime: 60 * 60_000, // signed for 12 hours
  })

/** Removed downloads whose files were kept on disk. */
export const useKept = () => useQuery({ queryKey: qk.kept, queryFn: () => api<KeptDownload[]>('GET', '/api/kept') })

/** Deletes kept files from disk, or (deleteFiles false) only stops listing them. */
export function useDeleteKept() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, deleteFiles }: { id: number; deleteFiles: boolean }) =>
      api<void>('DELETE', `/api/kept/${id}?deleteFiles=${deleteFiles}`),
    onSuccess: (_v, { id }) => qc.setQueryData<KeptDownload[]>(qk.kept, (l) => l?.filter((x) => x.id !== id)),
  })
}

export function useSelectFiles() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, selected }: { id: number; selected: number[] }) =>
      api<Torrent>('PUT', `/api/torrents/${id}/files`, { selected }),
    onSuccess: (t) => {
      qc.setQueryData(qk.torrent(t.id), t)
      qc.setQueryData<Torrent[]>(qk.torrents, (l) => l?.map((x) => (x.id === t.id ? t : x)))
    },
  })
}

export const usePlayback = (torrentId: number, fileIndex: number) =>
  useQuery({
    queryKey: ['playback', torrentId, fileIndex],
    queryFn: () => api<Playback>('POST', `/api/torrents/${torrentId}/files/${fileIndex}/play`),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: 1,
  })

export const useSaveProgress = () => {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: { torrentId: number; fileIndex: number; positionSec: number; durationSec: number; imdbId?: string }) =>
      api<void>('PUT', '/api/progress', b),
    // Continue Watching and the title pages show this position: refetch them, so
    // coming back from the player (whose last save lands as it closes) is current.
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: qk.home })
      void qc.invalidateQueries({ queryKey: ['library'] })
    },
  })
}

/* ── Settings ────────────────────────────────────────────── */

export const useProwlarr = () =>
  useQuery({ queryKey: qk.prowlarr, queryFn: () => api<ProwlarrSettings>('GET', '/api/settings/prowlarr') })

export const useTestProwlarr = () =>
  useMutation({
    mutationFn: (b: { url: string; apiKey?: string }) =>
      api<ProwlarrTestResult>('POST', '/api/settings/prowlarr/test', b),
  })

export function useSaveProwlarr() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: { url: string; apiKey?: string }) =>
      api<ProwlarrSettings & { indexers: Indexer[] }>('PUT', '/api/settings/prowlarr', b),
    onSuccess: ({ indexers, ...s }) => {
      qc.setQueryData(qk.prowlarr, s)
      qc.setQueryData(qk.indexers, indexers)
      qc.invalidateQueries({ queryKey: ['search'] })
    },
  })
}

export const useIndexers = (enabled = true) =>
  useQuery({ queryKey: qk.indexers, queryFn: () => api<Indexer[]>('GET', '/api/indexers'), enabled })

export function useSyncIndexers() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api<Indexer[]>('POST', '/api/indexers/sync'),
    onSuccess: (l) => qc.setQueryData(qk.indexers, l),
  })
}

export function useIndexerSelection() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (excludedIds: number[]) => api<Indexer[]>('PUT', '/api/indexers/selection', { excludedIds }),
    onMutate: (excludedIds) => {
      qc.setQueryData<Indexer[]>(qk.indexers, (l) => l?.map((i) => ({ ...i, excluded: excludedIds.includes(i.id) })))
    },
    onSuccess: (l) => {
      qc.setQueryData(qk.indexers, l)
      qc.invalidateQueries({ queryKey: ['search'] })
    },
    // The ticks were flipped before the server answered: back to what it has.
    onError: () => qc.invalidateQueries({ queryKey: qk.indexers }),
  })
}

export const useMetadataSettings = () =>
  useQuery({ queryKey: qk.metadata, queryFn: () => api<MetadataSettings>('GET', '/api/settings/metadata') })

export function useSaveMetadata() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: { tmdbKey?: string; traktClientId?: string }) =>
      api<MetadataSettings>('PUT', '/api/settings/metadata', b),
    onSuccess: (s) => {
      qc.setQueryData(qk.metadata, s)
      qc.invalidateQueries({ queryKey: qk.home })
    },
  })
}

/**
 * The torrents list (live via SSE, polling as fallback) is the single source of
 * truth for download state. Mirror it into every cached search/title result so
 * each Download button tracks reality without its own subscription.
 */
export function useSyncReleaseStates() {
  const qc = useQueryClient()
  const { data } = useTorrents()
  useEffect(() => {
    if (!data) return
    for (const t of data) {
      patchReleaseState(qc, { torrentId: t.id, infoHash: t.infoHash }, { state: stateFromTorrent(t), torrentId: t.id, progress: t.progress })
    }
  }, [data, qc])
}
