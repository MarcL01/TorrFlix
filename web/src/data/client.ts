import type { ApiProblem } from './types'

export class ApiError extends Error implements ApiProblem {
  status: number
  type?: string
  title?: string
  detail?: string
  constructor(p: ApiProblem) {
    super(p.detail || p.title || `Request failed (${p.status})`)
    this.status = p.status
    this.type = p.type
    this.title = p.title
    this.detail = p.detail
  }
}

export const isMock = import.meta.env.DEV && import.meta.env.VITE_MOCK === '1'

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE'

/**
 * Same-origin JSON request. Sends the CSRF header the backend requires for
 * state-changing calls, parses RFC 9457 problem+json into ApiError and
 * broadcasts 401s so the router can bounce to /login.
 */
export async function api<T>(method: Method, path: string, body?: unknown): Promise<T> {
  if (isMock) {
    const { mockRequest } = await import('./mock')
    return mockRequest<T>(method, path, body)
  }
  const res = await fetch(path, {
    method,
    credentials: 'include',
    headers: {
      Accept: 'application/json, application/problem+json',
      'X-TorrFlix': '1',
      ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  const data = text ? safeJson(text) : undefined
  if (!res.ok) {
    const p = (data && typeof data === 'object' ? data : {}) as Partial<ApiProblem>
    if (res.status === 401) window.dispatchEvent(new CustomEvent('torrflix:unauthorized'))
    // The selected profile was deleted or its cookie expired: back to "Who's watching?".
    if (res.status === 409 && p.type === 'profile-required') window.dispatchEvent(new CustomEvent('torrflix:profile-required'))
    throw new ApiError({ status: res.status, type: p.type, title: p.title, detail: p.detail })
  }
  return data as T
}

function safeJson(t: string): unknown {
  try {
    return JSON.parse(t)
  } catch {
    return t
  }
}

/** Route remote artwork through the backend's caching image proxy. */
export function img(url?: string | null): string | undefined {
  if (!url) return undefined
  if (isMock || url.startsWith('/') || url.startsWith('data:')) return url
  return `/api/img?u=${encodeURIComponent(url)}`
}
