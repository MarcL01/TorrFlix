import type { Playback } from '@/data/types'

export type VideoMode = 'copy' | 'hvc1' | 'h264'

const canPlay = (type: string) => {
  try {
    return document.createElement('video').canPlayType(type) !== ''
  } catch {
    return false
  }
}

/** Whether this browser plays HLS playlists natively (Safari, iOS). */
export const canPlayHls = () => canPlay('application/vnd.apple.mpegurl')

/** The RFC 6381 codec string of the video a remux sends, for capability checks and MSE. */
function videoCodecString(p: Pick<Playback, 'videoCodec' | 'videoBitDepth'>, mode: VideoMode) {
  const tenBit = (p.videoBitDepth ?? (p.videoCodec === 'hevc' ? 10 : 8)) > 8
  if (mode === 'h264') return 'avc1.640028'
  switch (p.videoCodec) {
    case 'hevc':
      return tenBit ? 'hvc1.2.4.L120.90' : 'hvc1.1.6.L120.90'
    case 'av1':
      return `av01.0.08M.${tenBit ? '10' : '08'}`
    case 'vp9':
      return tenBit ? 'vp09.02.40.10' : 'vp09.00.40.08'
  }
  return 'avc1.640028'
}

/**
 * How the server should treat the video in a remux: pass it through when this
 * browser can decode it in MP4, else re-encode to H.264. HEVC (x265) is the usual
 * reason: Safari and Chrome with hardware decoding play it, Firefox and most Linux
 * browsers don't. Without ffprobe the codec is unknown and the video is copied.
 * `supports` checks a full MIME type (canPlayType, or isTypeSupported for MSE).
 */
export function videoMode(p: Pick<Playback, 'videoCodec' | 'videoBitDepth'>, supports: (mime: string) => boolean = canPlay): VideoMode {
  switch (p.videoCodec) {
    case undefined:
    case '':
      return 'copy'
    case 'h264':
      return (p.videoBitDepth ?? 8) > 8 ? 'h264' : 'copy' // no browser decodes 10-bit H.264
    case 'hevc':
      return supports(`video/mp4; codecs="${videoCodecString(p, 'hvc1')}"`) ? 'hvc1' : 'h264'
    case 'av1':
    case 'vp9':
      return supports(`video/mp4; codecs="${videoCodecString(p, 'copy')}"`) ? 'copy' : 'h264'
    default:
      return 'h264' // MPEG-4 ASP (XviD), VC-1, MPEG-2, …
  }
}

/** MIME type of the remux stream (audio is forced to AAC on the MSE path). */
export function remuxMime(p: Pick<Playback, 'videoCodec' | 'videoBitDepth'>, mode: VideoMode) {
  return `video/mp4; codecs="${videoCodecString(p, mode)},mp4a.40.2"`
}

export function remuxSrc(p: Playback, mode: VideoMode, start: number, opts: { aac?: boolean } = {}) {
  if (!p.remuxUrl) return undefined
  const u = new URL(p.remuxUrl, window.location.origin)
  u.searchParams.set('v', mode)
  if (opts.aac) u.searchParams.set('audio', 'aac')
  if (start > 0) u.searchParams.set('t', start.toFixed(3))
  return u.origin === window.location.origin ? u.pathname + u.search : u.href
}

const ranges = (list: [number, number][]): TimeRanges =>
  ({ length: list.length, start: (i: number) => list[i][0], end: (i: number) => list[i][1] }) as TimeRanges

function nativeProp(el: object, prop: string) {
  for (let o = Object.getPrototypeOf(el); o; o = Object.getPrototypeOf(o)) {
    const d = Object.getOwnPropertyDescriptor(o, prop)
    if (d) return d
  }
  throw new Error(`no ${prop} on media element`)
}

/**
 * A remux is a live ffmpeg stream: it has no duration and can't seek. This makes
 * the media element look like the whole file to the controls and our code: the
 * duration is the probed one, the time is `offset` + the stream's own time, and a
 * seek outside what has arrived calls `restart(t)` so a new stream starts at t.
 * Returns a function that removes the overrides.
 */
export function attachRemuxClock(
  v: HTMLMediaElement,
  duration: number,
  offset: () => number,
  restart: (t: number) => void,
): () => void {
  const time = nativeProp(v, 'currentTime')
  const buffered = nativeProp(v, 'buffered')
  const now = () => time.get!.call(v) as number
  const loaded = () => buffered.get!.call(v) as TimeRanges
  Object.defineProperties(v, {
    duration: { configurable: true, get: () => duration },
    seekable: { configurable: true, get: () => ranges([[0, duration]]) },
    buffered: {
      configurable: true,
      get: () => {
        const b = loaded()
        return ranges(Array.from({ length: b.length }, (_, i) => [offset() + b.start(i), offset() + b.end(i)]))
      },
    },
    currentTime: {
      configurable: true,
      get: () => offset() + now(),
      set: (t: number) => {
        if (!Number.isFinite(t)) return
        t = Math.min(Math.max(0, t), Math.max(0, duration - 1))
        const b = loaded()
        const end = b.length ? b.end(b.length - 1) : 0
        const rel = t - offset()
        if (rel >= 0 && rel <= end) time.set!.call(v, rel)
        else restart(t)
      },
    },
  })
  return () => {
    for (const k of ['duration', 'seekable', 'buffered', 'currentTime']) delete (v as unknown as Record<string, unknown>)[k]
  }
}
