<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from './Icon.svelte'
  import { catIcon } from '../lib/icons'
  import Logo from './Logo.svelte'
  import RetCard from './RetCard.svelte'
  import { t, num } from '../lib/i18n.svelte'
  import { app, can, lang, logout, setIncognito, setPrefs, toast, pref, typeLabel, versionLabel } from '../lib/state.svelte'
  import { route, navigate } from '../lib/router.svelte'
  import { ui } from '../lib/ui.svelte'
  import { browse, emptyFilters, run, rememberQuery } from '../lib/browse.svelte'

  let { children }: { children: Snippet } = $props()
  let more = $state(false)
  let gq = $state('')

  const nav = $derived(
    [
      ['/', 'home', t('nav.overview'), 'overview', 'view'],
      ['/browse', 'browse', t('nav.browse'), 'browse', 'view'],
      ['/favorites', 'star', t('nav.favorites'), 'favorites', 'view'],
      ['/searches', 'bookmark', t('nav.searches'), 'searches', 'view'],
      ['/downloads', 'download', t('nav.downloads'), 'downloads', 'download'],
      ['/history', 'history', t('nav.history'), 'history', 'view'],
    ].filter((x) => can(x[4])),
  )
  const isOn = (name: string) => route.name === name || (name === 'browse' && route.name === 'spot')
  const cats = $derived(app.catalog?.categories || [])

  function openCat(type: string) {
    browse.q = ''
    browse.f = emptyFilters()
    browse.f.cat = +type[0]
    browse.f.types = [type]
    browse.fields = []
    navigate('/browse')
    void run()
  }

  function search(e: SubmitEvent) {
    e.preventDefault()
    browse.q = gq.trim()
    browse.f = emptyFilters()
    rememberQuery(browse.q)
    gq = ''
    navigate('/browse')
    void run()
  }

  function toggleIncognito() {
    setIncognito(!app.incognito)
    toast(app.incognito ? t('incognito.on') : t('incognito.off'))
  }

  async function doLogout() {
    ui.menu = ''
    await logout()
    navigate('/login')
  }

  function toggleTheme() {
    ui.menu = ''
    const dark = document.body.dataset.mode !== 'light'
    void setPrefs({ theme: dark ? 'light' : 'dark' })
  }

  const roleLabel = $derived(app.user ? t('roles.' + app.user.role) : '')
  const initial = $derived((app.user?.display_name || app.user?.username || '?').slice(0, 1).toUpperCase())

  $effect(() => {
    void route.path
    more = false
    ui.menu = ''
  })

  function docClick(e: MouseEvent) {
    if (ui.menu && !(e.target as Element).closest('.menuwrap')) ui.menu = ''
  }
</script>

