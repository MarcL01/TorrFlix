import type { DetailedHTMLProps, VideoHTMLAttributes } from 'react'

type CastableVideoProps = DetailedHTMLProps<VideoHTMLAttributes<HTMLVideoElement>, HTMLVideoElement> & {
  slot?: string
  /** URL the Chromecast loads — the signed public_address stream. */
  'cast-src'?: string
  'cast-content-type'?: string
  'cast-receiver'?: string
}

declare module 'react' {
  namespace JSX {
    interface IntrinsicElements {
      'castable-video': CastableVideoProps
    }
  }
}
