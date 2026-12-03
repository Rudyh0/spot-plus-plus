// Dialogs, drawers and shared actions.
import { del, post, put } from './api'
import { errText, t } from './i18n.svelte'
import { app, can, dismissToast, pref, refreshBadges, toast } from './state.svelte'
import { navigate } from './router.svelte'
import type { Spot } from './types'

export type Dialog =
  | { kind: 'download'; spot: Spot }
  | { kind: 'arrpick'; spot: Spot; name: string; category: string; app: string; term: string; candidates: ArrCandidate[] }
  | { kind: 'password' }
  | { kind: 'shortcuts' }
  | { kind: 'incognito' }
  | { kind: 'syntax' }
  | { kind: 'report'; spot: Spot }
  | { kind: 'confirm'; title: string; text: string; confirm: string; danger?: boolean; run: () => Promise<void> | void }

export const ui = $state({
  dialog: null as Dialog | null,
  drawer: null as null | { kind: 'preview'; id: number } | { kind: 'filters' },
  menu: '' as string,
  /** Enlarged image next to a thumbnail the mouse rests on. */
  zoom: null as null | { id: number; left: number; top: number; right: number; bottom: number },
  /** Image of a spot shown large in the middle of the screen. */
  lightbox: null as null | { id: number; title: string },
  /** Per spot: the app (radarr/sonarr) a download can also go to, as the
   * server reported it, and the choice made for this download. */
  arrApp: {} as Record<number, string>,
  arrOn: {} as Record<number, boolean>,
})

/** The app a download of this spot will also go to, or ''. */
export function arrTarget(spot: Spot): string {
  const a = ui.arrApp[spot.id] || ''
  if (!a || app.incognito || !app.boot?.arr?.[a as 'radarr' | 'sonarr']) return ''
  return a
}

/** A film or series Radarr or Sonarr suggests when the name gave no single match. */
export type ArrCandidate = { id: number; title: string; year?: number; overview?: string; link?: string; poster?: string; in_library?: boolean; exact?: boolean }

type ArrResult = { app: string; state: 'added' | 'exists' | 'no_id' | 'no_match' | 'failed'; title?: string; error?: string; by_title?: boolean; candidates?: ArrCandidate[] }

export function closeDialog() {
  ui.dialog = null
}

export function clientName(): string {
  const c = app.boot?.client
  return c === 'sabnzbd' ? 'SABnzbd' : c === 'nzbget' ? 'NZBGet' : ''
}

/** Download a spot: to the client, or as an NZB file when none is set. */
export function startDownload(spot: Spot) {
  if (!can('download')) return
  if (app.boot?.client && app.boot.client !== 'none' && (app.incognito || pref('ask_name', false))) {
    ui.dialog = { kind: 'download', spot }
    return
  }
  void sendDownload(spot, '', '')
}

export function saveNZB(spot: Spot) {
  const a = document.createElement('a')
  a.href = `/api/v1/spots/${spot.id}/nzb${app.incognito ? '?incognito=1' : ''}`
  a.setAttribute('download', '')
  document.body.appendChild(a)
  a.click()
  a.remove()
  if (!app.incognito) setTimeout(() => void refreshBadges(), 1500)
}

/** Send a download. With Radarr or Sonarr linked, a film or series whose
 * name gives no single match is not sent yet: the user first chooses. */
export async function sendDownload(spot: Spot, name: string, category: string, opts: { pick?: number; noArr?: boolean } = {}) {
  if (!app.boot?.client || app.boot.client === 'none') {
    saveNZB(spot)
    return
  }
  const pending = toast(t('download.sending', { client: clientName() }))
  try {
    const body: Record<string, unknown> = { name, category, incognito: app.incognito, arr_choose: true }
    if (spot.id in ui.arrOn) body.arr = ui.arrOn[spot.id] && !app.incognito
    if (opts.noArr) body.arr = false
    if (opts.pick) {
      body.arr = true
      body.arr_pick = opts.pick
    }
    const r = await post<{ incognito: boolean; arr: ArrResult | null; choose?: boolean; names?: string[] }>(`/spots/${spot.id}/download`, body)
    dismissToast(pending)
    if (r.choose && r.arr) {
      ui.dialog = { kind: 'arrpick', spot, name, category, app: r.arr.app, term: r.names?.[0] || spot.title, candidates: r.arr.candidates || [] }
      return
    }
    spot.seen = !r.incognito || spot.seen
    toast(name ? t('download.sent_as', { client: clientName(), name }) : t(r.incognito ? 'download.sent_incognito' : 'download.sent', { client: clientName() }), r.incognito ? {} : { action: { label: t('common.view'), run: () => navigate('/downloads') } })
    if (r.arr) {
      const appName = r.arr.app === 'sonarr' ? 'Sonarr' : 'Radarr'
      const ok = r.arr.state === 'added' || r.arr.state === 'exists'
      toast(t('arrlink.result.' + r.arr.state + (ok && r.arr.by_title ? '_title' : ''), { app: appName, title: r.arr.title || spot.title }), ok ? {} : { kind: 'bad', sticky: r.arr.state === 'failed' })
    }
    void refreshBadges()
  } catch (e) {
    dismissToast(pending)
    toast(errText(e), { kind: 'bad' })
  }
}

export async function toggleFavorite(spot: Spot) {
  const on = !spot.favorite
  spot.favorite = on
  try {
    if (on) await put(`/spots/${spot.id}/favorite`)
    else await del(`/spots/${spot.id}/favorite`)
    app.badges.favorites += on ? 1 : -1
    toast(on ? t('fav.added') : t('fav.removed'), on ? {} : { action: { label: t('common.undo'), run: () => void toggleFavorite(spot) } })
  } catch (e) {
    spot.favorite = !on
    toast(errText(e), { kind: 'bad' })
  }
}

/** Copy text to the clipboard. The clipboard API only works over HTTPS or
 * on localhost; Spot++ is often opened over plain HTTP on the local
 * network, so a selected text area and execCommand('copy') are the
 * fallback. Both must run inside the click, before anything is awaited. */
export async function copy(text: string) {
  let ok = false
  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text)
      ok = true
    } catch {
      ok = copyFallback(text)
    }
  } else {
    ok = copyFallback(text)
  }
  toast(ok ? t('common.copied') : t('common.copy_failed'), ok ? {} : { kind: 'bad' })
}

function copyFallback(text: string): boolean {
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.cssText = 'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none'
  const prev = document.activeElement as HTMLElement | null
  document.body.appendChild(ta)
  ta.select()
  ta.setSelectionRange(0, text.length)
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  ta.remove()
  prev?.focus?.()
  return ok
}
