// Spotnet smileys. Comments carry codes such as [img=respekt]; Spotnet and
// Spotweb show their own pictures for them. Spot++ shows the closest emoji:
// those pictures are not ours to redistribute, and emoji scale with the text
// and need no files. Unknown codes stay as written.

export const SMILEYS: Record<string, string> = {
  biggrin: '😁', bloos: '😊', buigen: '🙇', censored: '🤐', clown: '🤡',
  confused: '😕', cool: '😎', exactly: '💯', frown: '🙁', grijns: '😀',
  heh: '😏', huh: '🤨', klappen: '👏', knipoog: '😉', kwijl: '🤤',
  lollig: '😆', maf: '🤪', ogen: '🙄', oops: '😬', pijl: '➡️',
  redface: '😳', respekt: '🙌', schater: '🤣', shiny: '✨', sleephappy: '😴',
  smile: '🙂', uitroepteken: '❗', vlag: '🚩', vraagteken: '❓', wink: '😉',
}

export type Part = { text: string } | { emoji: string; code: string }

const RE = /\[img=([a-z]+)\]/gi

/** Splits comment text into plain text and smileys. */
export function withSmileys(s: string): Part[] {
  const out: Part[] = []
  let last = 0
  for (const m of s.matchAll(RE)) {
    const emoji = SMILEYS[m[1].toLowerCase()]
    if (!emoji) continue
    if (m.index! > last) out.push({ text: s.slice(last, m.index) })
    out.push({ emoji, code: m[1].toLowerCase() })
    last = m.index! + m[0].length
  }
  if (last < s.length) out.push({ text: s.slice(last) })
  return out
}
