// A small history-API router.

export interface Route {
  name: string
  params: Record<string, string>
  path: string
}

const patterns: [string, RegExp, string[]][] = [
  ['overview', /^\/$/, []],
  ['browse', /^\/browse$/, []],
  ['spot', /^\/spot\/(\d+)$/, ['id']],
  ['downloads', /^\/downloads$/, []],
  ['history', /^\/history$/, []],
  ['favorites', /^\/favorites$/, []],
  ['searches', /^\/searches$/, []],
  ['settings', /^\/settings(?:\/([a-z]+))?$/, ['tab']],
  ['users', /^\/users$/, []],
  ['arr', /^\/arr$/, []],
  ['help', /^\/help(?:\/([a-z]+))?$/, ['topic']],
  ['login', /^\/login$/, []],
  ['setup', /^\/setup(?:\/(\d{1,2}))?$/, ['step']],
  ['first', /^\/first-retrieve$/, []],
  ['link', /^\/link\/([A-Za-z0-9_-]+)$/, ['token']],
]

function parse(path: string): Route {
  for (const [name, re, keys] of patterns) {
    const m = re.exec(path)
    if (m) {
      const params: Record<string, string> = {}
      keys.forEach((k, i) => {
        if (m[i + 1] !== undefined) params[k] = m[i + 1]
      })
      return { name, params, path }
    }
  }
  return { name: 'notfound', params: {}, path }
}

export const route = $state<Route>(parse(location.pathname))

export function navigate(path: string, replace = false) {
  if (path === location.pathname + location.search && !replace) {
    window.scrollTo(0, 0)
    return
  }
  if (replace) history.replaceState(null, '', path)
  else history.pushState(null, '', path)
  apply()
  window.scrollTo(0, 0)
}

function apply() {
  const r = parse(location.pathname)
  route.name = r.name
  route.params = r.params
  route.path = r.path
}

window.addEventListener('popstate', apply)

// Links inside the app are handled without a page load.
document.addEventListener('click', (e) => {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
  const a = (e.target as Element).closest('a')
  if (!a) return
  const href = a.getAttribute('href')
  if (!href || !href.startsWith('/') || href.startsWith('//') || a.target || a.hasAttribute('download') || href.startsWith('/api')) return
  e.preventDefault()
  navigate(href)
})