{#snippet verLine()}
  {@const u = app.updates}
  <a class="verline" href={app.user?.admin ? '/settings/about' : undefined} title={u?.available ? t('updates.available_to', { version: u.latest }) : t('updates.version_title')}>
    {#if u?.available}<span class="dot upd" aria-hidden="true"></span>{/if}
    <span class="lbl stack" style="gap:2px;min-width:0"><span class="mono">{versionLabel(u)}</span>{#if u}<span>{t('updates.channel.' + u.channel)}</span>{#if u.available}<b>{t('updates.available')}</b>{/if}{/if}</span>
  </a>
{/snippet}


<svelte:document onclick={docClick} />

{#snippet treeLinks(cat: number)}
  {#if cat >= 2}
    {@const key = String(cat)}
    <a href="/browse" class={route.name === 'browse' && browse.f.types.length === 1 && browse.f.types[0] === key ? 'on' : ''} onclick={(e) => { e.preventDefault(); openCat(key) }}><Icon name="list" size={15} class="cic" />{t('tree.all_platforms')}<span class="cnt tab">{num(app.badges.types[key] || 0)}</span></a>
  {:else}
    {#each cats[cat].types as ty (ty.code)}
      {@const key = cat + ty.code}
      {#if key !== '0z3' || can('adult')}
        <a href="/browse" class={route.name === 'browse' && browse.f.types.length === 1 && browse.f.types[0] === key ? 'on' : ''} onclick={(e) => { e.preventDefault(); openCat(key) }}><Icon name={catIcon(key)} size={15} class="cic" />{t('typekeys.' + key)}<span class="cnt tab">{num(app.badges.types[key] || 0)}</span></a>
      {/if}
    {/each}
  {/if}
{/snippet}

<div class="app">
  <nav class="sidebar" aria-label={t('nav.main')}>
    <a class="brand" href="/"><Logo size={36} /><span>Spot<b>++</b></span></a>
    <div class="nav">
      {#each nav as [href, icon, label, name] (href)}
        <a {href} class={isOn(name) ? 'on' : ''} aria-current={isOn(name) ? 'page' : undefined} title={label}>
          <Icon name={icon} /><span class="lbl">{label}</span>
          {#if name === 'searches' && app.savedNew}<span class="new tab">{num(app.savedNew)}</span>{/if}
          {#if name === 'downloads' && app.badges.downloads_active}<span class="cnt tab">{t('nav.active', { count: app.badges.downloads_active })}</span>{/if}
          {#if name === 'favorites'}<span class="cnt tab">{num(app.badges.favorites)}</span>{/if}
        </a>
      {/each}
    </div>
    {#if can('view')}
      <div class="tree" aria-label={t('nav.categories')}>
        <p class="slabel">{t('nav.categories')}</p>
        {#each cats as c (c.id)}
          <details open={c.id === 0 || browse.f.cat === c.id}>
            <summary><Icon name="chevR" size={14} sw={2} class="chev" /><Icon name={catIcon(String(c.id))} size={16} class="cic" />{lang(c)}</summary>
            {@render treeLinks(c.id)}
          </details>
        {/each}
      </div>
    {/if}
    <RetCard />
    <div class="sfoot nav">
      {#if app.user?.admin}<a href="/users" class={route.name === 'users' ? 'on' : ''} title={t('nav.users')}><Icon name="users" /><span class="lbl">{t('nav.users')}</span></a>{/if}
      {#if can('api')}<a href="/arr" class={route.name === 'arr' ? 'on' : ''} title={t('nav.arr')}><Icon name="plug" /><span class="lbl">{t('nav.arr')}</span></a>{/if}
      <a href="/settings" class={route.name === 'settings' ? 'on' : ''} title={t('nav.settings')}><Icon name="settings" /><span class="lbl">{t('nav.settings')}</span></a>
      <a href="/help" class={route.name === 'help' ? 'on' : ''} title={t('nav.help')}><Icon name="help" /><span class="lbl">{t('nav.help')}</span></a>
      {@render verLine()}
    </div>
  </nav>
  <div class="main">
    <header class="topbar {app.incognito ? 'incog' : ''}">
      <a class="mlogo" href="/" aria-label={t('nav.home_label')}><Logo size={30} /></a>
      {#if route.name === 'browse'}
        <div class="row-flex" style="flex:1"><span class="h2">{t('nav.browse')}</span>{#if browse.f.types.length === 1}<span class="muted"><Icon name="chevR" size={14} /></span><span class="sub">{lang(cats[+browse.f.types[0][0]] || { nl: '', en: '' })} · {browse.f.types[0].length > 1 ? typeLabel(browse.f.types[0]) : t('tree.all_platforms')}</span>{/if}</div>
      {:else if can('view')}
        <form class="gsearch" role="search" onsubmit={search}>
          <Icon name="search" size={17} class="lead" />
          <input id="gq" type="search" placeholder={t('search.global_placeholder')} aria-label={t('search.label')} autocomplete="off" bind:value={gq} />
          {#if pref('shortcuts', true)}<span class="kbd">/</span>{/if}
        </form>
      {/if}
      <div class="row-flex" style="margin-left:auto;gap:8px;flex-wrap:nowrap">
        {#if can('incognito')}
          <button class="incog-btn" onclick={toggleIncognito} aria-pressed={app.incognito} title={t('incognito.button_title')}><Icon name="incog" size={17} /><span class="lbl">{app.incognito ? t('incognito.button_on') : t('incognito.button')}</span></button>
        {/if}
        {#if pref('shortcuts', true)}<button class="icon-btn kbbtn" onclick={() => (ui.dialog = { kind: 'shortcuts' })} aria-label={t('shortcuts.title')} title={t('shortcuts.title') + ' (?)'}><Icon name="keyboard" /></button>{/if}
        <div class="menuwrap">
          <button class="avatar" style="border:0;width:34px;height:34px" onclick={() => (ui.menu = ui.menu === 'user' ? '' : 'user')} aria-label={t('menu.account')} aria-expanded={ui.menu === 'user'}>{initial}</button>
          {#if ui.menu === 'user'}
            <div class="menu" role="menu">
              <div class="mh">{app.user?.display_name} · {roleLabel}</div>
              <a href="/settings" role="menuitem"><Icon name="settings" size={16} />{t('menu.preferences')}</a>
              <button role="menuitem" onclick={() => { ui.menu = ''; ui.dialog = { kind: 'password' } }}><Icon name="key" size={16} />{t('menu.password')}</button>
              {#if pref('shortcuts', true)}<button role="menuitem" onclick={() => { ui.menu = ''; ui.dialog = { kind: 'shortcuts' } }}><Icon name="keyboard" size={16} />{t('shortcuts.title')}</button>{/if}
              <button role="menuitem" onclick={toggleTheme}><Icon name={document.body.dataset.mode === 'light' ? 'moon' : 'sun'} size={16} />{document.body.dataset.mode === 'light' ? t('menu.dark') : t('menu.light')}</button>
              <hr />
              <button role="menuitem" onclick={doLogout}><Icon name="logout" size={16} />{t('menu.logout')}</button>
            </div>
          {/if}
        </div>
      </div>
    </header>
    {#if app.incognito}
      <div class="callout" style="border-radius:0;justify-content:center;padding:8px 16px;font-size:13px">
        <Icon name="incog" size={16} /><span>{t('incognito.banner')} <button class="link" style="font-size:13px" onclick={() => (ui.dialog = { kind: 'incognito' })}>{t('incognito.what')}</button></span>
      </div>
    {/if}
    <main class="content" id="content">{@render children()}</main>
  </div>
</div>

<div id="mnav">
  <nav class="mtabs" aria-label={t('nav.main')}>
    {#each [['/', 'home', t('nav.overview'), 'overview', 'view'], ['/browse', 'browse', t('nav.browse'), 'browse', 'view'], ['/searches', 'bookmark', t('nav.saved_short'), 'searches', 'view'], ['/downloads', 'download', t('nav.downloads'), 'downloads', 'download']].filter((x) => can(x[4])) as [href, icon, label, name] (href)}
      <a class="mt {isOn(name) ? 'on' : ''}" {href} aria-current={isOn(name) ? 'page' : undefined}><Icon name={icon} size={22} /><span>{label}</span>{#if name === 'searches' && app.savedNew}<i class="mdot"></i>{/if}</a>
    {/each}
    <button class="mt {more || ['favorites', 'history', 'users', 'arr', 'settings', 'help'].includes(route.name) ? 'on' : ''}" onclick={() => (more = !more)} aria-expanded={more}><Icon name="more" size={22} /><span>{t('nav.more')}</span></button>
  </nav>
  {#if more}
    <div class="scrim" style="z-index:55" onclick={() => (more = false)} role="presentation"></div>
    <div class="msheet" role="dialog" aria-label={t('nav.more')}>
      <RetCard />
      <div class="nav">
        {#if can('view')}<a href="/favorites" class={route.name === 'favorites' ? 'on' : ''}><Icon name="star" /><span>{t('nav.favorites')}</span></a>
          <a href="/history" class={route.name === 'history' ? 'on' : ''}><Icon name="history" /><span>{t('nav.history')}</span></a>{/if}
        {#if app.user?.admin}<a href="/users" class={route.name === 'users' ? 'on' : ''}><Icon name="users" /><span>{t('nav.users')}</span></a>{/if}
        {#if can('api')}<a href="/arr" class={route.name === 'arr' ? 'on' : ''}><Icon name="plug" /><span>{t('nav.arr')}</span></a>{/if}
        <a href="/settings" class={route.name === 'settings' ? 'on' : ''}><Icon name="settings" /><span>{t('nav.settings')}</span></a>
        <a href="/help" class={route.name === 'help' ? 'on' : ''}><Icon name="help" /><span>{t('nav.help')}</span></a>
      </div>
      {@render verLine()}
    </div>
  {/if}
</div>
