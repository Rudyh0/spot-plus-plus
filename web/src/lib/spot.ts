import { codeName, typeLabel } from './state.svelte'
import type { Spot } from './types'

/** Short labels for the language codes of the image category. */
const SHORT: Record<string, string> = { c1: 'NL subs', c2: 'NL subs', c6: 'NL subs', c3: 'EN subs', c4: 'EN subs', c7: 'EN subs', c10: 'EN', c11: 'NL', c12: 'DE', c13: 'FR', c14: 'ES', c15: 'Asia' }

/** Chips for a spot: format, first source and up to two languages. */
export function chips(s: Spot, all = false): string[] {
  const by = (l: string) => s.subcats.filter((c) => c[0] === l && c !== l)
  const fmt = by('a').map((c) => codeName(s.category, c))
  const src = by('b').map((c) => codeName(s.category, c))
  const lang = by('c').filter((c) => c !== 'c0').map((c) => (s.category === 0 && !all ? SHORT[c] || codeName(s.category, c) : codeName(s.category, c)))
  const out = all ? [...fmt, ...src, ...lang] : [...fmt, ...src.slice(0, 1), ...lang.slice(0, 2)]
  return [...new Set(out)]
}

export function genres(s: Spot): string[] {
  return s.subcats.filter((c) => c[0] === 'd').map((c) => codeName(s.category, c))
}

export function typeOf(s: Spot): string {
  return typeLabel(s.type)
}
