// State of the spot browser (kept while the app is open, so going back
// from a spot restores the list).
import { get, put, qs } from './api'
import { app, pref, setPrefs } from './state.svelte'
import type { SavedParams, Spot } from './types'

export interface Filters {
  cat: number | null // head category
  types: string[] // type keys
  subcats: string[]
  min: number | null // bytes
  max: number | null
  age: string // all | 24h | 7d | 30d | 1y
  poster: string
  verified: boolean
  unseen: boolean
  newOnly: boolean
}

export const emptyFilters = (): Filters => ({ cat: null, types: [], subcats: [], min: null, max: null, age: 'all', poster: '', verified: false, unseen: false, newOnly: false })

export const browse = $state({
  q: '',
  f: emptyFilters(),
  fields: [] as string[], // empty = the user's default
  sort: '' as string,
  list: [] as Spot[],
  total: -1,
  ms: 0,
  suggestion: '',
  terms: [] as string[],
  loading: false,
  error: null as unknown,
  sel: 0,
  pageSize: 30,
  stamp: 0,
})

export const AGES: Record<string, { hours?: number; days?: number }> = { all: {}, '24h': { hours: 24 }, '7d': { days: 7 }, '30d': { days: 30 }, '1y': { days: 365 } }

export function defaultFields(): string[] {
  return pref('search_fields', ['title'])
}

export function activeFields(): string[] {
  return browse.fields.length ? browse.fields : defaultFields()
}

export function effectiveSort(): string {
  return browse.sort || pref('sort', 'relevance')
}

export function params(extra: Record<string, unknown> = {}) {
  const f = browse.f
  const types = f.types.length ? f.types : f.cat !== null ? catTypes(f.cat) : []
  return {
    q: browse.q.trim(),
    fields: activeFields(),
    types,
    subcats: f.subcats,
    min: f.min ?? undefined,
    max: f.max ?? undefined,
    hours: AGES[f.age]?.hours,
    days: AGES[f.age]?.days,
    poster: f.poster,
    verified: f.verified,
    unseen: f.unseen,
    new: f.newOnly,
    sort: effectiveSort(),
    ...extra,
  } as Record<string, string | number | boolean | string[] | undefined>
}

export function catTypes(cat: number): string[] {
  const hc = app.catalog?.categories[cat]
  if (!hc) return []
  if (cat >= 2) return [String(cat)]
  return hc.types.map((t) => cat + t.code)
}

let ctl: AbortController | null = null

export async function run(reset = true) {
  if (ctl) ctl.abort()
  ctl = new AbortController()
  const offset = reset ? 0 : browse.list.length
  browse.loading = true
  browse.error = null
  const stamp = Date.now()
  browse.stamp = stamp
  try {
    const r = await get<{ spots: Spot[]; total: number; suggestion: string; terms: string[]; ms: number }>(
      '/spots' + qs({ ...params(), limit: browse.pageSize, offset }),
      ctl.signal,
    )
    if (browse.stamp !== stamp) return
    browse.list = reset ? r.spots : [...browse.list, ...r.spots]
    if (reset) {
      browse.total = r.total
      browse.suggestion = r.suggestion
      browse.sel = 0
    }
    browse.terms = r.terms || []
    browse.ms = r.ms
  } catch (e) {
    if ((e as Error).name === 'AbortError') return
    browse.error = e
    if (reset) {
      browse.list = []
      browse.total = 0
    }
  } finally {
    if (browse.stamp === stamp) browse.loading = false
  }
}

export function rememberQuery(q: string) {
  q = q.trim()
  if (!q || app.incognito) return
  const recent = pref('recent_searches', [] as string[]).filter((x) => x !== q)
  void setPrefs({ recent_searches: [q, ...recent].slice(0, 5) })
}

export function resetBrowse() {
  browse.q = ''
  browse.f = emptyFilters()
  browse.fields = []
}

export function fromSaved(p: SavedParams, query: string) {
  resetBrowse()
  browse.q = query
  browse.fields = p.fields || []
  browse.f.types = p.types || []
  if (browse.f.types.length) browse.f.cat = +browse.f.types[0][0]
  browse.f.subcats = p.subcats || []
  browse.f.min = p.min_size || null
  browse.f.max = p.max_size || null
  browse.f.verified = !!p.verified
  browse.sort = p.sort || ''
  const age = p.max_age_days
  browse.f.age = age === 1 ? '24h' : age === 7 ? '7d' : age === 30 ? '30d' : age === 365 ? '1y' : 'all'
}

export function toSaved(): SavedParams {
  const f = browse.f
  const types = f.types.length ? f.types : f.cat !== null ? catTypes(f.cat) : []
  const age = { all: 0, '24h': 1, '7d': 7, '30d': 30, '1y': 365 }[f.age as 'all'] || 0
  return {
    fields: browse.fields.length ? browse.fields : undefined,
    types: types.length ? types : undefined,
    subcats: f.subcats.length ? f.subcats : undefined,
    min_size: f.min || undefined,
    max_size: f.max || undefined,
    max_age_days: age || undefined,
    sort: browse.sort || undefined,
    verified: f.verified || undefined,
  }
}

export async function saveFieldsAsDefault() {
  await setPrefs({ search_fields: activeFields() })
  browse.fields = []
}

void put
