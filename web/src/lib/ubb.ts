// Spotnet comment markup (UBB): [quote="name"]…[/quote], [b], [i], [u], [s],
// [br], [url=…]…[/url] and smileys ([img=code]). The text is turned into a
// tree of plain nodes that the page renders as elements; nothing is ever
// inserted as HTML, so a comment cannot inject markup or scripts. Links
// only work for http(s) and for spotnet:// (a spot, opened in Spot++);
// anything else stays text. Tags that are not closed stay as written.

import { SMILEYS } from './smileys'

export type UbbNode =
  | { t: 'text'; v: string }
  | { t: 'emoji'; e: string; code: string }
  | { t: 'br' }
  | { t: 'b' | 'i' | 'u' | 's'; c: UbbNode[] }
  | { t: 'quote'; who: string; c: UbbNode[] }
  | { t: 'link'; href: string; c: UbbNode[] }
  | { t: 'spot'; msgid: string; c: UbbNode[] }

type Open = { tag: string; raw: string; arg: string; c: UbbNode[] }

const TAG = /\[(\/?)(quote|b|i|u|s|url|br|img)(?:=(?:"([^"\]]*)"|([^\]]*)))?\]/gi
const MAX_DEPTH = 8

function pushText(c: UbbNode[], v: string) {
  const last = c[c.length - 1]
  // A quote is a block of its own: the line break right after it is not
  // needed.
  if (last && last.t === 'quote') v = v.replace(/^\r?\n/, '')
  if (!v) return
  if (last && last.t === 'text') last.v += v
  else c.push({ t: 'text', v })
}

// What a [url] points to: a web page, a spot, or nothing usable.
function target(href: string): { href: string } | { msgid: string } | null {
  const h = href.trim()
  const m = /^spotnet:\/\/(?:<)?([^\s<>]+?)(?:>)?\/?$/i.exec(h)
  if (m) return { msgid: m[1] }
  if (/^https?:\/\/[^\s]+$/i.test(h)) return { href: h }
  return null
}

/** Parses a comment into nodes. */
export function parseUbb(s: string): UbbNode[] {
  const root: Open = { tag: '', raw: '', arg: '', c: [] }
  const stack: Open[] = [root]
  let last = 0
  const top = () => stack[stack.length - 1]
  for (const m of s.matchAll(TAG)) {
    pushText(top().c, s.slice(last, m.index))
    last = m.index! + m[0].length
    const closing = m[1] === '/'
    const tag = m[2].toLowerCase()
    const arg = m[3] ?? m[4] ?? ''
    if (tag === 'br') {
      const prev = top().c[top().c.length - 1]
      if (closing) pushText(top().c, m[0])
      else if (!prev || prev.t !== 'quote') top().c.push({ t: 'br' })
      continue
    }
    if (tag === 'img') {
      const e = !closing && SMILEYS[arg.toLowerCase()]
      if (e) top().c.push({ t: 'emoji', e, code: arg.toLowerCase() })
      else pushText(top().c, m[0])
      continue
    }
    if (!closing) {
      if (stack.length > MAX_DEPTH) pushText(top().c, m[0])
      else stack.push({ tag, raw: m[0], arg, c: [] })
      continue
    }
    // A closing tag closes the nearest open one of its kind; one without an
    // open tag stays text.
    let i = stack.length - 1
    while (i > 0 && stack[i].tag !== tag) i--
    if (i === 0) {
      pushText(top().c, m[0])
      continue
    }
    while (stack.length - 1 > i) unwind(stack)
    const o = stack.pop()!
    top().c.push(build(o))
  }
  pushText(top().c, s.slice(last))
  while (stack.length > 1) unwind(stack)
  return root.c
}

// An open tag that never closes: its text stays as written.
function unwind(stack: Open[]) {
  const o = stack.pop()!
  const parent = stack[stack.length - 1].c
  pushText(parent, o.raw)
  for (const n of o.c) {
    if (n.t === 'text') pushText(parent, n.v)
    else parent.push(n)
  }
}

function build(o: Open): UbbNode {
  switch (o.tag) {
    case 'quote':
      return { t: 'quote', who: o.arg.trim(), c: o.c }
    case 'url': {
      // [url=target]label[/url] or [url]target[/url]
      const label = o.c.map((n) => (n.t === 'text' ? n.v : '')).join('')
      const to = target(o.arg || label)
      const c = o.c.length ? o.c : [{ t: 'text' as const, v: o.arg }]
      if (!to) return { t: 'text', v: o.raw + label + '[/url]' }
      return 'msgid' in to ? { t: 'spot', msgid: to.msgid, c } : { t: 'link', href: to.href, c }
    }
    default:
      return { t: o.tag as 'b' | 'i' | 'u' | 's', c: o.c }
  }
}
