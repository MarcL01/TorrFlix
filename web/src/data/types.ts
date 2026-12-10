// UI-facing types mirroring the API contract (plan §6).
// At integration time these are re-exported from the Orval-generated models.

export type MetaType = 'movie' | 'series'

export type ReleaseState =
  | 'none'
  | 'queued'
  | 'downloading'
  | 'paused'
  | 'completed'
  | 'playing'
  | 'waiting_interface'
  | 'error'

export type TorrentStatus =
  | 'resolving'
  | 'fetching_metadata'
  | 'queued'
  | 'downloading'
  | 'paused'
  | 'waiting_interface'
  | 'completed'
  | 'error'
  | 'removed'

/** Gradient tiles showing the profile's initial. */
export const AVATAR_COLORS = ['crimson', 'amber', 'emerald', 'sky', 'violet', 'rose', 'teal', 'slate'] as const
/** Illustrated characters, drawn from `assets/avatars/<key>.svg`. */
export const AVATAR_PICTURES = [
  'fox',
  'cat',
  'panda',
  'owl',
  'frog',
  'penguin',
  'bunny',
  'bear',
  'koala',
  'raccoon',
  'lion',
  'axolotl',
  'octopus',
  'dino',
  'unicorn',
  'robot',
  'alien',
  'ghost',
  'astronaut',
  'monster',
  'popcorn',
  'cactus',
  'mushroom',
  'ninja',
] as const
export const AVATARS = [...AVATAR_COLORS, ...AVATAR_PICTURES] as const
export type AvatarColor = (typeof AVATAR_COLORS)[number]
export type AvatarPicture = (typeof AVATAR_PICTURES)[number]
export type AvatarKey = AvatarColor | AvatarPicture

/** A "Who's watching?" profile. Only watch history is per profile; downloads are shared. */
export interface Profile {
  id: number
  name: string
  avatar: AvatarKey
  hasPin: boolean
  /** The owner manages settings, indexers, profiles and deletions. */
  isOwner: boolean
}

export interface ProfileInput {
  name: string
  avatar: AvatarKey
  pin?: string
}

export interface User {
  id: number
  username: string
  /** Active profile for this browser, or null until one is picked. */
  profile?: Profile | null
}

export interface SetupStatus {
  needsSetup: boolean
  authDisabled: boolean
  /** No admin account yet (and sign-in is enabled). */
  needsAccount: boolean
  /** First run only: no config file yet, so setup also picks these and writes it. */
  config?: SetupConfig
}

export type SetupField = 'authDisabled' | 'interface' | 'downloadsDir' | 'cacheDir' | 'cacheMax'

export interface SetupConfig {
  /** Where the config file will be written. */
  path: string
  authDisabled: boolean
  interface: string
  downloadsDir: string
  cacheDir: string
  cacheMax: string
  /** Fields set by environment variables (they win over the file). */
  locked: SetupField[]
}

export type SetupConfigInput = Partial<Omit<SetupConfig, 'path' | 'locked'>>

export interface SetupInput {
  username?: string
  password?: string
  profileName?: string
  config?: SetupConfigInput
}

export interface SetupResult {
  /** Signed-in admin; absent when sign-in was turned off. */
  user?: User
  /** The server restarts to apply the config: wait for a new bootId. */
  restarting: boolean
}

export interface NetInterface {
  name: string
  addresses: string[]
  up: boolean
  vpn: boolean
}

export interface DirCheck {
  path: string
  exists: boolean
  writable: boolean
  /** -1 when unknown. */
  freeBytes: number
  problem?: string
}

export interface SystemInfo {
  version: string
  publicAddress: string
  torrentInterface: { name: string; up: boolean; addresses: string[] } | null
  downloadsDir: string
  cacheDir: string
  playsCacheMax: number
  playsCacheUsed: number
  /** encoder: h264_nvenc (NVIDIA GPU) or libx264 (CPU); noGpu: why the GPU isn't used; maxResolution: cap for converted video */
  ffmpeg: { available: boolean; version?: string; encoder?: string; gpu?: string; noGpu?: string; maxResolution?: string }
  authDisabled: boolean
}

export interface Quality {
  resolution?: string
  source?: string
  codec?: string
  hdr?: string
  audio?: string
  lowQuality: boolean
}

export interface Release {
  guid: string
  indexerId: number
  indexer: string
  title: string
  size: number
  seeders: number
  leechers: number
  publishDate: string
  infoHash?: string
  hasMagnet: boolean
  quality: Quality
  season?: number
  episode?: number
  isPack: boolean
  state: ReleaseState
  torrentId?: number
  progress?: number
}

export interface TitleGroup {
  key: string
  imdbId?: string
  type: MetaType
  name: string
  year?: number
  poster?: string
  background?: string
  logo?: string
  rating?: number
  genres: string[]
  description?: string
  releases: Release[]
}

