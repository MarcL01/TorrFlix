import { useQueryClient } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { isMock } from './client'
import { patchReleaseState, qk } from './hooks'
import type { Torrent } from './types'

/** Server → UI push over `/api/events` (SSE). Event names/payloads per plan §6. */
interface ProgressEvent {
  id: number
  /** Total of the selected files. A magnet link's size is only known once peers send the file list. */
  size: number
  bytesCompleted: number
  progress: number
  downRate: number
  peers: number
  eta?: number
  status: Torrent['status']
}

function upsert(qc: QueryClient, t: Torrent) {
  qc.setQueryData<Torrent[]>(qk.torrents, (l) => (l ? (l.some((x) => x.id === t.id) ? l.map((x) => (x.id === t.id ? t : x)) : [t, ...l]) : l))
  qc.setQueryData(qk.torrent(t.id), t)
}

function progress(qc: QueryClient, p: ProgressEvent) {
  const merge = (t: Torrent): Torrent =>
    t.id === p.id
      ? { ...t, size: p.size > 0 ? p.size : t.size, bytesCompleted: p.bytesCompleted, progress: p.progress, downRate: p.downRate, peers: p.peers, eta: p.eta, status: p.status }
      : t
  qc.setQueryData<Torrent[]>(qk.torrents, (l) => l?.map(merge))
  qc.setQueryData<Torrent>(qk.torrent(p.id), (t) => (t ? merge(t) : t))
}

function removed(qc: QueryClient, id: number) {
  qc.setQueryData<Torrent[]>(qk.torrents, (l) => l?.filter((x) => x.id !== id))
  qc.removeQueries({ queryKey: qk.torrent(id) })
  // Removed elsewhere (another device): its sources in cached searches and title pages are fresh again.
  patchReleaseState(qc, { torrentId: id }, { state: 'none', torrentId: undefined, progress: undefined })
  qc.invalidateQueries({ queryKey: qk.home })
}

let source: EventSource | null = null
let users = 0

function connect(qc: QueryClient) {
  if (source || isMock) return
  const es = new EventSource('/api/events', { withCredentials: true })
  const on = <T,>(name: string, fn: (d: T) => void) =>
    es.addEventListener(name, (ev) => {
      try {
        fn(JSON.parse((ev as MessageEvent<string>).data) as T)
      } catch {
        /* ignore malformed event */
      }
    })
  on<Torrent>('torrent.added', (t) => {
    upsert(qc, t)
    qc.invalidateQueries({ queryKey: qk.home })
  })
  on<Torrent>('torrent.updated', (t) => upsert(qc, t))
  on<ProgressEvent>('torrent.progress', (p) => progress(qc, p))
  on<{ id: number }>('torrent.removed', (e) => removed(qc, e.id))
  on('interface.status', () => qc.invalidateQueries({ queryKey: qk.system }))
  on('indexers.synced', () => qc.invalidateQueries({ queryKey: qk.indexers }))
  // EventSource reconnects on its own; resync once it's back.
  es.addEventListener('open', () => qc.invalidateQueries({ queryKey: qk.torrents }))
  source = es
}

/**
 * One shared EventSource for the signed-in app (the pages and the player).
 * Patches the torrents cache; `useSyncReleaseStates` mirrors that into every
 * Download button.
 */
export function useLiveEvents() {
  const qc = useQueryClient()
  useEffect(() => {
    users++
    connect(qc)
    return () => {
      users--
      // Going from the pages to the player (or back) keeps the connection.
      setTimeout(() => {
        if (users > 0) return
        source?.close()
        source = null
      }, 2000)
    }
  }, [qc])
}
