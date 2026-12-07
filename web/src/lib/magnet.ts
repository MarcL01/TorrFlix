export interface ParsedMagnet {
  /** Normalised magnet URI to hand to the server. */
  magnet: string
  /** Lower-case hex (v1) or base32 info hash, as in the link. */
  infoHash: string
  /** Display name (dn), if the link has one. */
  name?: string
  trackers: number
}

const HASH = /^(?:[0-9a-f]{40}|[a-z2-7]{32})$/i

/**
 * Recognises a magnet link, or a bare BitTorrent v1 info hash (40 hex or 32 base32 characters).
 * Returns null for anything else, so ordinary search text passes through.
 */
export function parseMagnet(input: string): ParsedMagnet | null {
  const s = input.trim()
  if (HASH.test(s)) return { magnet: `magnet:?xt=urn:btih:${s.toLowerCase()}`, infoHash: s.toLowerCase(), trackers: 0 }
  if (!/^magnet:\?/i.test(s)) return null
  const params = new URLSearchParams(s.slice(s.indexOf('?') + 1))
  const xt = params.getAll('xt').find((x) => /^urn:btih:/i.test(x))
  const hash = xt?.slice('urn:btih:'.length)
  if (!hash || !HASH.test(hash)) return null
  return { magnet: s, infoHash: hash.toLowerCase(), name: params.get('dn') ?? undefined, trackers: params.getAll('tr').length }
}

export const magnetHref = (m: ParsedMagnet) => `/search?magnet=${encodeURIComponent(m.magnet)}`