export interface SearchResult {
  query: string
  tookMs: number
  titles: TitleGroup[]
  unmatched: Release[]
  indexerErrors: { indexer: string; error: string }[]
  /** When Prowlarr gave these results; absent when only saved results were asked for and there were none. */
  searchedAt?: string
  /** Answered from a saved search instead of asking Prowlarr now. */
  cached: boolean
}

export interface MetaItem {
  imdbId: string
  type: MetaType
  name: string
  year?: number
  poster?: string
  background?: string
  logo?: string
  rating?: number
  genres: string[]
  description?: string
  progress?: number
  torrentId?: number
  fileIndex?: number
  /** Continue Watching: the episode being watched (or up next, when torrentId is absent). */
  season?: number
  episode?: number
  /** YouTube id of the title's main trailer. */
  trailer?: string
}

/** A video of a title already in the library, with this profile's progress in it. */
export interface LibraryEntry {
  torrentId: number
  fileIndex: number
  season?: number
  episode?: number
  positionSec: number
  durationSec: number
  finished: boolean
  watchedAt?: string
  downloaded: boolean
}

export interface TitleLibrary {
  /** The most recently watched entry (when finished, the next episode is up). */
  resume?: LibraryEntry
  entries: LibraryEntry[]
}

export interface HomeRow {
  id: string
  title: string
  kind: 'continue' | 'downloads' | 'catalog'
  items: MetaItem[]
}

export interface HomeCatalog {
  hero: MetaItem | null
  rows: HomeRow[]
}

export interface Episode {
  episode: number
  name: string
  overview?: string
  thumbnail?: string
  released?: string
}

export interface MetaDetail extends MetaItem {
  runtime?: string
  cast: string[]
  director: string[]
  trailers: { youtubeId: string }[]
  seasons: { number: number; episodes: Episode[] }[]
}

export interface TorrentFile {
  index: number
  path: string
  name: string
  size: number
  bytesCompleted: number
  selected: boolean
  isVideo: boolean
  isSubtitle: boolean
}

/** A download removed from TorrFlix whose files were kept on disk. */
export interface KeptDownload {
  id: number
  name: string
  infoHash: string
  folder: string
  files: number
  size: number
  imdbId?: string
  poster?: string
  keptAt: string
}

export interface Torrent {
  id: number
  infoHash: string
  name: string
  mode: 'play' | 'download'
  status: TorrentStatus
  size: number
  bytesCompleted: number
  progress: number
  downRate: number
  peers: number
  eta?: number
  error?: string
  imdbId?: string
  metaType?: MetaType
  poster?: string
  background?: string
  addedAt: string
  completedAt?: string
  files: TorrentFile[]
}

export interface Playback {
  streamUrl: string
  castUrl: string
  m3uUrl: string
  mime: string
  browserPlayable: boolean
  /** ffmpeg remux; add v=copy|hvc1|h264 and t=<seconds> (see lib/remux) */
  remuxUrl?: string
  videoCodec?: string
  videoBitDepth?: number
  /** From the file header or ffprobe; the remux stream itself carries no duration. */
  durationSec?: number
  /** HLS base (signed, so AirPlay receivers can fetch it): append <copy|hvc1|h264>/index.m3u8. */
  hlsUrl?: string
  /** The keyframes are known, so HLS can pass the video through (copy/hvc1). */
  hlsCopy?: boolean
  /** HLS master playlist packaged without ffmpeg: the original video and audio, so only for devices that decode packageCodecs. */
  packageUrl?: string
  /** RFC 6381 codecs of packageUrl: the video first, then each audio rendition (the default first). */
  packageCodecs?: string[]
  subtitles: { label: string; lang?: string; url: string }[]
  resumeAt?: number
  title: string
  poster?: string
  background?: string
}

export interface ProwlarrSettings {
  url: string
  apiKeySet: boolean
  apiKeyLength: number
  connected: boolean
  version?: string
  lastError?: string
}

export interface ProwlarrTestResult {
  ok: boolean
  version?: string
  appName?: string
  error?: string
  indexerCount?: number
}

export interface Indexer {
  id: number
  prowlarrId: number
  name: string
  protocol: string
  privacy: 'public' | 'semiPrivate' | 'private' | string
  enabledInProwlarr: boolean
  supportsSearch: boolean
  searchable: boolean
  excluded: boolean
}

export interface MetadataSettings {
  tmdbKeySet: boolean
  tmdbKeyLength: number
  traktClientIdSet: boolean
  traktClientIdLength: number
}

export interface AddTorrentInput {
  guid?: string
  indexerId?: number
  magnet?: string
  mode: 'play' | 'download'
  imdbId?: string
  type?: MetaType
  season?: number
  episode?: number
  title?: string
}

/** A torrent started from a release in the background (Prowlarr may take a minute). */
export interface StartJob {
  id: string
  done: boolean
  torrent?: Torrent
  error?: { status: number; type?: string; detail: string }
}

export interface ApiProblem {
  status: number
  type?: string
  title?: string
  detail?: string
}
