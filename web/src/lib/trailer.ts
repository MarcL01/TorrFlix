import { useSyncExternalStore } from 'react'

const KEY = 'torrflix.trailers'
const subs = new Set<() => void>()

/**
 * Whether trailers play by themselves on this device (Home billboard, title
 * page, poster previews). On unless turned off here, or the device asks for
 * reduced motion or data saving and it was never turned on.
 */
function read() {
  const v = localStorage.getItem(KEY)
  if (v === '1' || v === '0') return v === '1'
  const saveData = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData
  return !saveData && !matchMedia('(prefers-reduced-motion: reduce)').matches
}

export function setAutoplayTrailers(on: boolean) {
  localStorage.setItem(KEY, on ? '1' : '0')
  subs.forEach((f) => f())
}

// One `storage` listener for every subscriber (each poster card is one), added once.
const onStorage = (e: StorageEvent) => {
  if (e.key === KEY || e.key === null) subs.forEach((f) => f())
}
function subscribe(f: () => void) {
  if (subs.size === 0) window.addEventListener('storage', onStorage)
  subs.add(f)
  return () => {
    subs.delete(f)
    if (subs.size === 0) window.removeEventListener('storage', onStorage)
  }
}

export function useAutoplayTrailers() {
  return useSyncExternalStore(subscribe, read)
}

/** Whether the pointer can hover (mouse or trackpad): hover previews only make sense there. */
export const canHover = () => matchMedia('(hover: hover) and (pointer: fine)').matches
