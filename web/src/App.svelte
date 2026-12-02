<script lang="ts">
  import Shell from './components/Shell.svelte'
  import Toasts from './components/Toasts.svelte'
  import Dialogs from './components/Dialogs.svelte'
  import PreviewDrawer from './components/PreviewDrawer.svelte'
  import HoverZoom from './components/HoverZoom.svelte'
  import Lightbox from './components/Lightbox.svelte'
  import Login from './views/Login.svelte'
  import Setup from './views/Setup.svelte'
  import FirstRetrieve from './views/FirstRetrieve.svelte'
  import Overview from './views/Overview.svelte'
  import Browse from './views/Browse.svelte'
  import Detail from './views/Detail.svelte'
  import Downloads from './views/Downloads.svelte'
  import History from './views/History.svelte'
  import Favorites from './views/Favorites.svelte'
  import Searches from './views/Searches.svelte'
  import Settings from './views/Settings.svelte'
  import Users from './views/Users.svelte'
  import Arr from './views/Arr.svelte'
  import Help from './views/Help.svelte'
  import Link from './views/Link.svelte'
  import Icon from './components/Icon.svelte'
  import { onAuthLost } from './lib/api'
  import { t } from './lib/i18n.svelte'
  import { app, can, loadBoot, pref, setIncognito, toast, logout } from './lib/state.svelte'
  import { route, navigate } from './lib/router.svelte'
  import { ui } from './lib/ui.svelte'

  let bootError = $state(false)

  async function boot() {
    try {
      await loadBoot()
    } catch {
      bootError = true
    }
  }
  void boot()

  onAuthLost(() => {
    if (app.user) {
      void logout()
      toast(t('errors.session_expired'), { kind: 'bad' })
      navigate('/login', true)
    }
  })

  // Which screen may be shown: setup, login and the first retrieve come first.
  const gate = $derived.by(() => {
    const b = app.boot
    if (!b) return 'loading'
    if (route.name === 'link') return 'link'
    if (!b.has_users) return 'setup'
    if (!app.user) return 'login'
    if (!b.setup_complete) {
      if (!app.user.admin) return 'waiting'
      const ini = app.retrieve.initial
      if (route.name === 'first' || b.setup_stage === 'retrieving' || ini?.status === 'running' || ini?.status === 'queued') return 'first'
      return 'setup'
    }
    return 'app'
  })

  $effect(() => {
    const g = gate
    if (g === 'login' && route.name !== 'login') navigate('/login', true)
    else if (g === 'setup' && route.name !== 'setup') navigate('/setup', true)
    else if (g === 'first' && route.name !== 'first' && route.name !== 'setup') navigate('/first-retrieve', true)
    else if (g === 'app' && ['login', 'setup', 'link'].includes(route.name)) navigate('/', true)
    else if (g === 'app' && route.name === 'first' && !app.user?.admin) navigate('/', true)
  })

  $effect(() => {
    const titles: Record<string, string> = {
      overview: t('nav.overview'), browse: t('nav.browse'), spot: t('nav.browse'), downloads: t('nav.downloads'), history: t('nav.history'),
      favorites: t('nav.favorites'), searches: t('nav.searches'), settings: t('nav.settings'), users: t('nav.users'), arr: t('nav.arr'), help: t('nav.help'),
    }
    document.title = titles[route.name] ? titles[route.name] + ' · Spot++' : 'Spot++'
  })

  // Keyboard shortcuts (switchable in the preferences).
  let gPending = false
  function onKey(e: KeyboardEvent) {
    const el = e.target as HTMLElement
    const typing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || el.isContentEditable
    if (e.key === 'Escape') {
      if (ui.dialog) return void (ui.dialog = null)
      if (ui.drawer) return void (ui.drawer = null)
      if (ui.menu) return void (ui.menu = '')
      if (typing) {
        el.blur()
        return
      }
    }
    if (gate !== 'app' || typing || e.metaKey || e.ctrlKey || e.altKey || ui.dialog || !pref('shortcuts', true)) return
    if (gPending) {
      gPending = false
      const m: Record<string, string> = { o: '/', b: '/browse', f: '/favorites', z: '/searches', d: '/downloads', g: '/history', i: '/settings', h: '/help' }
      if (m[e.key]) {
        e.preventDefault()
        navigate(m[e.key])
      }
      return
    }
    if (e.key === 'g') {
      gPending = true
      setTimeout(() => (gPending = false), 900)
      return
    }
    if (e.key === '/') {
      const i = document.querySelector<HTMLInputElement>('#hq') || document.querySelector<HTMLInputElement>('#gq')
      if (i) {
        e.preventDefault()
        i.focus()
      }
      return
    }
    if (e.key === '?') {
      e.preventDefault()
      ui.dialog = { kind: 'shortcuts' }
      return
    }
    if (e.key === 'I' && e.shiftKey && can('incognito')) {
      setIncognito(!app.incognito)
      toast(app.incognito ? t('incognito.on') : t('incognito.off'))
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#if bootError}
  <div class="boot"><div class="stack g12" style="align-items:center"><Icon name="alert" size={22} /><p>{t('errors.boot')}</p><button class="btn" onclick={() => location.reload()}>{t('common.retry')}</button></div></div>
{:else if gate === 'loading'}
  <div class="boot"><span class="dot run"></span></div>
{:else if gate === 'link'}
  <Link token={route.params.token} />
{:else if gate === 'login'}
  <Login />
{:else if gate === 'setup'}
  <Setup step={+(route.params.step || 1)} />
{:else if gate === 'first' || (gate === 'app' && route.name === 'first' && app.user?.admin)}
  <FirstRetrieve />
{:else if gate === 'waiting'}
  <div class="solo"><div class="logincard stack g16"><h1 class="h1">{t('setup.waiting_title')}</h1><p class="sub">{t('setup.waiting_text')}</p><button class="btn" onclick={async () => { await logout(); navigate('/login') }}>{t('menu.logout')}</button></div></div>
{:else}
  <Shell>
    {#key route.name === 'spot' ? 'spot' + route.params.id : route.name}
      {#if route.name === 'overview'}<Overview />
      {:else if route.name === 'browse'}<Browse />
      {:else if route.name === 'spot'}<Detail id={+route.params.id} />
      {:else if route.name === 'downloads'}<Downloads />
      {:else if route.name === 'history'}<History />
      {:else if route.name === 'favorites'}<Favorites />
      {:else if route.name === 'searches'}<Searches />
      {:else if route.name === 'settings'}<Settings tab={route.params.tab || 'general'} />
      {:else if route.name === 'users'}<Users />
      {:else if route.name === 'arr'}<Arr />
      {:else if route.name === 'help'}<Help topic={route.params.topic || 'start'} />
      {:else}
        <div class="card empty"><div class="ic"><Icon name="search" size={22} /></div><p class="h2">{t('errors.page_not_found')}</p><a class="btn" href="/">{t('nav.overview')}</a></div>
      {/if}
    {/key}
  </Shell>
  {#if ui.drawer?.kind === 'preview'}<PreviewDrawer id={ui.drawer.id} />{/if}
{/if}
<Dialogs />
<HoverZoom />
{#if ui.lightbox}<Lightbox id={ui.lightbox.id} title={ui.lightbox.title} />{/if}
<Toasts />
