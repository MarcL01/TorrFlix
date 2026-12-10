// DEV-ONLY in-memory backend (VITE_MOCK=1). Lets the UI be designed before the
// Go server exists. Uses real Cinemeta artwork. Never bundled in production
// (client.ts only imports it behind `import.meta.env.DEV`).
import { ApiError } from './client'
import type {
  HomeCatalog,
  Indexer,
  KeptDownload,
  MetaDetail,
  MetaItem,
  MetaType,
  Profile,
  Release,
  SearchResult,
  Torrent,
  TitleGroup,
} from './types'

const art = (id: string) => ({
  poster: `https://images.metahub.space/poster/medium/${id}/img`,
  background: `https://images.metahub.space/background/medium/${id}/img`,
  logo: `https://images.metahub.space/logo/medium/${id}/img`,
})

type Seed = [id: string, type: MetaType, name: string, year: number, rating: number, genres: string[], desc: string]
const SEEDS: Seed[] = [
  ['tt15239678', 'movie', 'Dune: Part Two', 2024, 8.5, ['Sci-Fi', 'Adventure'], 'Paul Atreides unites with the Fremen while on a path of revenge against the conspirators who destroyed his family.'],
  ['tt1160419', 'movie', 'Dune', 2021, 8.0, ['Sci-Fi', 'Adventure'], 'A noble family becomes embroiled in a war for control over the galaxy’s most valuable asset.'],
  ['tt0816692', 'movie', 'Interstellar', 2014, 8.7, ['Sci-Fi', 'Drama'], 'A team of explorers travel through a wormhole in space in an attempt to ensure humanity’s survival.'],
  ['tt1856101', 'movie', 'Blade Runner 2049', 2017, 8.0, ['Sci-Fi', 'Thriller'], 'A young blade runner’s discovery of a long-buried secret leads him to track down a former blade runner.'],
  ['tt0468569', 'movie', 'The Dark Knight', 2008, 9.0, ['Action', 'Crime'], 'Batman faces the Joker, a criminal mastermind who wants to plunge Gotham into anarchy.'],
  ['tt1375666', 'movie', 'Inception', 2010, 8.8, ['Sci-Fi', 'Action'], 'A thief who steals corporate secrets through dream-sharing is given the inverse task of planting an idea.'],
  ['tt15398776', 'movie', 'Oppenheimer', 2023, 8.3, ['Drama', 'History'], 'The story of J. Robert Oppenheimer and his role in the development of the atomic bomb.'],
  ['tt2543164', 'movie', 'Arrival', 2016, 7.9, ['Sci-Fi', 'Drama'], 'A linguist works with the military to communicate with alien lifeforms after twelve mysterious spacecraft appear.'],
  ['tt1392190', 'movie', 'Mad Max: Fury Road', 2015, 8.1, ['Action', 'Adventure'], 'In a post-apocalyptic wasteland, a woman rebels against a tyrannical ruler in search for her homeland.'],
  ['tt0111161', 'movie', 'The Shawshank Redemption', 1994, 9.3, ['Drama'], 'A banker sentenced to life in Shawshank forms an unlikely friendship and clings to hope.'],
  ['tt11280740', 'series', 'Severance', 2022, 8.7, ['Drama', 'Mystery'], 'Mark leads a team of office workers whose memories have been surgically divided between their work and personal lives.'],
  ['tt14452776', 'series', 'The Bear', 2022, 8.5, ['Comedy', 'Drama'], 'A young chef from the fine dining world returns to Chicago to run his family’s sandwich shop.'],
  ['tt0903747', 'series', 'Breaking Bad', 2008, 9.5, ['Crime', 'Drama'], 'A chemistry teacher diagnosed with cancer turns to manufacturing methamphetamine to secure his family’s future.'],
  ['tt2788316', 'series', 'Shōgun', 2024, 8.6, ['Drama', 'History'], 'When a mysterious European ship is found marooned in a nearby fishing village, a lord’s fate changes.'],
  ['tt9253284', 'series', 'Andor', 2022, 8.5, ['Sci-Fi', 'Action'], 'The tale of the burgeoning rebellion against the Empire and how people and planets became involved.'],
  ['tt5753856', 'series', 'Dark', 2017, 8.7, ['Sci-Fi', 'Mystery'], 'A family saga with a supernatural twist, set in a German town where the disappearance of two children exposes secrets.'],
  ['tt3581920', 'series', 'The Last of Us', 2023, 8.7, ['Drama', 'Action'], 'After a global pandemic destroys civilization, a hardened survivor takes charge of a 14-year-old girl.'],
  ['tt11126994', 'series', 'Arcane', 2021, 9.0, ['Animation', 'Action'], 'Set in utopian Piltover and the oppressed underground of Zaun, two sisters fight on rival sides of a war.'],
  ['tt7366338', 'series', 'Chernobyl', 2019, 9.3, ['Drama', 'History'], 'In April 1986, an explosion at the Chernobyl nuclear power plant becomes one of the world’s worst disasters.'],
]

