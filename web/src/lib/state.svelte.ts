// Global app state.
import { get, post, put, setCSRF, setIncognitoHeader } from './api'
import { i18n, t } from './i18n.svelte'
import type { Bootstrap, Catalog, Prefs, Progress, RetrieveSummary, SavedSearch, User, UpdateStatus } from './types'

export interface Toast {
  id: number
  text: string
  action?: { label: string; run: () => void }
  kind?: 'ok' | 'bad'
  /** Stays until the user acts on it or closes it. */
  sticky?: boolean
}

export const app = $state({
  boot: null as Bootstrap | null,
  user: null as User | null,
  catalog: null as Catalog | null,
  incognito: false,
  toasts: [] as Toast[],
  badges: { types: {} as Record<string, number>, favorites: 0, downloads_active: 0 },
  updates: null as UpdateStatus | null,
  savedNew: 0,
  retrieve: {} as Record<string, RetrieveSummary | null>,
  retrieveAdmin: {} as Record<string, Progress | null>,
  nextRun: 0,
  lastSuccess: 0,
  lastSuccessSpots: 0,
  connected: false,
})

let toastID = 0
export function toast(text: string, opts: { action?: Toast['action']; kind?: Toast['kind']; sticky?: boolean } = {}): number {
  const t: Toast = { id: ++toastID, text, ...opts }
  app.toasts.push(t)
  if (!t.sticky) setTimeout(() => dismissToast(t.id), 4200)
  return t.id
}

/** Remove a message before its time, e.g. a progress note that no longer applies. */
export function dismissToast(id: number) {
  const i = app.toasts.findIndex((x) => x.id === id)
  if (i >= 0) app.toasts.splice(i, 1)
}

export function can(perm: string): boolean {
  return !!app.user && !app.user.disabled && !!app.user.perms[perm]
}

export function pref<K extends keyof Prefs>(key: K, def: NonNullable<Prefs[K]>): NonNullable<Prefs[K]> {
  const v = app.user?.prefs?.[key]
  return (v === undefined || v === null ? def : v) as NonNullable<Prefs[K]>
}

export async function setPrefs(p: Partial<Prefs>) {
  if (!app.user) return
  Object.assign(app.user.prefs, p)
  applyTheme()
  const u = await put<User>('/me/prefs', p)
  app.user = u
  applyTheme()
}

export function applyTheme() {
  const theme = pref('theme', 'dark')
  let mode = theme
  if (theme === 'system') mode = matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
  document.body.dataset.mode = mode
  if (app.user?.prefs?.language) i18n.lang = app.user.prefs.language
}

// The server version this page was loaded with. After an update the page
// keeps running the old code until it is reloaded, so Spot++ asks for that.
let loadedVersion = ''
let updateShown = false

export async function checkVersion() {
  if (!loadedVersion || updateShown) return
  try {
    const r = await fetch('/api/version', { cache: 'no-store' })
    if (!r.ok) return
    const v = (await r.json()) as { version: string }
    if (v.version && v.version !== loadedVersion) {
      updateShown = true
      toast(t('app.update'), { sticky: true, action: { label: t('app.reload'), run: () => location.reload() } })
    }
  } catch {
    /* offline or restarting: next time */
  }
}

export async function loadBoot() {
  const b = await get<Bootstrap>('/bootstrap')
  app.boot = b
  if (!loadedVersion) {
    loadedVersion = b.version
    setInterval(() => void checkVersion(), 5 * 60_000)
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') void checkVersion()
    })
  }
  app.user = b.user
  setCSRF(b.csrf || '')
  i18n.lang = b.user?.prefs?.language || b.language || 'nl'
  applyTheme()
  if (b.user) await afterLogin()
}

export async function afterLogin() {
  if (!app.catalog) app.catalog = await get<Catalog>('/catalog')
  void refreshBadges()
  void refreshUpdates()
  void refreshRetrieve()
  void refreshSaved()
  connectEvents()
}

export function setSession(user: User, csrf: string) {
  app.user = user
  setCSRF(csrf)
  if (app.boot) app.boot.user = user
  applyTheme()
}

let badgesBusy = false

let updatesTimer = 0

/** Version, channel and (for administrators) whether an update waits. */
export async function refreshUpdates() {
  try {
    app.updates = await get<UpdateStatus>('/updates')
  } catch {
    /* next time */
  }
  if (!updatesTimer) updatesTimer = window.setInterval(() => void refreshUpdates(), 30 * 60_000)
}

/** A short label for the running build: v1.2.0, or dev · 54c4424. */
export function versionLabel(u: UpdateStatus | null): string {
  if (!u) return app.boot?.version || ''
  return u.channel === 'dev' ? 'dev · ' + (u.commit && u.commit !== 'none' ? u.commit.slice(0, 7) : u.version) : u.version
}

