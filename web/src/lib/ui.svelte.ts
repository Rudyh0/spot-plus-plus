// Dialogs, drawers and shared actions.
import { del, post, put } from './api'
import { errText, t } from './i18n.svelte'
import { app, can, pref, refreshBadges, toast } from './state.svelte'
import { navigate } from './router.svelte'
import type { Spot } from './types'

export type Dialog =
  | { kind: 'download'; spot: Spot }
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
})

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

export async function sendDownload(spot: Spot, name: string, category: string) {
  if (!app.boot?.client || app.boot.client === 'none') {
    saveNZB(spot)
    return
  }
  const pending = t('download.sending', { client: clientName() })
  toast(pending)
  try {
    const r = await post<{ incognito: boolean }>(`/spots/${spot.id}/download`, { name, category, incognito: app.incognito })
    spot.seen = !r.incognito || spot.seen
    toast(name ? t('download.sent_as', { client: clientName(), name }) : t(r.incognito ? 'download.sent_incognito' : 'download.sent', { client: clientName() }), r.incognito ? {} : { action: { label: t('common.view'), run: () => navigate('/downloads') } })
    void refreshBadges()
  } catch (e) {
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