const items: MetaItem[] = SEEDS.map(([imdbId, type, name, year, rating, genres, description]) => ({
  imdbId, type, name, year, rating, genres, description, ...art(imdbId),
}))
const byId = new Map(items.map((i) => [i.imdbId, i]))

const INDEXERS: Indexer[] = [
  ['1337x', 'public'], ['TorrentGalaxy', 'public'], ['The Pirate Bay', 'public'], ['YTS', 'public'],
  ['EZTV', 'public'], ['Nyaa', 'public'], ['IPTorrents', 'private'], ['TorrentLeech', 'private'],
].map(([name, privacy], i) => ({
  id: i + 1, prowlarrId: 10 + i, name, protocol: 'torrent', privacy,
  enabledInProwlarr: i !== 5, supportsSearch: true, searchable: i !== 5, excluded: i === 2,
}))

let prowlarr = { url: 'http://prowlarr:9696', apiKeySet: true, apiKeyLength: 32, connected: true, version: '2.3.0.5236' }

const QUALS = [
  { resolution: '2160p', source: 'WEB-DL', codec: 'HEVC', hdr: 'DV', audio: 'DDP5.1 Atmos', lowQuality: false },
  { resolution: '2160p', source: 'BluRay REMUX', codec: 'HEVC', hdr: 'HDR10', audio: 'TrueHD 7.1', lowQuality: false },
  { resolution: '1080p', source: 'BluRay', codec: 'x264', audio: 'DTS 5.1', lowQuality: false },
  { resolution: '1080p', source: 'WEB-DL', codec: 'H.264', audio: 'AAC 5.1', lowQuality: false },
  { resolution: '720p', source: 'WEBRip', codec: 'x264', audio: 'AAC', lowQuality: false },
  { resolution: '1080p', source: 'CAM', codec: 'x264', audio: 'AAC', lowQuality: true },
]

function hash(s: string) {
  let h = 2166136261
  for (const c of s) h = Math.imul(h ^ c.charCodeAt(0), 16777619)
  return h >>> 0
}

