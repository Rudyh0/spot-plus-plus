// Small client for the Spot++ JSON API.

export class ApiError extends Error {
  status: number
  code: string
  params: Record<string, unknown>
  constructor(status: number, code: string, message = '', params: Record<string, unknown> = {}) {
    super(message || code)
    this.status = status
    this.code = code
    this.params = params
  }
}

let csrf = ''
let incognito = false
let onUnauthorized: (() => void) | null = null

export function setCSRF(token: string) {
  csrf = token
}
export function setIncognitoHeader(on: boolean) {
  incognito = on
}
export function onAuthLost(fn: () => void) {
  onUnauthorized = fn
}

export async function api<T = unknown>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (csrf && method !== 'GET') headers['X-CSRF-Token'] = csrf
  if (incognito) headers['X-Incognito'] = '1'
  let resp: Response
  try {
    resp = await fetch('/api/v1' + path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'same-origin',
      signal,
    })
  } catch (e) {
    if ((e as Error).name === 'AbortError') throw e
    throw new ApiError(0, 'network')
  }
  const text = await resp.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!resp.ok) {
    const err = (data as { error?: { code?: string; message?: string; params?: Record<string, unknown> } } | null)?.error
    const e = new ApiError(resp.status, err?.code || 'http_' + resp.status, err?.message || '', err?.params || {})
    if (resp.status === 401 && onUnauthorized && !path.startsWith('/auth/')) onUnauthorized()
    throw e
  }
  return data as T
}

export const get = <T>(path: string, signal?: AbortSignal) => api<T>('GET', path, undefined, signal)
export const post = <T>(path: string, body: unknown = {}) => api<T>('POST', path, body)
export const put = <T>(path: string, body: unknown = {}) => api<T>('PUT', path, body)
export const del = <T>(path: string) => api<T>('DELETE', path)

export function qs(params: Record<string, string | number | boolean | string[] | null | undefined>): string {
  const u = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === null || v === undefined || v === '' || v === false) continue
    if (Array.isArray(v)) {
      if (v.length) u.set(k, v.join(','))
    } else u.set(k, v === true ? '1' : String(v))
  }
  const s = u.toString()
  return s ? '?' + s : ''
}
