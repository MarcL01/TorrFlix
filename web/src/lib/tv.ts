/**
 * TV mode: big-screen browsers (smart TVs, streaming sticks, consoles) are
 * driven by a remote. There the search box must never take focus (that pops
 * the TV's own keyboard over the page); an on-screen keyboard types instead,
 * and the arrow keys move focus to the nearest control in that direction.
 *
 * ?tv=1 / ?tv=0 on any page forces it on or off (remembered on this device).
 */

const KEY = 'torrflix.tv'

function detect(): boolean {
  const ua = navigator.userAgent.toLowerCase()
  // Smart TVs, streaming boxes and consoles that say so.
  const tvUA = /smart-tv|smarttv|googletv|appletv|hbbtv|pov_tv|netcast|webos|tizen|viera|bravia|roku|aft[a-z0-9]|xbox|playstation|nintendo|crkey|android tv/.test(ua)
  // No touch, and no mouse that can hover: a remote (D-pad) is all there is.
  const touch = 'ontouchstart' in window || navigator.maxTouchPoints > 0
  const fine = window.matchMedia('(pointer: fine)').matches
  const noHover = window.matchMedia('(hover: none)').matches
  return tvUA || (!touch && (!fine || noHover))
}

let cached: boolean | undefined

/** Whether this is a TV (remote-driven) device. */
export function isTV(): boolean {
  if (cached !== undefined) return cached
  const force = new URLSearchParams(location.search).get('tv')
  if (force === '1' || force === '0') localStorage.setItem(KEY, force)
  const saved = localStorage.getItem(KEY)
  cached = saved === '1' ? true : saved === '0' ? false : detect()
  return cached
}

type Dir = 'ArrowUp' | 'ArrowDown' | 'ArrowLeft' | 'ArrowRight'
const DIRS = new Set<string>(['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'])
const FOCUSABLE = 'a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"]), select, summary'

function visible(el: Element) {
  const r = el.getBoundingClientRect()
  if (r.width === 0 || r.height === 0) return false
  const s = getComputedStyle(el)
  return s.visibility !== 'hidden' && s.display !== 'none' && !el.closest('[inert], [aria-hidden="true"]')
}

/**
 * Moves focus from `from` to the nearest focusable element in direction `dir`
 * among `scope`'s (the whole page by default). Returns whether it moved.
 */
export function moveFocus(from: Element, dir: Dir, scope: ParentNode = document): boolean {
  const a = from.getBoundingClientRect()
  const ax = a.left + a.width / 2
  const ay = a.top + a.height / 2
  let best: HTMLElement | null = null
  let bestScore = Infinity
  for (const el of scope.querySelectorAll<HTMLElement>(FOCUSABLE)) {
    if (el === from || el.contains(from) || !visible(el)) continue
    const b = el.getBoundingClientRect()
    // How far it lies in the direction asked (edge to edge), and how far off to the side.
    let along: number, across: number
    switch (dir) {
      case 'ArrowRight':
        along = b.left - a.right
        across = Math.abs(b.top + b.height / 2 - ay)
        break
      case 'ArrowLeft':
        along = a.left - b.right
        across = Math.abs(b.top + b.height / 2 - ay)
        break
      case 'ArrowDown':
        along = b.top - a.bottom
        across = Math.abs(b.left + b.width / 2 - ax)
        break
      default:
        along = a.top - b.bottom
        across = Math.abs(b.left + b.width / 2 - ax)
    }
    if (along < -2) continue // behind, or overlapping the wrong way
    const score = Math.max(0, along) + across * 2
    if (score < bestScore) {
      bestScore = score
      best = el
    }
  }
  if (!best) return false
  best.focus({ preventScroll: true })
  best.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'smooth' })
  return true
}

/**
 * Arrow keys move focus spatially across the page. Controls that use the
 * arrows themselves (text fields, sliders, menus, tabs, the video player) keep
 * them: those either handle the key first (defaultPrevented) or are skipped.
 */
export function enableSpatialNav(): () => void {
  const onKey = (e: KeyboardEvent) => {
    if (e.defaultPrevented || !DIRS.has(e.key) || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    const t = e.target as HTMLElement | null
    const from = t && t !== document.body ? t : null
    if (from?.closest('input, textarea, select, [contenteditable="true"], [role="slider"], [role="listbox"], [role="menu"], [role="tablist"], media-controller, [data-own-arrows]'))
      return
    if (!from) {
      // Nothing focused yet: start from the first control on screen.
      const first = [...document.querySelectorAll<HTMLElement>(FOCUSABLE)].find(visible)
      first?.focus()
      if (first) e.preventDefault()
      return
    }
    if (moveFocus(from, e.key as Dir)) e.preventDefault()
  }
  window.addEventListener('keydown', onKey)
  document.documentElement.dataset.tv = ''
  return () => {
    window.removeEventListener('keydown', onKey)
    delete document.documentElement.dataset.tv
  }
}
