/**
 * Packaged HLS: the server repackages a file the browser can't open (MKV,
 * mostly) into HLS without ffmpeg, keeping the original video and audio. That
 * only plays where the device decodes those codecs, which is checked here.
 * Safari/iOS play the playlist natively (AirPlay included); other browsers go
 * through hls.js, which is only downloaded when it is needed.
 */
import type { Playback } from '@/data/types'
import { canPlayHls } from './remux'

export type PackagePath = 'native' | 'hlsjs'

type MediaSourceCtor = typeof MediaSource
const mediaSourceCtor = (): MediaSourceCtor | undefined =>
  (window as unknown as { ManagedMediaSource?: MediaSourceCtor }).ManagedMediaSource ?? window.MediaSource

/** How this browser can play p.packageUrl, if it can: it must decode the video and the default audio. */
export function packagePath(p: Playback, webkit: boolean): PackagePath | undefined {
  const [video, audio] = p.packageCodecs ?? []
  if (!p.packageUrl || !video) return undefined
  const types = [`video/mp4; codecs="${video}"`, ...(audio ? [`audio/mp4; codecs="${audio}"`] : [])]
  if (webkit && canPlayHls()) {
    const v = document.createElement('video')
    return types.every((t) => v.canPlayType(t) !== '') ? 'native' : undefined
  }
  const MS = mediaSourceCtor()
  return MS && types.every((t) => MS.isTypeSupported(t)) ? 'hlsjs' : undefined
}

export interface HlsJsOptions {
  /** Where to start (seconds), so the first segments loaded are the right ones. */
  startPosition?: number
  /**
   * The playlist is the server's ffmpeg HLS: a segment after a seek can take a
   * while (the torrent has to deliver that part first), so wait for it instead
   * of giving up, and keep more behind the playhead for instant rewinds.
   */
  converted?: boolean
}

/** Errors hls.js reports for the network (vs. the browser refusing the media). */
export const isHlsNetworkError = (e: unknown) => e instanceof Error && e.message.startsWith('networkError')

/** Plays the HLS playlist at `url` in `v` with hls.js. Calls `onError` on a fatal error. Returns a function that stops it. */
export function attachHlsJs(el: HTMLVideoElement, url: string, onError: (e: unknown) => void, opts: HlsJsOptions = {}): () => void {
  // hls.js adds subtitles as <track> children of the element it is given. A
  // wrapper like <castable-video> copies its children into the <video> inside
  // it, so the copies would be what plays, and hls.js's cues would never show:
  // give hls.js the real <video>.
  const v = (el as HTMLVideoElement & { nativeEl?: HTMLVideoElement }).nativeEl ?? el
  let stop = false
  let destroy = () => {}
  import('hls.js')
    .then(({ default: Hls }) => {
      if (stop) return
      if (!Hls.isSupported()) throw new Error('hls.js is not supported in this browser')
      const slow = {
        maxTimeToFirstByteMs: 100_000, // the server waits up to 90 s for the torrent
        maxLoadTimeMs: 180_000,
        timeoutRetry: { maxNumRetry: 2, retryDelayMs: 0, maxRetryDelayMs: 0 },
        errorRetry: { maxNumRetry: 3, retryDelayMs: 1000, maxRetryDelayMs: 8000 },
      }
      const hls = new Hls({
        // Converted video comes from the server's cache: keep more of it ready.
        maxBufferLength: opts.converted ? 180 : 60,
        maxMaxBufferLength: opts.converted ? 300 : 600,
        backBufferLength: opts.converted ? 120 : 30,
        startPosition: opts.startPosition && opts.startPosition > 0 ? opts.startPosition : -1,
        ...(opts.converted ? { fragLoadPolicy: { default: slow } } : {}),
      })
      let recovered = false
      hls.on(Hls.Events.ERROR, (_, d) => {
        if (!d.fatal) return
        // One decode hiccup is worth a retry; anything else (or a second one) isn't.
        if (d.type === Hls.ErrorTypes.MEDIA_ERROR && !recovered) {
          recovered = true
          hls.recoverMediaError()
          return
        }
        onError(new Error(`${d.type}: ${d.details}`))
      })
      // The player's captions menu (and its default pick) switches text tracks
      // by their mode; make hls.js load the cues of whichever of its tracks is
      // showing, or none when another one (an external .srt) is.
      const follow = () => {
        const showing = [...v.textTracks].find((t) => t.mode === 'showing')
        const id = showing ? hls.subtitleTracks.findIndex((s) => s.name === showing.label && (s.lang ?? '') === showing.language) : -1
        if (hls.subtitleTrack !== id) hls.subtitleTrack = id
      }
      v.textTracks.addEventListener('change', follow)
      hls.on(Hls.Events.SUBTITLE_TRACKS_UPDATED, follow)
      hls.loadSource(url)
      hls.attachMedia(v)
      destroy = () => {
        v.textTracks.removeEventListener('change', follow)
        hls.destroy()
      }
    })
    .catch((e) => !stop && onError(e))
  return () => {
    stop = true
    destroy()
  }
}
