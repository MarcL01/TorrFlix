// Orval mutator: same-origin fetch with cookies, CSRF header, and problem+json errors.

export class ApiError extends Error {
  readonly status: number
  readonly type: string
  readonly title: string
  readonly detail: string

  constructor(status: number, type: string, title: string, detail: string) {
    super(detail || title || `HTTP ${status}`)
    this.name = 'ApiError'
    this.status = status
    this.type = type
    this.title = title
    this.detail = detail
  }
}

export const UNAUTHORIZED_EVENT = 'torrflix:unauthorized'

/**
 * Orval (httpClient: 'fetch') calls this as `apiFetch<ResponseType>(url, init)` and
 * expects `{ data, status, headers }`, matching the generated `*Response` types.
 */
export async function apiFetch<T>(url: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('X-TorrFlix', '1')
  if (init.body != null && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  if (!headers.has('Accept')) headers.set('Accept', 'application/json, application/problem+json')

  const res = await fetch(url, { ...init, headers, credentials: 'include' })

  const text = [204, 205, 304].includes(res.status) ? '' : await res.text()
  let data: unknown = undefined
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }

  if (!res.ok) {
    if (res.status === 401) window.dispatchEvent(new CustomEvent(UNAUTHORIZED_EVENT))
    const p = (typeof data === 'object' && data !== null ? data : {}) as Record<string, unknown>
    const detail =
      typeof p.detail === 'string' ? p.detail : typeof data === 'string' ? data : res.statusText
    throw new ApiError(
      res.status,
      typeof p.type === 'string' ? p.type : 'about:blank',
      typeof p.title === 'string' ? p.title : res.statusText,
      detail,
    )
  }

  return { data, status: res.status, headers: res.headers } as T
}

export default apiFetch
