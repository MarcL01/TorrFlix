import { useEffect } from 'react'
import type { QueryClient } from '@tanstack/react-query'
import { queryClient as defaultClient } from './queryClient'
import type {
  IndexersSyncedEvent,
  InterfaceStatusEvent,
  Release,
  SearchResult,
  Torrent,
  TorrentProgressEvent,
  TorrentRemovedEvent,
} from './gen/model'

type Wrapped<T> = { data: T; status: number; headers: Headers }
type ReleaseState = Release['state']

/** Same mapping the server uses for `Release.state`. */
export function releaseStateOf(t: Pick<Torrent, 'status' | 'mode'>): ReleaseState {
  switch (t.status) {
    case 'completed':
      return 'completed'
    case 'error':
      return 'error'
    case 'paused':
      return 'paused'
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

/** Dispatched on `window` with `detail: InterfaceStatusEvent` for the connectivity banner. */
export const INTERFACE_EVENT = 'torrflix:interface'

const TORRENTS = '/api/torrents'
const isSearchKey = (k: readonly unknown[]) =>
  typeof k[0] === 'string' && (k[0] === '/api/search' || /^\/api\/meta\/[^/]+\/[^/]+\/releases/.test(k[0]))

function patchLists(qc: QueryClient, fn: (list: Torrent[], mode?: string) => Torrent[]) {
  qc.setQueriesData<Wrapped<Torrent[]>>({ queryKey: [TORRENTS], exact: false, predicate: (q) => q.queryKey[0] === TORRENTS }, (old) => {
    if (!old || !Array.isArray(old.data)) return old
    return { ...old, data: fn(old.data) }
  })
}

function patchReleases(qc: QueryClient, match: (r: Release) => boolean, patch: (r: Release) => Release) {
  qc.setQueriesData<Wrapped<SearchResult>>({ predicate: (q) => isSearchKey(q.queryKey) }, (old) => {
    if (!old?.data) return old
    const data = old.data
    const mapRel = (rs: Release[]) => (rs.some(match) ? rs.map((r) => (match(r) ? patch(r) : r)) : rs)
    return {
      ...old,
      data: {
        ...data,
        titles: data.titles.map((t) => ({ ...t, releases: mapRel(t.releases) })),
        unmatched: mapRel(data.unmatched),
      },
    }
  })
}

function applyTorrent(qc: QueryClient, t: Torrent, isNew: boolean) {
  qc.setQueryData<Wrapped<Torrent>>([`${TORRENTS}/${t.id}`], (old) => ({
    data: t,
    status: 200,
    headers: old?.headers ?? new Headers(),
  }))
  patchLists(qc, (list) => {
    const i = list.findIndex((x) => x.id === t.id)
    if (i >= 0) return list.map((x) => (x.id === t.id ? t : x))
    return isNew ? [t, ...list] : list
  })
  const state = releaseStateOf(t)
  patchReleases(
    qc,
    (r) => r.torrentId === t.id || (!!r.infoHash && r.infoHash.toLowerCase() === t.infoHash.toLowerCase()),
    (r) => ({ ...r, state, torrentId: t.id, progress: t.progress }),
  )
}

function applyProgress(qc: QueryClient, p: TorrentProgressEvent) {
  const merge = (t: Torrent): Torrent => ({
    ...t,
    bytesCompleted: p.bytesCompleted,
    progress: p.progress,
    downRate: p.downRate,
    peers: p.peers,
    eta: p.eta,
    status: p.status as Torrent['status'],
  })
  qc.setQueryData<Wrapped<Torrent>>([`${TORRENTS}/${p.id}`], (old) => (old ? { ...old, data: merge(old.data) } : old))
  patchLists(qc, (list) => (list.some((x) => x.id === p.id) ? list.map((x) => (x.id === p.id ? merge(x) : x)) : list))
  patchReleases(
    qc,
    (r) => r.torrentId === p.id,
    (r) => ({
      ...r,
      progress: p.progress,
      state: releaseStateOf({ status: p.status as Torrent['status'], mode: r.state === 'playing' ? 'play' : 'download' }),
    }),
  )
}

function applyRemoved(qc: QueryClient, e: TorrentRemovedEvent) {
  qc.removeQueries({ queryKey: [`${TORRENTS}/${e.id}`] })
  patchLists(qc, (list) => list.filter((x) => x.id !== e.id))
  patchReleases(
    qc,
    (r) => r.torrentId === e.id,
    (r) => ({ ...r, state: 'none', torrentId: undefined, progress: undefined }),
  )
  void qc.invalidateQueries({ queryKey: ['/api/catalog/home'] })
}

let source: EventSource | null = null
let users = 0

function connect(qc: QueryClient) {
  if (source) return
  const es = new EventSource('/api/events', { withCredentials: true })
  const on = <T>(name: string, fn: (d: T) => void) =>
    es.addEventListener(name, (ev) => {
      try {
        fn(JSON.parse((ev as MessageEvent<string>).data) as T)
      } catch {
        /* ignore malformed event */
      }
    })
  on<Torrent>('torrent.added', (t) => applyTorrent(qc, t, true))
  on<Torrent>('torrent.updated', (t) => applyTorrent(qc, t, false))
  on<TorrentProgressEvent>('torrent.progress', (p) => applyProgress(qc, p))
  on<TorrentRemovedEvent>('torrent.removed', (e) => applyRemoved(qc, e))
  on<InterfaceStatusEvent>('interface.status', (e) => {
    window.dispatchEvent(new CustomEvent(INTERFACE_EVENT, { detail: e }))
    void qc.invalidateQueries({ queryKey: ['/api/system'] })
  })
  on<IndexersSyncedEvent>('indexers.synced', () => {
    void qc.invalidateQueries({ queryKey: ['/api/indexers'] })
  })
  // EventSource reconnects by itself; resync caches once it is back.
  es.addEventListener('open', () => {
    void qc.invalidateQueries({ queryKey: [TORRENTS] })
  })
  source = es
}

function disconnect() {
  source?.close()
  source = null
}

/**
 * Subscribes the whole app to `/api/events` (one shared EventSource) and patches the
 * TanStack Query caches: torrent lists/details and `release.state/progress` in search results.
 * Mount it once near the app root, after login.
 */
export function useTorrentEvents(qc: QueryClient = defaultClient) {
  useEffect(() => {
    users++
    connect(qc)
    return () => {
      users--
      if (users === 0) disconnect()
    }
  }, [qc])
}