function releasesFor(item: MetaItem, season?: number, episode?: number): Release[] {
  const h = hash(item.imdbId + (season ?? '') + (episode ?? ''))
  const n = 4 + (h % 4)
  const safe = item.name.replace(/[^A-Za-z0-9]+/g, '.').replace(/\.$/, '')
  return Array.from({ length: n }, (_, i) => {
    const q = QUALS[(h + i) % QUALS.length]
    const ix = INDEXERS[(h >>> i) % 6]
    const tag = item.type === 'series'
      ? season != null && episode != null
        ? `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`
        : `S${String(season ?? 1).padStart(2, '0')}`
      : String(item.year ?? '')
    const guid = `${item.imdbId}-${season ?? 0}-${episode ?? 0}-${i}`
    const t = torrents.find((x) => x.infoHash === guid)
    return {
      guid,
      indexerId: ix.id,
      indexer: ix.name,
      title: `${safe}.${tag}.${q.resolution}.${q.source.replace(' ', '.')}.${q.audio.replace(/ /g, '.')}.${q.codec}-${['FLUX', 'NTb', 'SPARKS', 'RARBG', 'GalaxyRG', 'YIFY'][i % 6]}`,
      size: Math.round((q.resolution === '2160p' ? 18 : q.resolution === '1080p' ? 6 : 1.6) * 1024 ** 3 * (0.7 + ((h >>> i) % 60) / 100) / (item.type === 'series' && episode ? 8 : 1)),
      // CAMs are thin; the last source is sometimes an old upload that is dead (0) or nearly (2).
      seeders: q.lowQuality ? 4 : i === n - 1 && h % 3 !== 2 ? (h % 3) * 2 : 30 + ((h >>> (i + 2)) % 1800),
      leechers: (h >>> (i + 3)) % 140,
      publishDate: new Date(Date.now() - ((h >>> i) % 900) * 86400_000).toISOString(),
      infoHash: guid,
      hasMagnet: true,
      quality: q,
      season,
      episode,
      isPack: item.type === 'series' && episode == null,
      state: t ? (t.status === 'completed' ? 'completed' : t.status === 'paused' ? 'paused' : 'downloading') : 'none',
      torrentId: t?.id,
      progress: t?.progress,
    } satisfies Release
  }).sort((a, b) => b.seeders - a.seeders)
}

let nextId = 4
const kept: KeptDownload[] = []
const torrents: Torrent[] = [
  mkTorrent(1, 'tt0816692', 'Interstellar.2014.2160p.BluRay.REMUX.HEVC.TrueHD.7.1-FLUX', 'download', 'completed', 1),
  mkTorrent(2, 'tt11280740', 'Severance.S02.1080p.WEB-DL.DDP5.1.H.264-NTb', 'download', 'downloading', 0.42),
  mkTorrent(3, 'tt1856101', 'Blade.Runner.2049.2017.1080p.BluRay.x264-SPARKS', 'play', 'paused', 0.18),
]

function mkTorrent(id: number, imdbId: string, name: string, mode: 'play' | 'download', status: Torrent['status'], progress: number): Torrent {
  const it = byId.get(imdbId)
  const size = Math.round((name.includes('2160p') ? 58 : name.includes('S02') ? 22 : 9) * 1024 ** 3)
  const files = name.includes('S02')
    ? Array.from({ length: 10 }, (_, i) => ({
        index: i, path: `${name}/Severance.S02E${String(i + 1).padStart(2, '0')}.mkv`,
        name: `Severance.S02E${String(i + 1).padStart(2, '0')}.mkv`, size: size / 10,
        bytesCompleted: (size / 10) * Math.min(1, Math.max(0, progress * 10 - i)), selected: true, isVideo: true, isSubtitle: false,
      }))
    : [
        { index: 0, path: `${name}/${name}.mkv`, name: `${name}.mkv`, size: size * 0.995, bytesCompleted: size * 0.995 * progress, selected: true, isVideo: true, isSubtitle: false },
        { index: 1, path: `${name}/Subs/English.srt`, name: 'English.srt', size: 98_000, bytesCompleted: 98_000 * progress, selected: true, isVideo: false, isSubtitle: true },
      ]
  return {
    id, infoHash: `${id}`, name, mode, status, size, bytesCompleted: size * progress, progress,
    downRate: status === 'downloading' ? 14.2 * 1024 ** 2 : 0, peers: status === 'downloading' ? 37 : 0,
    eta: status === 'downloading' ? 1240 : undefined, imdbId, metaType: it?.type,
    poster: it?.poster, background: it?.background,
    addedAt: new Date(Date.now() - id * 3600_000).toISOString(),
    completedAt: status === 'completed' ? new Date().toISOString() : undefined, files,
  }
}

// Simulated swarm: advance active downloads.
setInterval(() => {
  for (const t of torrents) {
    if (t.status === 'queued' || t.status === 'fetching_metadata') {
      t.status = 'downloading'
      continue
    }
    if (t.status !== 'downloading') continue
    t.downRate = (10 + Math.random() * 18) * 1024 ** 2
    t.peers = 20 + Math.round(Math.random() * 40)
    t.bytesCompleted = Math.min(t.size, t.bytesCompleted + t.downRate * 1.5 * 40)
    t.progress = t.bytesCompleted / t.size
    t.eta = Math.round((t.size - t.bytesCompleted) / t.downRate)
    for (const f of t.files) f.bytesCompleted = f.size * t.progress
    if (t.progress >= 1) {
      t.status = 'completed'
      t.downRate = 0
      t.peers = 0
      t.eta = undefined
      t.completedAt = new Date().toISOString()
    }
  }
}, 1500)

