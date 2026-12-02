// Checks that nl.json and en.json have the same keys and that every key
// used literally in the source exists. Dynamic keys are listed below.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'

const root = new URL('../src/', import.meta.url).pathname
const nl = JSON.parse(readFileSync(join(root, 'i18n/nl.json'), 'utf8'))
const en = JSON.parse(readFileSync(join(root, 'i18n/en.json'), 'utf8'))

function flat(o, p = '', out = {}) {
  for (const [k, v] of Object.entries(o)) {
    const key = p ? p + '.' + k : k
    if (typeof v === 'string') out[key] = v
    else flat(v, key, out)
  }
  return out
}
const fnl = flat(nl), fen = flat(en)
let bad = 0
for (const k of Object.keys(fnl)) if (!(k in fen)) { console.error('missing in en.json:', k); bad++ }
for (const k of Object.keys(fen)) if (!(k in fnl)) { console.error('missing in nl.json:', k); bad++ }
for (const k of Object.keys(fnl)) {
  const a = (fnl[k].match(/\{\w+\}/g) || []).sort().join()
  const b = ((fen[k] || '').match(/\{\w+\}/g) || []).sort().join()
  if (a !== b) { console.error('placeholders differ:', k, a, '|', b); bad++ }
}

function files(dir) {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f)
    return statSync(p).isDirectory() ? files(p) : /\.(svelte|ts)$/.test(f) ? [p] : []
  })
}
const has = (k) => k in fnl || (k + '_one' in fnl && k + '_other' in fnl)
for (const f of files(root)) {
  const src = readFileSync(f, 'utf8')
  for (const m of src.matchAll(/\bt\(\s*'([a-z0-9_.]+)'(?!\s*\+)/gi)) {
    if (m[1].endsWith('.')) continue
    if (!has(m[1])) { console.error(`${f.replace(root, '')}: unknown key ${m[1]}`); bad++ }
  }
}

// Keys built at runtime.
const dynamic = {
  'roles.': ['admin', 'user', 'readonly', 'api'],
  'perms.': ['view', 'download', 'comment', 'incognito', 'api', 'adult', 'admin'],
  'search.fields.': ['title', 'poster', 'tag', 'description', 'release', 'comments'],
  'browse.sizes.': ['any', 's', 'm', 'l', 'xl'],
  'browse.ages.': ['all', '24h', '7d', '30d', '1y'],
  'browse.sorts.': ['relevance', 'date', 'size', 'comments'],
  'browse.facet.': ['a', 'b', 'c', 'd'],
  'downloads.status.': ['queued', 'downloading', 'postprocessing', 'completed', 'failed', 'sent'],
  'first.phase.': ['locate', 'headers', 'full', 'comments', 'moderation', 'index'],
  'first.phase_d.': ['locate', 'headers', 'full', 'comments', 'moderation', 'index'],
  'first.log.': ['started', 'resumed', 'checkpoint', 'phase_done', 'start_point', 'failed', 'completed', 'cancelled'],
  'retrieve.errors.': ['auth', 'too_many', 'timeout', 'connect', 'server', 'no_server', 'internal', 'no_group'],
  'retrieve.trigger.': ['setup', 'manual', 'schedule'],
  'settings.tabs.': ['general', 'privacy', 'server', 'retrieve', 'client', 'images', 'security', 'storage', 'about'],
  'settings.themes.': ['dark', 'light', 'system'],
  'settings.every.': ['5', '15', '30', '60', '0'],
  'settings.retention.': ['0', '730', '365', '180'],
  'settings.retrieve.kinds.': ['initial', 'update', 'backfill'],
  'settings.retrieve.status.': ['queued', 'running', 'completed', 'failed', 'cancelled'],
  'setup.steps.': ['1', '2', '3', '4', '5', '6', '7', '8', '9'],
  'setup.s6.range.': ['3', '6', '12', '24', '0'],
  'setup.s4.role.': ['spots', 'comments', 'reports', 'nzb'],
  'setup.server.errors.': ['auth', 'too_many', 'timeout', 'dns', 'refused', 'tls', 'connect'],
  'setup.admin.strength.': ['0', '1', '2', '3', '4'],
  'typekeys.': ['0z0', '0z1', '0z2', '0z3', '0z4', '1z0', '1z1', '1z2', '1z3', '2', '3'],
  'report.reasons.': ['spam', 'category', 'broken', 'other'],
  'syntax.': ['all', 'phrase', 'not', 'poster', 'cat', 'size'],
  'arr.fn.': ['caps', 'search', 'tvsearch', 'movie', 'music', 'book', 'get'],
  'arr.map.': ['movie', 'uhd', 'hd', 'sd', 'series', 'series_q', 'book', 'ebook', 'album', 'lossless', 'mp3', 'audiobook', 'erotica', 'any', 'games', 'pc', 'console', 'apps'],
  'history.': ['today', 'yesterday', 'earlier'],
  'errors.': ['unauthorized', 'forbidden', 'not_found', 'csrf', 'bad_request', 'rate_limited', 'internal', 'setup_done', 'login_blocked', 'setup_token', 'weak_password', 'username_taken', 'bad_username', 'last_admin', 'invalid_login', 'link_invalid', 'account_disabled', 'bad_pref', 'wrong_password', 'bad_query', 'nzb_unavailable', 'usenet_timeout', 'usenet_error', 'nzb_invalid', 'no_client', 'client_auth', 'client_down', 'bad_comment', 'bad_report', 'posting_not_allowed', 'usenet_auth', 'retrieve_busy', 'setup_incomplete', 'not_running', 'no_server', 'test_get', 'bad_setting', 'self_demote', 'self_delete', 'network'],
}
for (const s of ['1', '2', '3', '4', '5', '6', '7', '8', '9']) for (const k of ['title', 'text']) dynamic['setup.s' + s + '.'] = [...(dynamic['setup.s' + s + '.'] || []), k]
for (const t of ['start', 'retrieve', 'searching', 'prowlarr', 'arr', 'apikey', 'client', 'incognito', 'users', 'backup', 'security', 'devserver', 'problems']) dynamic['help.' + t + '.'] = ['title', 'body']
for (const [p, list] of Object.entries(dynamic)) for (const k of list) if (!has(p + k)) { console.error('missing dynamic key:', p + k); bad++ }

if (bad) {
  console.error(`i18n: ${bad} problem(s)`)
  process.exit(1)
}
console.log(`i18n: ${Object.keys(fnl).length} keys, nl and en complete`)
