export function bytes(n?: number, digits = 1): string {
  if (n == null || !Number.isFinite(n)) return '—'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(i === 0 ? 0 : n >= 100 ? 0 : digits)} ${u[i]}`
}

export const speed = (n?: number) => (n ? `${bytes(n)}/s` : '—')

export function eta(sec?: number): string {
  if (sec == null || !Number.isFinite(sec) || sec <= 0) return '—'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (h) return `${h}h ${m}m`
  if (m) return `${m}m`
  return `${Math.ceil(sec)}s`
}

export function clock(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  return h ? `${h}:${String(m).padStart(2, '0')}:${String(r).padStart(2, '0')}` : `${m}:${String(r).padStart(2, '0')}`
}

export function ago(iso?: string): string {
  if (!iso) return '—'
  const d = (Date.now() - new Date(iso).getTime()) / 1000
  if (d < 3600) return `${Math.max(1, Math.round(d / 60))}m ago`
  if (d < 86400) return `${Math.round(d / 3600)}h ago`
  if (d < 86400 * 30) return `${Math.round(d / 86400)}d ago`
  if (d < 86400 * 365) return `${Math.round(d / (86400 * 30))}mo ago`
  return `${Math.round(d / (86400 * 365))}y ago`
}

/** "2 days ago", for sentences ("Results from 2 days ago"). */
export function agoLong(iso: string): string {
  const d = (Date.now() - new Date(iso).getTime()) / 1000
  const n = (v: number, unit: string) => `${v} ${unit}${v === 1 ? '' : 's'} ago`
  if (d < 60) return 'a moment ago'
  if (d < 3600) return n(Math.round(d / 60), 'minute')
  if (d < 86400) return n(Math.round(d / 3600), 'hour')
  if (d < 86400 * 30) return n(Math.round(d / 86400), 'day')
  return n(Math.round(d / (86400 * 30)), 'month')
}

export const pct = (p?: number) => `${Math.floor((p ?? 0) * 100)}%`

export function cn(...c: (string | false | null | undefined)[]) {
  return c.filter(Boolean).join(' ')
}