/* ── Profiles: only watch history is per profile ── */
const profiles: (Profile & { pin?: string })[] = [
  { id: 1, name: 'Alex', avatar: 'crimson', hasPin: false, isOwner: true },
  { id: 2, name: 'Sam', avatar: 'fox', hasPin: false, isOwner: false },
  { id: 3, name: 'Jordan', avatar: 'emerald', hasPin: true, isOwner: false, pin: '1234' },
  { id: 4, name: 'Kids', avatar: 'dino', hasPin: false, isOwner: false },
]
const publicProfile = ({ pin: _pin, ...p }: (typeof profiles)[number]): Profile => p
let activeProfile: number | null = Number(sessionStorage.getItem('mock-profile') ?? 1) || null
const profileProgress = new Map<number, Map<string, number>>([
  [1, new Map([['1:0', 0.63], ['2:0', 0.21], ['3:0', 0.08]])],
  [2, new Map([['2:0', 0.55]])],
])
const progressOf = () => {
  if (activeProfile == null) return new Map<string, number>()
  if (!profileProgress.has(activeProfile)) profileProgress.set(activeProfile, new Map())
  return profileProgress.get(activeProfile)!
}
const me = () => ({ id: 1, username: 'admin', profile: profiles.find((p) => p.id === activeProfile) ? publicProfile(profiles.find((p) => p.id === activeProfile)!) : null })
const ownerOnly = () => {
  if (!profiles.find((p) => p.id === activeProfile)?.isOwner)
    throw new ApiError({ status: 403, type: 'owner-only', title: 'Forbidden', detail: 'Only the owner profile can do this' })
}

function home(): HomeCatalog {
  const progress = progressOf()
  const cont = torrents
    .filter((t) => progress.has(`${t.id}:0`))
    .map((t) => ({ ...byId.get(t.imdbId!)!, progress: progress.get(`${t.id}:0`), torrentId: t.id, fileIndex: 0 }))
  const dls = torrents.filter((t) => t.mode === 'download').map((t) => ({ ...byId.get(t.imdbId!)!, torrentId: t.id }))
  const movies = items.filter((i) => i.type === 'movie')
  const series = items.filter((i) => i.type === 'series')
  return {
    hero: byId.get('tt15239678')!,
    rows: [
      { id: 'continue', title: 'Continue Watching', kind: 'continue', items: cont },
      { id: 'downloads', title: 'Watch Now', kind: 'downloads', items: dls.slice(0, 12) },
      { id: 'trending-movies', title: 'Trending Movies', kind: 'catalog', items: [...movies].reverse() },
      { id: 'popular-series', title: 'Popular Series', kind: 'catalog', items: series },
      { id: 'scifi', title: 'Mind-Bending Sci-Fi', kind: 'catalog', items: items.filter((i) => i.genres.includes('Sci-Fi')) },
      { id: 'drama', title: 'Critically Acclaimed Drama', kind: 'catalog', items: items.filter((i) => i.genres.includes('Drama')).reverse() },
    ],
  }
}

function search(q: string, type: string): SearchResult {
  const ql = q.toLowerCase()
  let hits = items.filter((i) => i.name.toLowerCase().includes(ql) || i.genres.some((g) => g.toLowerCase().includes(ql)))
  if (!hits.length) hits = items.slice(0, 6)
  if (type !== 'all') hits = hits.filter((i) => i.type === type)
  const titles: TitleGroup[] = hits.map((i) => ({ key: i.imdbId, ...i, releases: releasesFor(i, i.type === 'series' ? 1 : undefined) }))
  return {
    query: q, tookMs: 640 + (hash(q) % 900), titles,
    unmatched: [
      { ...releasesFor(items[0])[0], guid: `un-${q}-1`, infoHash: `un-${q}-1`, title: `${q}.Collection.1080p.BluRay.x264-UNKNOWN`, state: 'none', torrentId: undefined },
    ],
    indexerErrors: [],
    searchedAt: new Date().toISOString(),
    cached: false,
  }
}