export async function refreshBadges() {
  if (badgesBusy) return // one request at a time; the next refresh catches up
  badgesBusy = true
  try {
    const b = await get<typeof app.badges>('/me/badges')
    app.badges = { types: b.types || {}, favorites: b.favorites || 0, downloads_active: b.downloads_active || 0 }
  } catch {
    /* shown on the next refresh */
  } finally {
    badgesBusy = false
  }
}

export async function refreshSaved() {
  if (!can('view')) return
  try {
    const r = await get<{ searches: SavedSearch[] }>('/searches')
    app.savedNew = r.searches.reduce((a, s) => a + (s.new_count || 0), 0)
  } catch {
    /* ignore */
  }
}

interface RetrieveStatus {
  next_run: number
  last_success: number
  last_success_spots?: number
  initial: (Progress & RetrieveSummary) | null
  update: (Progress & RetrieveSummary) | null
  backfill: (Progress & RetrieveSummary) | null
  /** Quick checks for new spots between two updates. */
  new: (Progress & RetrieveSummary) | null
  /** Comments fetched on request. */
  comments: (Progress & RetrieveSummary) | null
}

export async function refreshRetrieve() {
  try {
    const r = await get<RetrieveStatus>('/retrieve')
    app.nextRun = r.next_run
    app.lastSuccess = r.last_success
    app.lastSuccessSpots = r.last_success_spots || 0
    for (const k of ['initial', 'update', 'backfill', 'new', 'comments'] as const) {
      app.retrieve[k] = r[k]
      if (app.user?.admin) app.retrieveAdmin[k] = r[k] as Progress | null
    }
  } catch {
    /* ignore */
  }
}

export function setIncognito(on: boolean) {
  app.incognito = on
  setIncognitoHeader(on)
}

// --- Live updates -------------------------------------------------------------

type Listener = (type: string, data: unknown) => void
const listeners = new Set<Listener>()
export function onEvent(fn: Listener): () => void {
  listeners.add(fn)
  return () => listeners.delete(fn)
}

let es: EventSource | null = null
let watchDownloads = false

export function connectEvents(downloads = watchDownloads) {
  watchDownloads = downloads
  if (es) es.close()
  es = new EventSource('/api/v1/events' + (downloads ? '?downloads=1' : ''))
  es.onopen = () => (app.connected = true)
  es.onerror = () => (app.connected = false)
  const handle = (type: string) => (ev: MessageEvent) => {
    let data: unknown
    try {
      data = JSON.parse(ev.data)
    } catch {
      return
    }
    if (type === 'retrieve') {
      const s = data as RetrieveSummary
      const prev = app.retrieve[s.kind]
      app.retrieve[s.kind] = s
      if (prev && prev.status === 'running' && s.status !== 'running') {
        void refreshRetrieve()
        void refreshBadges()
        void refreshSaved()
      }
    }
    if (type === 'retrieve_admin') {
      const p = data as Progress
      app.retrieveAdmin[p.kind] = p
    }
    if (type === 'download') void refreshBadges()
    listeners.forEach((l) => l(type, data))
  }
  for (const t of ['retrieve', 'retrieve_admin', 'download', 'offers']) es.addEventListener(t, handle(t) as EventListener)
}

export function disconnectEvents() {
  es?.close()
  es = null
}

export async function logout() {
  try {
    await post('/auth/logout')
  } catch {
    /* the session may already be gone */
  }
  disconnectEvents()
  app.user = null
  if (app.boot) app.boot.user = null
  setCSRF('')
  setIncognito(false)
}

// --- Catalog helpers --------------------------------------------------------------

export function lang(o: { nl: string; en: string }): string {
  return i18n.lang === 'en' ? o.en : o.nl
}

/** Label of a type key ("0z1" → "Serie"). */
export function typeLabel(key: string): string {
  const c = app.catalog?.categories
  if (!c) return key
  const cat = c[+key[0]]
  if (!cat) return key
  if (key.length === 1) return lang(cat)
  const ty = cat.types.find((x) => x.code === key.slice(1))
  return ty ? lang(ty) : lang(cat)
}

/** Name of a subcategory code within a head category. */
export function codeName(cat: number, code: string): string {
  const hc = app.catalog?.categories[cat]
  if (!hc) return code
  for (const f of hc.fields) {
    const o = f.options.find((x) => x.code === code)
    if (o) return lang(o)
  }
  return code
}

/** Type keys of the browse tree. */
export function treeTypes(cat: number): string[] {
  const hc = app.catalog?.categories[cat]
  if (!hc) return []
  if (cat >= 2) return [String(cat)]
  return hc.types.map((t) => cat + t.code)
}

export function newznabName(id: number): string {
  return app.catalog?.newznab.find((n) => n.ID === id)?.Name || String(id)
}
