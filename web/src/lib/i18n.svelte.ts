import nl from '../i18n/nl.json'
import en from '../i18n/en.json'

type Dict = { [k: string]: string | Dict }
const dicts: Record<string, Dict> = { nl: nl as Dict, en: en as Dict }

const state = $state({ lang: 'nl' as 'nl' | 'en' })

export const i18n = {
  get lang() {
    return state.lang
  },
  set lang(v: 'nl' | 'en') {
    state.lang = v
    document.documentElement.lang = v
  },
}

function lookup(d: Dict, key: string): string | undefined {
  let cur: string | Dict | undefined = d
  for (const part of key.split('.')) {
    if (cur === undefined || typeof cur === 'string') return undefined
    cur = cur[part]
  }
  return typeof cur === 'string' ? cur : undefined
}

/** Translate a key. {name} is replaced by params; with a numeric "count"
 *  the key "<key>_one" is used for 1. Numbers are formatted per language. */
export function t(key: string, params: Record<string, unknown> = {}): string {
  const d = dicts[state.lang]
  let s: string | undefined
  if (typeof params.count === 'number') {
    s = lookup(d, params.count === 1 ? key + '_one' : key + '_other') ?? lookup(d, key)
  } else {
    s = lookup(d, key)
  }
  if (s === undefined) s = lookup(dicts.nl, key) ?? key
  return s.replace(/\{(\w+)\}/g, (_, k) => {
    const v = params[k]
    if (typeof v === 'number') return num(v)
    return v === undefined ? '' : String(v)
  })
}

/** t() for texts shown with {@html}: the parameters are escaped, so a name
 * or other value can never add markup. */
export function th(key: string, params: Record<string, unknown> = {}): string {
  const esc: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params)) {
    esc[k] = typeof v === 'string' ? v.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!) : v
  }
  return t(key, esc)
}

/** Whether a key exists (for optional texts such as error codes). */
export function has(key: string): boolean {
  return lookup(dicts[state.lang], key) !== undefined
}

export function locale(): string {
  return state.lang === 'en' ? 'en-GB' : 'nl-NL'
}

export function num(v: number, digits = 0): string {
  return new Intl.NumberFormat(locale(), { maximumFractionDigits: digits }).format(v)
}

/** Translate an API error. */
export function errText(e: unknown): string {
  const err = e as { code?: string; params?: Record<string, unknown>; message?: string }
  if (err && err.code && has('errors.' + err.code)) return t('errors.' + err.code, err.params || {})
  if (err && err.code) return t('errors.generic', { code: err.code })
  return t('errors.generic', { code: '?' })
}