// Real credits for the titles that appear in README screenshots; others just omit them.
const CREDITS: Record<string, { cast: string[]; director: string[]; runtime?: string }> = {
  tt15239678: { cast: ['Timothée Chalamet', 'Zendaya', 'Rebecca Ferguson', 'Javier Bardem'], director: ['Denis Villeneuve'], runtime: '2h 46m' },
  tt1160419: { cast: ['Timothée Chalamet', 'Rebecca Ferguson', 'Oscar Isaac'], director: ['Denis Villeneuve'], runtime: '2h 35m' },
  tt0816692: { cast: ['Matthew McConaughey', 'Anne Hathaway', 'Jessica Chastain'], director: ['Christopher Nolan'], runtime: '2h 49m' },
  tt1856101: { cast: ['Ryan Gosling', 'Harrison Ford', 'Ana de Armas'], director: ['Denis Villeneuve'], runtime: '2h 44m' },
  tt11280740: { cast: ['Adam Scott', 'Britt Lower', 'Patricia Arquette'], director: ['Dan Erickson'] },
}

function detail(type: MetaType, id: string): MetaDetail {
  const it = byId.get(id)
  if (!it) throw new ApiError({ status: 404, title: 'Not found' })
  return {
    ...it,
    runtime: CREDITS[id]?.runtime ?? (type === 'series' ? '45–60m' : undefined),
    cast: CREDITS[id]?.cast ?? [],
    director: CREDITS[id]?.director ?? [],
    trailers: [],
    seasons: type === 'series'
      ? [1, 2].map((s) => ({
          number: s,
          episodes: Array.from({ length: s === 1 ? 9 : 10 }, (_, e) => ({
            episode: e + 1,
            name: ['Good News About Hell', 'Half Loop', 'In Perpetuity', 'The You You Are', 'The Grim Barbarity', 'Hide and Seek', 'Defiant Jazz', 'What’s for Dinner?', 'The We We Are', 'Cold Harbor'][e],
            overview: 'Mark is promoted to department chief after his best friend and coworker is fired; a mysterious ex-colleague appears.',
            thumbnail: it.background,
          })),
        }))
      : [],
  }
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))
const clone = <T>(v: T): T => structuredClone(v)

