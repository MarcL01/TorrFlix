/**
 * Safari (and every iOS browser, which all use WebKit) only plays a URL in
 * <video> if the server answers byte-range requests. The ffmpeg remux is a live
 * stream with no length, so WebKit rejects it outright. There the player fetches
 * the stream itself and feeds it to a MediaSource; iPhones have
 * ManagedMediaSource since iOS 17.1.
 */

type MediaSourceCtor = typeof MediaSource
type Managed = MediaSource & { streaming?: boolean }

const mediaSourceCtor = (): MediaSourceCtor | undefined =>
  (window as unknown as { ManagedMediaSource?: MediaSourceCtor }).ManagedMediaSource ?? window.MediaSource

/** Whether this browser needs the MSE path for a remux (localStorage torrflix.mse=1 forces it, for testing). */
export function needsMse(): boolean {
  if (!mediaSourceCtor()) return false
  if (localStorage.getItem('torrflix.mse') === '1') return true
  const ua = navigator.userAgent
  const iOS = /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)
  const safari = /Safari\//.test(ua) && !/Chrome|Chromium|CriOS|Edg|OPR|Android|Firefox|FxiOS/.test(ua)
  return iOS || safari
}

/** isTypeSupported of the MediaSource the MSE path will use. */
export const mseSupports = (mime: string) => !!mediaSourceCtor()?.isTypeSupported(mime)

const AHEAD = 90 // seconds of video to keep buffered ahead of the playhead
const BEHIND = 30 // seconds to keep behind it (for small rewinds)

const sleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((ok) => {
    const t = setTimeout(ok, ms)
    signal.addEventListener('abort', () => (clearTimeout(t), ok()), { once: true })
  })

/**
 * Plays the fragmented MP4 at `url` in `v` through a MediaSource. Calls `onError`
 * if the stream can't be fetched or decoded. Returns a function that stops it.
 */
export function attachMseStream(v: HTMLMediaElement, url: string, mime: string, onError: (e: unknown) => void): () => void {
  const Ctor = mediaSourceCtor()!
  const managed = Ctor !== window.MediaSource
  const ms: Managed = new Ctor()
  const ctrl = new AbortController()
  const { signal } = ctrl
  // Managed MSE needs AirPlay off or an AirPlay-able alternative; we have none.
  if (managed) (v as HTMLVideoElement).disableRemotePlayback = true
  const objectUrl = URL.createObjectURL(ms)
  v.src = objectUrl

  const pump = async () => {
    URL.revokeObjectURL(objectUrl)
    const sb = ms.addSourceBuffer(mime) // throws NotSupportedError for codecs it can't take
    const settled = () =>
      new Promise<void>((ok, fail) => {
        const done = () => (sb.removeEventListener('error', bad), ok())
        const bad = () => (sb.removeEventListener('updateend', done), fail(new Error('the browser rejected the video data')))
        sb.addEventListener('updateend', done, { once: true })
        sb.addEventListener('error', bad, { once: true })
      })
    const ahead = () => {
      const b = sb.buffered
      return b.length ? b.end(b.length - 1) - v.currentTime : 0
    }
    // Drop what is well behind the playhead (keeps us under the buffer quota).
    const trim = async () => {
      const b = sb.buffered
      const now = v.currentTime
      if (b.length && now - b.start(0) > BEHIND * 2 && !sb.updating) {
        sb.remove(b.start(0), now - BEHIND)
        await settled()
      }
    }

    const res = await fetch(url, { signal, credentials: 'same-origin' })
    if (!res.ok || !res.body) throw new Error(`remux request failed (${res.status})`)
    const reader = res.body.getReader()
    signal.addEventListener('abort', () => reader.cancel().catch(() => {}), { once: true })
    for (;;) {
      // Enough buffered (or Managed MSE asked us to pause): wait for playback to catch up.
      while (!signal.aborted && (ahead() > AHEAD || (ms.streaming === false && ahead() > 10))) await sleep(500, signal)
      if (signal.aborted) return
      const { done, value } = await reader.read()
      if (done || signal.aborted) break
      await trim()
      for (;;) {
        try {
          sb.appendBuffer(value)
          await settled()
          break
        } catch (e) {
          if ((e as DOMException).name !== 'QuotaExceededError' || signal.aborted) throw e
          await trim()
          await sleep(1000, signal)
        }
      }
    }
    if (!signal.aborted && ms.readyState === 'open') ms.endOfStream()
  }

  ms.addEventListener(
    'sourceopen',
    () => {
      pump().catch((e) => {
        if (!signal.aborted) onError(e)
      })
    },
    { once: true },
  )

  return () => {
    ctrl.abort()
    URL.revokeObjectURL(objectUrl)
  }
}
