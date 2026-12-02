import { i18n, locale, t } from './i18n.svelte'

export function size(bytes: number): string {
  if (!bytes || bytes < 0) return '—'
  const mb = bytes / 1048576
  const l = locale()
  if (mb >= 1000) return (mb / 1024).toLocaleString(l, { maximumFractionDigits: mb >= 10240 ? 0 : 1 }) + ' GB'
  if (mb >= 1) return Math.round(mb) + ' MB'
  return Math.max(1, Math.round(bytes / 1024)) + ' kB'
}

const hhmm = (d: Date) => String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0')

function months(): string[] {
  return t('date.months').split(',')
}

/** Relative time in two parts, as in the prototype: ["14:02", "vandaag"]. */
export function when(stamp: number): [string, string] {
  void i18n.lang
  const d = new Date(stamp * 1000)
  const now = new Date()
  const mins = Math.round((now.getTime() - d.getTime()) / 60000)
  const y = new Date(now)
  y.setDate(y.getDate() - 1)
  if (mins < 1 && mins >= 0) return [t('date.just_now'), '']
  if (mins < 60 && mins >= 0) return [t('date.minutes', { n: mins }), t('date.ago')]
  if (d.toDateString() === now.toDateString()) return [hhmm(d), t('date.today')]
  if (d.toDateString() === y.toDateString()) return [hhmm(d), t('date.yesterday')]
  const m = months()
  if (d.getFullYear() !== now.getFullYear()) return [d.getDate() + ' ' + m[d.getMonth()], String(d.getFullYear())]
  return [d.getDate() + ' ' + m[d.getMonth()], hhmm(d)]
}

export function whenText(stamp: number): string {
  const [a, b] = when(stamp)
  return b ? a + ' ' + b : a
}

export function fullDate(stamp: number): string {
  if (!stamp) return '—'
  const d = new Date(stamp * 1000)
  return d.getDate() + ' ' + months()[d.getMonth()] + ' ' + d.getFullYear() + ', ' + hhmm(d)
}

export function dateOnly(stamp: number): string {
  if (!stamp) return '—'
  const d = new Date(stamp * 1000)
  return d.getDate() + ' ' + months()[d.getMonth()] + ' ' + d.getFullYear()
}

export function clock(stamp: number): string {
  return stamp ? hhmm(new Date(stamp * 1000)) : '—'
}

export function duration(secs: number): string {
  if (secs < 0) secs = 0
  const h = Math.floor(secs / 3600)
  const m = Math.floor((secs % 3600) / 60)
  const s = Math.floor(secs % 60)
  return h ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}` : `${m}:${String(s).padStart(2, '0')}`
}

export function esc(s: string): string {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!)
}

function fold(s: string): string {
  return s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase()
}

/** Escape text and mark the search terms (short terms only at word starts). */
export function highlight(text: string, terms: string[]): string {
  if (!terms || !terms.length || !text) return esc(text)
  const src = text
  const folded = fold(src)
  // Folding can change the length (rare); then only escape.
  if (folded.length !== src.length) return esc(src)
  const marks = new Array(src.length).fill(false)
  for (const raw of terms) {
    const term = fold(raw).trim()
    if (!term) continue
    const parts = term.split(/\s+/)
    const pattern = parts.map((p) => p.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('[^\\p{L}\\p{N}]+')
    const re = new RegExp((parts[0].length <= 3 ? '(?<![\\p{L}\\p{N}])' : '') + pattern, 'gu')
    let m: RegExpExecArray | null
    while ((m = re.exec(folded))) {
      for (let i = m.index; i < m.index + m[0].length; i++) marks[i] = true
      if (m[0].length === 0) re.lastIndex++
    }
  }
  let out = ''
  let open = false
  for (let i = 0; i < src.length; i++) {
    if (marks[i] && !open) {
      out += '<mark>'
      open = true
    } else if (!marks[i] && open) {
      out += '</mark>'
      open = false
    }
    out += esc(src[i])
  }
  if (open) out += '</mark>'
  return out
}