export async function mockRequest<T>(method: string, path: string, body?: unknown): Promise<T> {
  const url = new URL(path, location.origin)
  const p = url.pathname
  const b = (body ?? {}) as Record<string, unknown>
  await wait(p.startsWith('/api/search') || p.endsWith('/releases') ? 700 : 160)
  if (p === '/api/torrent-starts' && method === 'POST') {
    // The real server answers done at once when the release has a magnet.
    const t = await mockRequest<Torrent>('POST', '/api/torrents', body)
    return { id: `job${t.id}`, done: true, torrent: t } as T
  }
  const res = ((): unknown => {
    if (p === '/api/setup' && method === 'GET') return { needsSetup: false, authDisabled: false }
    if (p === '/api/auth/me' || p === '/api/auth/login' || p === '/api/setup') return me()
    if (p === '/api/profiles' && method === 'GET') return profiles.map(publicProfile)
    if (p === '/api/profiles' && method === 'POST') {
      ownerOnly()
      if (profiles.some((x) => x.name.toLowerCase() === String(b.name).toLowerCase()))
        throw new ApiError({ status: 409, type: 'profile-name-taken', title: 'Conflict' })
      const np = { id: Math.max(...profiles.map((x) => x.id)) + 1, name: String(b.name), avatar: b.avatar as Profile['avatar'], hasPin: !!b.pin, isOwner: false, pin: b.pin as string | undefined }
      profiles.push(np)
      return publicProfile(np)
    }
    const pm = p.match(/^\/api\/profiles\/(\d+)(\/select)?$/)
    if (pm) {
      const prof = profiles.find((x) => x.id === Number(pm![1]))
      if (!prof) throw new ApiError({ status: 404, title: 'Not found' })
      if (pm[2]) {
        if (prof.pin && !b.pin) throw new ApiError({ status: 403, type: 'pin-required', title: 'Forbidden' })
        if (prof.pin && b.pin !== prof.pin) throw new ApiError({ status: 403, type: 'invalid-pin', title: 'Forbidden', detail: 'Wrong PIN' })
        activeProfile = prof.id
        sessionStorage.setItem('mock-profile', String(prof.id))
        return publicProfile(prof)
      }
      if (method === 'PUT') {
        if (prof.id !== activeProfile) ownerOnly()
        if (typeof b.name === 'string') prof.name = b.name
        if (typeof b.avatar === 'string') prof.avatar = b.avatar as Profile['avatar']
        if (typeof b.pin === 'string') {
          prof.pin = b.pin || undefined
          prof.hasPin = !!b.pin
        }
        return publicProfile(prof)
      }
      if (method === 'DELETE') {
        ownerOnly()
        if (prof.isOwner) throw new ApiError({ status: 409, type: 'owner-profile', title: 'Conflict' })
        profiles.splice(profiles.indexOf(prof), 1)
        profileProgress.delete(prof.id)
        return undefined
      }
    }
    if (p === '/api/auth/logout') return undefined
    if (p === '/api/system')
      return {
        version: '0.1.0-dev', publicAddress: 'https://flix.example.com',
        torrentInterface: { name: 'wg0', up: true, addresses: ['10.64.0.2'] },
        downloadsDir: '/home/media/Downloads/TorrFlix', cacheDir: '/home/media/.local/share/torrflix/plays', playsCacheMax: 20 * 1024 ** 3, playsCacheUsed: 6.4 * 1024 ** 3,
        ffmpeg: { available: true, version: '7.1', encoder: 'h264_nvenc', gpu: 'NVIDIA GeForce RTX 3060', maxResolution: '1440p' }, authDisabled: false,
      }
    if (p === '/api/catalog/home') return home()
    if (p === '/api/catalog/watch-now')
      return torrents.filter((t) => t.mode === 'download' && t.files.some((f) => f.isVideo)).map((t) => ({ ...byId.get(t.imdbId!)!, torrentId: t.id, progress: t.progress }))
    if (p === '/api/search') return search(url.searchParams.get('q') ?? '', url.searchParams.get('type') ?? 'all')
    if (p === '/api/meta/suggest') {
      const q = (url.searchParams.get('q') ?? '').toLowerCase()
      const t = url.searchParams.get('type') ?? 'all'
      return { items: items.filter((i) => i.name.toLowerCase().includes(q) && (t === 'all' || i.type === t)).slice(0, 8) }
    }
    if (/^\/api\/meta\/(movie|series)\/[^/]+\/library$/.test(p)) return { entries: [] }
    let m = p.match(/^\/api\/meta\/(movie|series)\/([^/]+)(\/releases)?$/)
    if (m) {
      const type = m[1] as MetaType
      if (!m[3]) return detail(type, m[2])
      const it = byId.get(m[2])!
      const season = url.searchParams.get('season')
      const episode = url.searchParams.get('episode')
      return {
        query: it.name, tookMs: 812, unmatched: [], indexerErrors: [], searchedAt: new Date().toISOString(), cached: false,
        titles: [{ key: it.imdbId, ...it, releases: releasesFor(it, season ? +season : undefined, episode ? +episode : undefined) }],
      }
    }
    if (p === '/api/torrents' && method === 'GET') return torrents
    if (p === '/api/kept' && method === 'GET') return kept
    m = p.match(/^\/api\/kept\/(\d+)$/)
    if (m && method === 'DELETE') {
      const i = kept.findIndex((k) => k.id === +m![1])
      if (i < 0) throw new ApiError({ status: 404, title: 'Not found' })
      kept.splice(i, 1)
      return undefined
    }
    if (p === '/api/torrents' && method === 'POST') {
      const existing = torrents.find((t) => t.infoHash === b.guid)
      if (existing) {
        if (b.mode === 'download') existing.mode = 'download'
        return existing
      }
      const it = byId.get(String(b.imdbId ?? '')) ?? items[0]
      const t = mkTorrent(nextId++, it.imdbId, String(b.title ?? it.name), b.mode as 'play' | 'download', 'queued', 0)
      t.infoHash = String(b.guid)
      torrents.unshift(t)
      return t
    }
    m = p.match(/^\/api\/torrents\/(\d+)(?:\/(pause|resume|promote|files))?/)
    if (m) {
      const t = torrents.find((x) => x.id === +m![1])
      if (!t) throw new ApiError({ status: 404, title: 'Torrent not found' })
      if (method === 'DELETE') {
        torrents.splice(torrents.indexOf(t), 1)
        if (t.mode === 'download' && url.searchParams.get('deleteFiles') === 'false' && t.bytesCompleted > 0)
          kept.unshift({ id: t.id, name: t.name, infoHash: t.infoHash, folder: '/downloads', files: t.files.length,
            size: t.bytesCompleted, imdbId: t.imdbId, poster: t.poster, keptAt: new Date().toISOString() })
        return undefined
      }
      if (m[2] === 'pause') t.status = 'paused'
      if (m[2] === 'resume') t.status = t.progress >= 1 ? 'completed' : 'downloading'
      if (m[2] === 'promote') t.mode = 'download'
      if (m[2] === 'files' && p.endsWith('/play')) {
        const it = t.imdbId ? byId.get(t.imdbId) : undefined
        return {
          streamUrl: 'https://test-videos.co.uk/vids/bigbuckbunny/mp4/h264/720/Big_Buck_Bunny_720_10s_1MB.mp4',
          castUrl: 'https://test-videos.co.uk/vids/bigbuckbunny/mp4/h264/720/Big_Buck_Bunny_720_10s_1MB.mp4',
          m3uUrl: '/m3u/demo.m3u', mime: 'video/mp4', browserPlayable: true, subtitles: [],
          resumeAt: progressOf().has(`${t.id}:0`) ? 3 : undefined,
          title: it?.name ?? t.name, poster: it?.poster, background: it?.background,
        }
      }
      if (m[2] === 'files' && method === 'PUT') {
        const sel = (b.selected as number[]) ?? []
        for (const f of t.files) f.selected = sel.includes(f.index)
      }
      return t
    }
    if (p === '/api/progress') {
      if (activeProfile == null) throw new ApiError({ status: 409, type: 'profile-required', title: 'Conflict' })
      if (b.torrentId != null && b.durationSec) progressOf().set(`${b.torrentId}:${b.fileIndex}`, Number(b.positionSec) / Number(b.durationSec))
      return undefined
    }
    if (p === '/api/settings/prowlarr' && method === 'GET') return prowlarr
    if (p === '/api/settings/prowlarr/test')
      return String(b.url).includes('bad')
        ? { ok: false, error: 'Connection refused (dial tcp 10.0.0.5:9696)' }
        : { ok: true, version: '2.3.0.5236', appName: 'Prowlarr', indexerCount: INDEXERS.length }
    if (p === '/api/settings/prowlarr' && method === 'PUT') {
      prowlarr = { ...prowlarr, url: String(b.url), connected: true }
      return { ...prowlarr, indexers: INDEXERS }
    }
    if (p === '/api/indexers' || p === '/api/indexers/sync') return INDEXERS
    if (p === '/api/indexers/selection') {
      const ex = (b.excludedIds as number[]) ?? []
      for (const i of INDEXERS) i.excluded = ex.includes(i.id)
      return INDEXERS
    }
    if (p === '/api/settings/metadata') return { tmdbKeySet: Boolean(b.tmdbKey), tmdbKeyLength: String(b.tmdbKey ?? '').length, traktClientIdSet: Boolean(b.traktClientId), traktClientIdLength: String(b.traktClientId ?? '').length }
    throw new ApiError({ status: 404, title: `Mock: no route for ${method} ${p}` })
  })()
  return clone(res) as T
}
