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

export function useAutoplayTrailers() {
  return useSyncExternalStore(
    (f) => {
      subs.add(f)
      window.addEventListener('storage', f)
      return () => {
        subs.delete(f)
        window.removeEventListener('storage', f)
      }
    },
    read,
  )
}

/** Whether the pointer can hover (mouse or trackpad): hover previews only make sense there. */
export const canHover = () => matchMedia('(hover: hover) and (pointer: fine)').matches
