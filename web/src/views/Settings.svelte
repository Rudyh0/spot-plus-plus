<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import { del, get, post, put } from '../lib/api'
  import { errText, has, i18n, num, t } from '../lib/i18n.svelte'
  import { app, can, loadBoot, onEvent, pref, refreshRetrieve, refreshUpdates, setPrefs, toast, versionLabel } from '../lib/state.svelte'
  import { offerPill } from '../lib/offers'
  import type { Offer, UpdateStatus } from '../lib/types'
  import { clock, dateOnly, duration, fullDate, size, whenText } from '../lib/format'
  import { navigate } from '../lib/router.svelte'
  import { clientName, ui } from '../lib/ui.svelte'

  let { tab }: { tab: string } = $props()
  const admin = $derived(!!app.user?.admin)
  const personal = ['general', 'privacy']
  const adminTabs = ['server', 'retrieve', 'client', 'arr', 'images', 'security', 'storage', 'about']
  const icons: Record<string, string> = { general: 'settings', privacy: 'incog', server: 'server', retrieve: 'refresh', client: 'download', arr: 'link', images: 'image', security: 'shield', storage: 'db', about: 'info' }
  const cur = $derived(personal.includes(tab) || (admin && adminTabs.includes(tab)) ? tab : 'general')

  // Admin data.
  let S = $state<any>(null)
  let secrets = $state<Record<string, boolean>>({})
  let undecryptable = $state<string[]>([])
  let sys = $state<any>(null)
  let jobs = $state<any[] | null>(null)
  let sessions = $state<any[] | null>(null)
  let backfill = $state<any>(null)

  async function loadAdmin() {
    const r = await get<any>('/admin/settings')
    S = r.settings
    secrets = r.secrets
    undecryptable = r.undecryptable || []
  }
  $effect(() => {
    if (!admin) return
    void loadAdmin().catch((e) => toast(errText(e), { kind: 'bad' }))
  })
  $effect(() => {
    if (!admin) return
    if (['images', 'storage', 'security', 'about'].includes(cur)) get('/admin/system').then((r) => (sys = r)).catch(() => {})
    if (cur === 'retrieve') {
      get<{ jobs: any[] }>('/retrieve/history').then((r) => (jobs = r.jobs)).catch(() => {})
      get<any>('/retrieve').then((r) => (backfill = r.backfill_state)).catch(() => {})
    }
    if (cur === 'security') get<{ sessions: any[] }>('/admin/sessions').then((r) => (sessions = r.sessions)).catch(() => {})
  })

  async function patch(p: Record<string, unknown>, msg = t('settings.saved')) {
    try {
      const r = await put<{ settings: any; secrets?: Record<string, boolean> }>('/admin/settings', p)
      S = r.settings
      // A changed address removes the password or key stored for it.
      if (r.secrets) secrets = r.secrets
      toast(msg)
      if ('client_type' in p || 'client_categories' in p || 'radarr' in p || 'sonarr' in p) void loadBoot()
      if ('retrieve_every' in p || 'new_every' in p) void refreshRetrieve()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
      await loadAdmin()
    }
  }
  async function setSecret(name: string, value: string, quiet = false) {
    try {
      await put('/admin/secrets', { name, value })
      secrets[name] = !!value
      if (!quiet) toast(t('settings.saved'))
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }

  // Server.
  let srv = $state({ host: '', port: 563, tls: true, username: '', password: '' })
  let psrv = $state({ host: '', port: 563, tls: true, username: '', password: '' })
  let srvTest = $state<any>(null)
  let testing = $state(false)
  $effect(() => {
    if (S) {
      srv = { ...S.nntp, password: '' }
      psrv = { host: S.post.host, port: S.post.port || 563, tls: S.post.tls, username: S.post.username, password: '' }
    }
  })
  async function saveServer() {
    await patch({ nntp: { host: srv.host.trim(), port: +srv.port, tls: srv.tls, username: srv.username.trim() }, post_separate: S.post_separate, post: { host: psrv.host.trim(), port: +psrv.port, tls: psrv.tls, username: psrv.username.trim() } })
    if (srv.password) await setSecret('nntp.password', srv.password)
    if (psrv.password) await setSecret('post.password', psrv.password)
    srv.password = psrv.password = ''
  }
  async function testServer(postServer = false) {
    testing = true
    srvTest = null
    const s = postServer ? psrv : srv
    try {
      srvTest = await post('/admin/test/server', { server: { host: s.host, port: +s.port, tls: s.tls, username: s.username }, password: s.password || undefined, post: postServer })
    } catch (e) {
      srvTest = { ok: false, error: errText(e) }
    } finally {
      testing = false
    }
  }

  // Updates.
  let updChecking = $state(false)
  async function checkNow() {
    updChecking = true
    try {
      app.updates = await post<UpdateStatus>('/admin/updates/check', {})
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      updChecking = false
    }
  }
  function updText(): string {
    const u = app.updates
    if (!u) return ''
    if (!u.enabled && !u.checked_at) return t('updates.off')
    if (!u.checked_at) return t('updates.never')
    const when = whenText(u.checked_at)
    if (u.error) return t('updates.failed', { when })
    return u.available ? t('updates.newer', { version: u.latest, when }) : t('updates.current', { when })
  }

  // Client.
  let cl = $state({ url: '', web: '', username: '', secret: '' })
  let clTest = $state<any>(null)
  $effect(() => {
    if (S) cl = { url: S.client.url, web: S.client.web_url || '', username: S.client.username, secret: '' }
  })
  async function saveClient() {
    await patch({ client_type: S.client.type, client_url: cl.url.trim(), client_web_url: cl.web.trim(), client_username: cl.username.trim(), progress_polling: S.progress_polling, client_categories: S.client.categories })
    if (cl.secret) await setSecret(S.client.type === 'sabnzbd' ? 'client.apikey' : 'client.password', cl.secret)
    cl.secret = ''
  }
  async function testClient() {
    testing = true
    clTest = null
    try {
      clTest = await post('/admin/test/client', { type: S.client.type, url: cl.url, username: cl.username, secret: cl.secret || undefined })
    } catch (e) {
      clTest = { ok: false, error: errText(e) }
    } finally {
      testing = false
    }
  }
  // Radarr and Sonarr.
  type ArrTest = { ok: boolean; version?: string; profiles?: { id: number; name: string }[]; root_folders?: string[]; category?: string; error_code?: string; error?: string }
  let arrForm = $state<Record<string, { enabled: boolean; url: string; key: string; quality_profile: number; root_folder: string; category: string; monitor: string }>>({})
  let arrTest = $state<Record<string, ArrTest | null>>({ radarr: null, sonarr: null })
  let arrBusy = $state('')
  $effect(() => {
    if (S) for (const k of ['radarr', 'sonarr']) arrForm[k] = { ...S[k], key: '' }
  })
  async function testArr(k: string) {
    arrBusy = k
    arrTest[k] = null
    try {
      const f = arrForm[k]
      const r = await post<ArrTest>('/admin/test/arr', { app: k, url: f.url.trim(), api_key: f.key.trim() || undefined })
      arrTest[k] = r
      if (r.ok) {
        // Fill in what is still empty from what the app reports.
        if (!f.quality_profile && r.profiles?.length) f.quality_profile = r.profiles[0].id
        if (!f.root_folder && r.root_folders?.length) f.root_folder = r.root_folders[0]
        if (!f.category && r.category) f.category = r.category
      }
    } catch (e) {
      arrTest[k] = { ok: false, error: errText(e) }
    } finally {
      arrBusy = ''
    }
  }
  async function saveArr(k: string) {
    const { key, ...f } = arrForm[k]
    f.url = f.url.trim()
    // Address first: a new address removes the key stored for the old one.
    await patch({ [k]: f })
    if (key.trim()) await setSecret(k + '.apikey', key.trim(), true)
  }
  // Offering new spots to Radarr and Sonarr.
  type OfferApp = { active: boolean; last_run: number; error_code: string; error: string; offered: number; approved: number }
  let offers = $state<{ apps: Record<string, OfferApp>; recent: Offer[] } | null>(null)
  let offerAddr = $state('')
  $effect(() => {
    if (S) offerAddr = S.internal_url || S.public_url || location.origin
  })
  const loadOffers = () => get<NonNullable<typeof offers>>('/admin/offers').then((r) => (offers = r)).catch(() => {})
  $effect(() => {
    if (!admin || cur !== 'arr') return
    void loadOffers()
    const iv = setInterval(() => void loadOffers(), 30_000)
    const off = onEvent((type) => { if (type === 'offers') void loadOffers() })
    return () => { clearInterval(iv); off() }
  })
  async function setPush(k: string, on: boolean) {
    await patch({ internal_url: offerAddr.trim(), [k]: { ...S[k], push: on } })
    await loadOffers()
  }
  const appName = (k: string) => (k === 'radarr' ? 'Radarr' : 'Sonarr')
  function offerText(k: string): string {
    if (!S[k].enabled) return t('offers.need_link', { app: appName(k) })
    if (!S[k].push) return t('offers.off')
    const o = offers?.apps[k]
    if (o?.error_code) return t('offers.errors.' + o.error_code, { app: appName(k) }) + ' ' + t('offers.retry')
    if (!o?.offered) return t('offers.waiting')
    return t('offers.stats', { offered: o.offered, approved: o.approved }) + (o.last_run ? ' · ' + t('offers.checked', { time: clock(o.last_run) }) : '')
  }
  // How often new spots come in: the quick checks, or else the schedule.
  const spotEvery = $derived(!S?.retrieve_every ? 0 : S.new_every > 0 && S.new_every < S.retrieve_every ? S.new_every : S.retrieve_every)
  const quick = $derived(app.retrieve.new)
  function quickText(): string {
    if (!S.retrieve_every) return t('settings.retrieve.quick_manual')
    const d = t('settings.retrieve.quick_d')
    if (!S.new_every || !quick?.finished_at) return d
    if (quick.status === 'failed') return d + ' ' + t('settings.retrieve.quick_failed', { time: clock(quick.finished_at), reason: has('retrieve.errors.' + quick.error_code) ? t('retrieve.errors.' + quick.error_code) : t('retrieve.errors.internal') })
    return d + ' ' + t('settings.retrieve.quick_last', { time: clock(quick.finished_at), count: quick.spots })
  }
  const typeKeys = ['0z0', '0z1', '0z2', '0z3', '0z4', '1z0', '1z1', '1z2', '1z3', '2', '3']

  // Retrieve controls.
  async function retrieveAction(path: string, body: unknown, msg: string) {
    try {
      await post(path, body)
      toast(msg)
      await refreshRetrieve()
      backfill = (await get<any>('/retrieve')).backfill_state
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  const upd = $derived(app.retrieve.update)
  const back = $derived(app.retrieve.backfill)
  const backfillDate = $derived(S?.backfill_to ? new Date(S.backfill_to * 1000).toISOString().slice(0, 10) : '')

  // Storage.
  let integrity = $state<any>(null)
  let checking = $state(false)
  async function checkIntegrity() {
    checking = true
    try {
      integrity = await post('/admin/integrity')
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      checking = false
    }
  }
  let backingUp = $state(false)
  async function backupNow() {
    backingUp = true
    try {
      const r = await post<{ path: string; bytes: number }>('/admin/backup')
      toast(t('settings.storage.backup_made', { path: r.path }))
      sys = await get('/admin/system')
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      backingUp = false
    }
  }

  const cacheUsed = $derived(sys?.cache ? (sys.cache['image-thumb'] || 0) + (sys.cache['image-full'] || 0) + (sys.cache['nzb'] || 0) : 0)
  let proxies = $state('')
  $effect(() => {
    if (S) proxies = (S.trusted_proxies || []).join(', ')
  })
  const jobLabel = (j: any) => (j.status === 'failed' ? t('settings.retrieve.failed', { reason: has('retrieve.errors.' + j.error_code) ? t('retrieve.errors.' + j.error_code) : j.error || '' }) : t('settings.retrieve.status.' + j.status))
</script>

{#snippet row(title: string, desc: string)}<div><p class="t">{title}</p>{#if desc}<p class="d">{desc}</p>{/if}</div>{/snippet}

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.settings')}</h1><p class="sub">{admin ? t('settings.intro_admin') : t('settings.intro')}</p></div></div>
<div class="twocol">
  <nav class="subnav" aria-label={t('nav.settings')}>
    <div class="mh">{t('settings.personal')}</div>
    {#each personal as k (k)}<button class={k === cur ? 'on' : ''} onclick={() => navigate('/settings/' + k)}><Icon name={icons[k]} size={17} />{t('settings.tabs.' + k)}</button>{/each}
    {#if admin}<div class="mh">{t('settings.admin')}</div>
      {#each adminTabs as k (k)}<button class={k === cur ? 'on' : ''} onclick={() => navigate('/settings/' + k)}><Icon name={icons[k]} size={17} />{t('settings.tabs.' + k)}</button>{/each}{/if}
  </nav>
  <div class="stack g24">
    {#if undecryptable.length && admin}<div class="callout bad"><Icon name="alert" size={18} /><span>{t('settings.undecryptable', { names: undecryptable.join(', ') })}</span></div>{/if}

    {#if cur === 'general'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.display')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.language'), t('settings.language_d'))}<div class="ctl"><select class="input" style="width:200px" value={i18n.lang} onchange={(e) => setPrefs({ language: (e.target as HTMLSelectElement).value as 'nl' | 'en' })}><option value="nl">Nederlands</option><option value="en">English</option></select></div></div>
        <div class="setrow">{@render row(t('settings.theme'), '')}<div class="ctl"><div class="seg">{#each ['dark', 'light', 'system'] as m (m)}<button aria-pressed={pref('theme', 'dark') === m} onclick={() => setPrefs({ theme: m as 'dark' })}>{t('settings.themes.' + m)}</button>{/each}</div></div></div>
        <div class="setrow">{@render row(t('settings.density'), t('settings.density_d'))}<div class="ctl"><div class="seg"><button aria-pressed={pref('density', 'comfy') === 'comfy'} onclick={() => setPrefs({ density: 'comfy' })}>{t('settings.density_comfy')}</button><button aria-pressed={pref('density', 'comfy') === 'dense'} onclick={() => setPrefs({ density: 'dense' })}>{t('settings.density_dense')}</button></div></div></div>
        <div class="setrow">{@render row(t('settings.sort'), '')}<div class="ctl"><select class="input" style="width:200px" value={pref('sort', 'relevance')} onchange={(e) => setPrefs({ sort: (e.target as HTMLSelectElement).value })}>{#each ['relevance', 'date', 'size', 'comments'] as s (s)}<option value={s}>{t('browse.sorts.' + s)}</option>{/each}</select></div></div>
        <div class="setrow">{@render row(t('settings.search_fields'), t('settings.search_fields_d'))}<div class="ctl" style="flex-wrap:wrap;gap:4px 12px;justify-content:flex-end">{#each app.catalog?.fields || [] as f (f)}<label class="check"><input type="checkbox" checked={pref('search_fields', ['title']).includes(f)} onchange={(e) => { const on = (e.target as HTMLInputElement).checked; let l = pref('search_fields', ['title']).filter((x) => x !== f); if (on) l = [...l, f]; void setPrefs({ search_fields: l.length ? l : ['title'] }) }} />{t('search.fields.' + f)}</label>{/each}</div></div>
        <div class="setrow">{@render row(t('settings.shortcuts'), t('settings.shortcuts_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('shortcuts', true)} onchange={(e) => setPrefs({ shortcuts: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
      </div></section>
      {#if can('adult')}
        <section class="card"><div class="chead"><h2 class="h3">{t('settings.adult')}</h2></div><div class="sect">
          <div class="setrow">{@render row(t('settings.adult_overview'), t('settings.adult_overview_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('adult_overview', false)} onchange={(e) => setPrefs({ adult_overview: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
          <div class="setrow">{@render row(t('settings.blur'), t('settings.blur_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('blur_adult', true)} onchange={(e) => setPrefs({ blur_adult: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        </div></section>
      {/if}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.account')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.password'), app.user?.pw_changed_at ? t('settings.password_changed', { date: dateOnly(app.user.pw_changed_at) }) : '')}<div class="ctl"><button class="btn btn-sm" onclick={() => (ui.dialog = { kind: 'password' })}>{t('common.change')}</button></div></div>
        {#if can('api')}<div class="setrow">{@render row(t('settings.apikey'), t('settings.apikey_d'))}<div class="ctl"><a class="btn btn-sm" href="/arr">{t('common.manage')}</a></div></div>{/if}
      </div></section>
    {:else if cur === 'privacy'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.history')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.track_views'), t('settings.track_views_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('track_views', true)} onchange={(e) => setPrefs({ track_views: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        {#if can('download')}<div class="setrow">{@render row(t('settings.track_downloads'), t('settings.track_downloads_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('track_downloads', true)} onchange={(e) => setPrefs({ track_downloads: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>{/if}
        <div class="setrow">{@render row(t('settings.dim_seen'), t('settings.dim_seen_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('dim_seen', true)} onchange={(e) => setPrefs({ dim_seen: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('settings.recent'), t('settings.recent_d'))}<div class="ctl"><button class="btn btn-sm" onclick={() => { void setPrefs({ recent_searches: [] }); toast(t('settings.recent_cleared')) }}>{t('common.clear')}</button></div></div>
      </div></section>
      {#if can('incognito')}
        <section class="card"><div class="chead"><h2 class="h3">{t('incognito.button')}</h2></div><div class="sect">
          {#if can('download')}<div class="setrow">{@render row(t('settings.ask_name'), t('settings.ask_name_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={pref('ask_name', false)} onchange={(e) => setPrefs({ ask_name: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>{/if}
          <div class="setrow">{@render row(t('settings.incognito_info'), t('settings.incognito_info_d'))}<div class="ctl"><button class="btn btn-sm" onclick={() => (ui.dialog = { kind: 'incognito' })}>{t('common.view')}</button></div></div>
        </div></section>
      {/if}
    {:else if !S}
      <div class="skel" style="height:300px"></div>
    {:else if cur === 'server'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.server.title')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('setup.s4.host'), '')}<div class="ctl"><input class="input" bind:value={srv.host} style="width:240px" /></div></div>
        <div class="setrow">{@render row(t('settings.server.port_tls'), '')}<div class="ctl"><div class="row-flex" style="flex-wrap:nowrap"><input class="input" type="number" bind:value={srv.port} style="width:90px" /><label class="switch"><input type="checkbox" bind:checked={srv.tls} /><span class="tr"></span></label><span class="hint">TLS</span></div></div></div>
        <div class="setrow">{@render row(t('login.username'), '')}<div class="ctl"><input class="input" bind:value={srv.username} style="width:240px" autocomplete="off" /></div></div>
        <div class="setrow">{@render row(t('login.password'), t('settings.secret_hint'))}<div class="ctl"><input class="input" type="password" bind:value={srv.password} style="width:240px" autocomplete="off" placeholder={secrets['nntp.password'] ? t('common.stored') : t('common.not_set')} /></div></div>
        <div class="setrow">{@render row(t('settings.server.groups'), t('settings.server.groups_d'))}<div class="ctl"><span class="mono" style="font-size:12.5px">{S.groups.spots} · {S.groups.comments} · {S.groups.reports} · {S.groups.nzb}</span></div></div>
        <div class="setrow">{@render row(t('setup.s4.post_sep'), t('setup.s4.post_sep_hint'))}<div class="ctl"><label class="switch"><input type="checkbox" bind:checked={S.post_separate} /><span class="tr"></span></label></div></div>
        {#if S.post_separate}
          <div class="setrow">{@render row(t('setup.s4.post_host'), '')}<div class="ctl"><div class="row-flex" style="flex-wrap:nowrap"><input class="input" bind:value={psrv.host} style="width:170px" placeholder="post.provider.nl" /><input class="input" type="number" bind:value={psrv.port} style="width:80px" /><label class="switch"><input type="checkbox" bind:checked={psrv.tls} /><span class="tr"></span></label></div></div></div>
          <div class="setrow">{@render row(t('settings.server.post_login'), t('settings.secret_hint'))}<div class="ctl"><div class="row-flex" style="flex-wrap:nowrap"><input class="input" bind:value={psrv.username} style="width:120px" placeholder={t('login.username')} autocomplete="off" /><input class="input" type="password" bind:value={psrv.password} style="width:120px" placeholder={secrets['post.password'] ? t('common.stored') : t('login.password')} autocomplete="off" /></div></div></div>
        {/if}
      </div>
        <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px">
          <span class="hint">{#if testing}{t('setup.s4.connecting', { host: srv.host })}{:else if srvTest?.ok}{t('settings.server.test_ok')}{srvTest.posting !== undefined ? ' · ' + (srvTest.posting ? t('setup.s4.posting_yes') : t('setup.s4.posting_no')) : ''}{:else if srvTest}<span style="color:var(--danger)">{srvTest.error}</span>{/if}</span>
          <div class="row-flex"><button class="btn btn-sm" onclick={() => testServer(false)} disabled={testing}><Icon name="plug" size={14} />{t('setup.s4.test')}</button>{#if S.post_separate}<button class="btn btn-sm" onclick={() => testServer(true)} disabled={testing}>{t('settings.server.test_post')}</button>{/if}<button class="btn btn-sm btn-primary" onclick={saveServer}>{t('common.save')}</button></div>
        </div></section>
    {:else if cur === 'retrieve'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.retrieve.conns')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('setup.s5.maint'), t('settings.retrieve.maint_d'))}<div class="ctl"><input class="input tab" type="number" min="1" max="100" style="width:90px" value={S.conn_maint} onchange={(e) => patch({ conn_maint: +(e.target as HTMLInputElement).value })} /></div></div>
        <div class="setrow">{@render row(t('setup.s5.initial'), app.retrieve.initial?.status === 'completed' ? t('settings.retrieve.initial_done', { date: fullDate(app.retrieve.initial.finished_at) }) : t('setup.s5.initial_hint'))}<div class="ctl"><input class="input tab" type="number" min="1" max="100" style="width:90px" value={S.conn_initial} onchange={(e) => patch({ conn_initial: +(e.target as HTMLInputElement).value })} /></div></div>
      </div></section>
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.retrieve.plan')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('setup.s8.every'), app.nextRun ? t('retrieve.card.next', { time: clock(app.nextRun) }) : '')}<div class="ctl"><select class="input" style="width:200px" value={S.retrieve_every} onchange={(e) => patch({ retrieve_every: +(e.target as HTMLSelectElement).value })}>{#each [5, 15, 30, 60, 0] as v (v)}<option value={v}>{t('settings.every.' + v)}</option>{/each}</select></div></div>
        <div class="setrow">{@render row(t('settings.retrieve.quick'), quickText())}<div class="ctl"><select class="input" style="width:200px" value={S.new_every} disabled={!S.retrieve_every} onchange={(e) => patch({ new_every: +(e.target as HTMLSelectElement).value })}>{#each [1, 2, 5, 10, 0] as v (v)}<option value={v}>{v ? t('settings.every.' + v) : t('settings.retrieve.quick_off')}</option>{/each}</select></div></div>
        <div class="setrow">{@render row(t('settings.retrieve.backfill'), backfill ? (backfill.done ? t('settings.retrieve.backfill_done') : backfill.percent >= 0 ? t('settings.retrieve.backfill_state', { percent: backfill.percent }) : t('settings.retrieve.backfill_not_started')) + ' · ' + t('settings.retrieve.backfill_low') : '')}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.backfill} onchange={(e) => patch({ backfill: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('settings.retrieve.backfill_to'), t('settings.retrieve.backfill_to_d'))}<div class="ctl"><input class="input" type="date" style="width:170px" value={backfillDate} onchange={(e) => { const v = (e.target as HTMLInputElement).value; void patch({ backfill_to: v ? Math.floor(new Date(v).getTime() / 1000) : 0 }) }} /></div></div>
        <div class="setrow">{@render row(t('setup.s8.retention'), t('setup.s8.retention_d'))}<div class="ctl"><select class="input" style="width:200px" value={S.retention_days} onchange={(e) => patch({ retention_days: +(e.target as HTMLSelectElement).value })}>{#each [0, 730, 365, 180] as v (v)}<option value={v}>{t('settings.retention.' + v)}</option>{/each}</select></div></div>
        <div class="setrow">{@render row(t('setup.s6.adult'), t('setup.s6.adult_hint'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.import_adult} onchange={(e) => patch({ import_adult: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('setup.s6.comments'), '')}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.fetch_comments} onchange={(e) => patch({ fetch_comments: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('setup.s6.reports'), '')}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.fetch_reports} onchange={(e) => patch({ fetch_reports: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('settings.retrieve.spam'), t('settings.retrieve.spam_d'))}<div class="ctl"><input class="input tab" type="number" min="0" max="1000" style="width:90px" value={S.spam_threshold} onchange={(e) => patch({ spam_threshold: +(e.target as HTMLInputElement).value })} /></div></div>
      </div>
        <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px;flex-wrap:wrap;gap:8px">
          <span class="hint">{upd?.status === 'running' ? t('retrieve.card.running') : back?.status === 'running' ? t('overview.backfill_running', { percent: Math.max(0, back.percent) }) : ''}</span>
          <div class="row-flex">
            {#if upd?.status === 'running'}<button class="btn btn-sm" onclick={() => retrieveAction('/retrieve/cancel', { kind: 'update' }, t('settings.retrieve.cancelled'))}>{t('settings.retrieve.cancel')}</button>
            {:else}<button class="btn btn-sm" onclick={() => retrieveAction('/retrieve/run', {}, t('retrieve.started'))}><Icon name="refresh" size={14} />{t('retrieve.card.now')}</button>{/if}
            {#if back?.status === 'running'}<button class="btn btn-sm" onclick={() => retrieveAction('/retrieve/cancel', { kind: 'backfill' }, t('settings.retrieve.backfill_paused'))}>{t('settings.retrieve.pause_backfill')}</button>
            {:else}<button class="btn btn-sm" onclick={() => retrieveAction('/retrieve/backfill', { action: 'reset' }, t('settings.retrieve.backfill_started'))}>{t('settings.retrieve.start_backfill')}</button>{/if}
          </div>
        </div></section>
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.retrieve.history')}</h2><span class="hint">{t('settings.retrieve.history_d')}</span></div>
        <div style="overflow:auto"><table class="tbl"><thead><tr><th>{t('settings.retrieve.started')}</th><th>{t('settings.retrieve.kind')}</th><th class="r">{t('settings.retrieve.duration')}</th><th class="r">{t('settings.retrieve.new_spots')}</th><th class="r">{t('settings.retrieve.comments')}</th><th>{t('settings.retrieve.result')}</th></tr></thead><tbody>
          {#each jobs || [] as j (j.id)}
            <tr><td class="tab">{j.started_at ? fullDate(j.started_at) : '—'}</td><td>{t('settings.retrieve.kinds.' + j.kind)}{j.trigger === 'manual' ? ' · ' + t('retrieve.trigger.manual') : ''}</td><td class="r tab">{j.finished_at && j.started_at ? duration(j.finished_at - j.started_at) : '—'}</td><td class="r tab">{num(j.spots)}</td><td class="r tab">{num(j.comments)}</td><td><span class="pill {j.status === 'completed' ? 'pill-ok' : j.status === 'failed' ? 'pill-bad' : j.status === 'running' ? 'pill-accent' : ''}">{jobLabel(j)}</span></td></tr>
          {:else}<tr><td colspan="6" class="hint">{t('settings.retrieve.no_history')}</td></tr>{/each}
        </tbody></table></div></section>
    {:else if cur === 'client'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.client.title')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.client.type'), '')}<div class="ctl"><div class="seg">{#each [['sabnzbd', 'SABnzbd'], ['nzbget', 'NZBGet'], ['none', t('common.none')]] as [k, l] (k)}<button aria-pressed={S.client.type === k} onclick={() => { S.client.type = k; clTest = null }}>{l}</button>{/each}</div></div></div>
        {#if S.client.type !== 'none'}
          <div class="setrow">{@render row(t('setup.s7.url'), t('setup.s7.url_hint'))}<div class="ctl"><input class="input" bind:value={cl.url} style="width:240px" /></div></div>
          <div class="setrow">{@render row(t('settings.client.web_url'), t('settings.client.web_url_d'))}<div class="ctl"><input class="input" bind:value={cl.web} placeholder={cl.url} style="width:240px" /></div></div>
          {#if S.client.type === 'nzbget'}<div class="setrow">{@render row(t('login.username'), '')}<div class="ctl"><input class="input" bind:value={cl.username} style="width:240px" autocomplete="off" /></div></div>{/if}
          <div class="setrow">{@render row(S.client.type === 'sabnzbd' ? t('setup.s7.apikey') : t('login.password'), t('settings.secret_hint'))}<div class="ctl"><input class="input mono" type="password" bind:value={cl.secret} style="width:240px" autocomplete="off" placeholder={secrets['client.apikey'] || secrets['client.password'] ? t('common.stored') : t('common.not_set')} /></div></div>
          <div class="setrow">{@render row(t('settings.client.polling'), t('settings.client.polling_d'))}<div class="ctl"><label class="switch"><input type="checkbox" bind:checked={S.progress_polling} /><span class="tr"></span></label></div></div>
        {/if}
      </div>
        <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px">
          <span class="hint">{#if testing}{t('setup.s4.connecting', { host: cl.url })}{:else if clTest?.ok}{t('setup.s7.connected', { client: S.client.type === 'sabnzbd' ? 'SABnzbd' : 'NZBGet', version: clTest.version })}{:else if clTest}<span style="color:var(--danger)">{has('errors.' + clTest.error_code) ? t('errors.' + clTest.error_code) : clTest.error}</span>{/if}</span>
          <div class="row-flex">{#if S.client.type !== 'none'}<button class="btn btn-sm" onclick={testClient} disabled={testing}><Icon name="plug" size={14} />{t('setup.s4.test')}</button>{/if}<button class="btn btn-sm btn-primary" onclick={saveClient}>{t('common.save')}</button></div>
        </div></section>
      {#if S.client.type !== 'none'}
        <section class="card"><div class="chead"><h2 class="h3">{t('settings.client.mapping')}</h2><span class="hint">{t('settings.client.mapping_d')}</span></div><table class="tbl"><tbody>
          {#each typeKeys as k (k)}
            <tr><td>{t('typekeys.' + k)}</td><td style="width:240px">{#if clTest?.ok}<select class="input" style="height:34px" bind:value={S.client.categories[k]}><option value="">{t('settings.client.no_category')}</option>{#each clTest.categories as c (c)}<option value={c}>{c}</option>{/each}{#if S.client.categories[k] && !clTest.categories.includes(S.client.categories[k])}<option value={S.client.categories[k]}>{S.client.categories[k]}</option>{/if}</select>{:else}<input class="input" style="height:34px" bind:value={S.client.categories[k]} placeholder={t('settings.client.no_category')} />{/if}</td></tr>
          {/each}
        </tbody></table><div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px"><span class="hint">{t('settings.client.mapping_hint')}</span><button class="btn btn-sm btn-primary" onclick={saveClient}>{t('common.save')}</button></div></section>
      {/if}
    {:else if cur === 'arr'}
      <div class="callout" style="margin-bottom:16px"><Icon name="info" size={18} /><span style="font-size:13px">{t('arrlink.intro')}</span></div>
      <section class="card"><div class="chead"><h2 class="h3">{t('offers.title')}</h2><span class="hint">{t('offers.sub')}</span></div>
        <p class="sub pad" style="padding-bottom:4px;font-size:13px">{t('offers.intro')}</p>
        <div class="sect">
          <div class="setrow">{@render row(t('offers.address'), t('offers.address_d'))}<div class="ctl"><input class="input mono" style="width:260px" bind:value={offerAddr} placeholder="http://spotpp:8384" autocomplete="off" onchange={() => { if (S.radarr.push || S.sonarr.push) void patch({ internal_url: offerAddr.trim() }) }} /></div></div>
          {#each ['radarr', 'sonarr'] as k (k)}
            <div class="setrow">{@render row(t(k === 'radarr' ? 'offers.films' : 'offers.series'), offerText(k))}<div class="ctl"><label class="switch"><input type="checkbox" aria-label={t(k === 'radarr' ? 'offers.films' : 'offers.series')} checked={S[k].push && S[k].enabled} disabled={!S[k].enabled} onchange={(e) => setPush(k, e.currentTarget.checked)} /><span class="tr"></span></label></div></div>
          {/each}
        </div>
        <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px"><span class="hint">{!spotEvery ? t('offers.every_manual') : spotEvery === 1 ? t('offers.every_one') : t('offers.every', { minutes: spotEvery })}</span><a class="link" style="font-size:13px" href="/settings/retrieve">{t('offers.change')}</a></div>
      </section>
      {#if offers && (offers.recent.length || S.radarr.push || S.sonarr.push)}
        <section class="card"><div class="chead"><h2 class="h3">{t('offers.recent')}</h2><span class="hint">{t('offers.recent_d')}</span></div>
          {#if offers.recent.some((o) => o.state === 'not_fetched')}<div class="pad" style="padding-bottom:0"><div class="callout bad"><Icon name="alert" size={18} /><span>{t('offers.not_fetched_d', { app: appName(offers.recent.find((o) => o.state === 'not_fetched')!.app) })}</span></div></div>{/if}
          {#if offers.recent.length}<table class="tbl tstack"><tbody>
            {#each offers.recent as o (o.app + o.spot_id)}
              <tr><td><a class="link" href="/spot/{o.spot_id}" style="overflow-wrap:anywhere">{o.title}</a>{#if o.reasons.length}<br /><span class="hint">{o.reasons.join(' · ')}</span>{/if}</td><td class="hint">{appName(o.app)}</td><td class="hint tab">{whenText(o.at)}</td><td class="r"><span class="pill {offerPill(o.state)}">{t('offers.states.' + o.state, { app: appName(o.app) })}</span></td></tr>
            {/each}
          </tbody></table>{:else}<p class="hint pad">{t('offers.none')}</p>{/if}
        </section>
      {/if}
      {#each ['radarr', 'sonarr'] as k (k)}
        {@const f = arrForm[k]}
        {@const r = arrTest[k]}
        {@const name = k === 'radarr' ? 'Radarr' : 'Sonarr'}
        {#if f}
          <section class="card"><div class="chead"><h2 class="h3">{name}</h2><span class="hint">{t(k === 'radarr' ? 'arrlink.radarr_d' : 'arrlink.sonarr_d')}</span></div><div class="sect">
            <div class="setrow">{@render row(t('arrlink.enabled', { app: name }), t('arrlink.enabled_d', { app: name }))}<div class="ctl"><label class="switch"><input type="checkbox" bind:checked={f.enabled} /><span class="tr"></span></label></div></div>
            <div class="setrow">{@render row(t('arrlink.url'), t('arrlink.url_d', { app: name }))}<div class="ctl"><input class="input mono" bind:value={f.url} style="width:260px" placeholder={k === 'radarr' ? 'http://radarr:7878' : 'http://sonarr:8989'} autocomplete="off" /></div></div>
            <div class="setrow">{@render row(t('setup.s7.apikey'), t('arrlink.key_d', { app: name }))}<div class="ctl"><input class="input mono" type="password" bind:value={f.key} style="width:260px" autocomplete="off" placeholder={secrets[k + '.apikey'] ? t('common.stored') : t('common.not_set')} /></div></div>
            <div class="setrow">{@render row(t('arrlink.profile'), t('arrlink.profile_d'))}<div class="ctl">{#if r?.ok && r.profiles}<select class="input" style="width:260px" bind:value={f.quality_profile}>{#each r.profiles as p (p.id)}<option value={p.id}>{p.name}</option>{/each}</select>{:else}<span class="hint">{f.quality_profile ? t('arrlink.profile_id', { id: f.quality_profile }) : t('arrlink.test_first')}</span>{/if}</div></div>
            <div class="setrow">{@render row(t('arrlink.root'), t('arrlink.root_d'))}<div class="ctl">{#if r?.ok && r.root_folders}<select class="input mono" style="width:260px" bind:value={f.root_folder}>{#each r.root_folders as p (p)}<option value={p}>{p}</option>{/each}{#if f.root_folder && !r.root_folders.includes(f.root_folder)}<option value={f.root_folder}>{f.root_folder}</option>{/if}</select>{:else}<span class="hint mono">{f.root_folder || t('arrlink.test_first')}</span>{/if}</div></div>
            <div class="setrow">{@render row(t('arrlink.monitor'), t(k === 'radarr' ? 'arrlink.monitor_radarr_d' : 'arrlink.monitor_sonarr_d'))}<div class="ctl"><select class="input" style="width:260px" bind:value={f.monitor}>{#each k === 'radarr' ? ['movie', 'none'] : ['future', 'all', 'none'] as m (m)}<option value={m}>{t('arrlink.monitors.' + m)}</option>{/each}</select></div></div>
            <div class="setrow">{@render row(t('arrlink.category'), t('arrlink.category_d', { app: name, client: clientName() || 'SABnzbd' }))}<div class="ctl"><input class="input mono" bind:value={f.category} style="width:260px" placeholder={t('settings.client.no_category')} autocomplete="off" /></div></div>
          </div>
          <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px;flex-wrap:wrap;gap:8px">
            <span class="hint">{#if arrBusy === k}{t('setup.s4.connecting', { host: f.url })}{:else if r?.ok}{t('arrlink.connected', { app: name, version: r.version || '' })}{#if r.category === ''} · {t('arrlink.no_client_category', { app: name })}{/if}{:else if r}<span style="color:var(--danger)">{has('errors.' + r.error_code) ? t('errors.' + r.error_code, { app: name }) : r.error}</span>{/if}</span>
            <div class="row-flex"><button class="btn btn-sm" onclick={() => testArr(k)} disabled={!!arrBusy || !f.url.trim()}><Icon name="plug" size={14} />{t('setup.s4.test')}</button><button class="btn btn-sm btn-primary" onclick={() => saveArr(k)}>{t('common.save')}</button></div>
          </div></section>
        {/if}
      {/each}
    {:else if cur === 'images'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.images.title')}</h2></div>
        <div class="pad stack g8"><div class="spread"><span class="t">{S.image_cache_mb ? t('settings.images.used', { used: size(cacheUsed), max: size(S.image_cache_mb * 1048576) }) : t('settings.images.used_unlimited', { used: size(cacheUsed) })}</span><span class="hint tab">{sys ? t('settings.images.count', { count: sys.cached_images }) : ''}</span></div>
          {#if S.image_cache_mb}<div class="bar"><span style="width:{Math.min(100, (cacheUsed / (S.image_cache_mb * 1048576)) * 100)}%"></span></div>{/if}</div>
        <div class="sect">
          <div class="setrow">{@render row(t('settings.images.external'), t('settings.images.external_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.external_images} onchange={(e) => patch({ external_images: e.currentTarget.checked })} /><span class="tr"></span></label></div></div>
          <div class="setrow">{@render row(t('setup.s8.cache'), t('settings.images.max_d'))}<div class="ctl"><select class="input" style="width:200px" value={S.image_cache_mb} onchange={(e) => patch({ image_cache_mb: +(e.target as HTMLSelectElement).value })}>{#each [2048, 10240, 25600, 0] as v (v)}<option value={v}>{v ? size(v * 1048576) : t('settings.unlimited')}</option>{/each}</select></div></div>
        </div>
        <div class="spread pad" style="border-top:1px solid var(--border);padding:14px 20px"><span class="hint">{t('settings.images.note')}</span><button class="btn btn-sm" onclick={() => (ui.dialog = { kind: 'confirm', title: t('settings.images.clear_title'), text: t('settings.images.clear_text'), confirm: t('common.clear'), run: async () => { await post('/admin/cache/clear', { kind: '' }); sys = await get('/admin/system'); toast(t('settings.images.cleared')) } })}>{t('settings.images.clear')}</button></div></section>
    {:else if cur === 'security'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.security.sessions')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.security.duration'), t('settings.security.duration_d'))}<div class="ctl"><select class="input" style="width:200px" value={S.session_days} onchange={(e) => patch({ session_days: +(e.target as HTMLSelectElement).value })}>{#each [7, 30, 90] as v (v)}<option value={v}>{t('settings.security.days', { count: v })}</option>{/each}</select></div></div>
        <div class="setrow">{@render row(t('settings.security.attempts'), t('settings.security.attempts_d'))}<div class="ctl"><span class="pill pill-ok">{t('common.on')}</span></div></div>
        <div class="setrow">{@render row(t('settings.security.proxy'), t('settings.security.proxy_d'))}<div class="ctl"><input class="input mono" style="width:220px" bind:value={proxies} placeholder="172.18.0.0/16" onchange={() => patch({ trusted_proxies: proxies.split(',').map((x) => x.trim()).filter(Boolean) })} /></div></div>
        <div class="setrow">{@render row(t('setup.s8.public'), t('setup.s8.public_d'))}<div class="ctl"><input class="input" style="width:220px" value={S.public_url} onchange={(e) => patch({ public_url: (e.target as HTMLInputElement).value })} /></div></div>
      </div></section>
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.security.encryption')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('setup.s3.key'), sys ? (sys.key_source === 'docker-secret' ? t('settings.security.key_secret', { path: '/run/secrets/spotpp_master_key' }) : t('settings.security.key_file', { path: sys.key_path })) + ' · ' + t('settings.security.key_id', { id: sys.key_id }) : '')}<div class="ctl"><span class="pill {sys?.key_source === 'docker-secret' ? 'pill-ok' : 'pill-warn'}">{sys?.key_source === 'docker-secret' ? t('settings.security.active') : t('settings.security.in_volume')}</span></div></div>
        <div class="setrow">{@render row(t('settings.security.replace'), t('settings.security.replace_d'))}<div class="ctl"><a class="btn btn-sm" href="/help/security">{t('nav.help')}</a></div></div>
      </div></section>
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.security.active_sessions')}</h2></div><table class="tbl tstack"><tbody>
        {#each sessions || [] as s (s.id)}
          <tr><td><b style="color:var(--text)">{s.username}</b></td><td>{s.user_agent.slice(0, 80)} · {s.ip}</td><td class="hint">{s.current ? t('settings.security.this_session') : whenText(s.last_seen)}</td><td class="r">{#if !s.current}<button class="btn btn-sm" onclick={async () => { await del('/admin/sessions/' + s.id).catch((e) => toast(errText(e), { kind: 'bad' })); sessions = sessions!.filter((x) => x.id !== s.id) }}>{t('settings.security.sign_out')}</button>{/if}</td></tr>
        {/each}
      </tbody></table></section>
    {:else if cur === 'storage'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.storage.db')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.storage.type'), '')}<div class="ctl"><span>{sys ? t('settings.storage.type_v', { version: sys.sqlite_version, mode: sys.journal_mode }) : ''}</span></div></div>
        <div class="setrow">{@render row(t('settings.storage.size'), t('settings.storage.size_d'))}<div class="ctl"><span class="tab">{sys ? size(sys.db_bytes) : ''}</span></div></div>
        <div class="setrow">{@render row(t('settings.storage.free'), sys?.data_dir || '')}<div class="ctl"><span class="tab">{sys?.free_bytes ? size(sys.free_bytes) : '—'}</span></div></div>
        <div class="setrow">{@render row(t('settings.storage.integrity'), integrity ? (integrity.ok ? t('settings.storage.integrity_ok', { time: clock(integrity.at), ms: integrity.ms }) : t('settings.storage.integrity_bad', { error: integrity.error })) : t('settings.storage.integrity_d'))}<div class="ctl"><button class="btn btn-sm" onclick={checkIntegrity} disabled={checking}>{checking ? t('settings.storage.checking') : t('settings.storage.check_now')}</button></div></div>
      </div></section>
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.storage.backups')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.storage.auto'), t('settings.storage.auto_d', { count: S.backup_keep }))}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.backup_daily} onchange={(e) => patch({ backup_daily: (e.target as HTMLInputElement).checked })} /><span class="tr"></span></label></div></div>
        <div class="setrow">{@render row(t('settings.storage.keep'), '')}<div class="ctl"><input class="input tab" type="number" min="1" max="100" style="width:90px" value={S.backup_keep} onchange={(e) => patch({ backup_keep: +(e.target as HTMLInputElement).value })} /></div></div>
        <div class="setrow">{@render row(t('settings.storage.last'), sys?.backups?.length ? fullDate(sys.backups[0].at) + ' · ' + size(sys.backups[0].bytes) : t('settings.storage.none'))}<div class="ctl"><button class="btn btn-sm" onclick={backupNow} disabled={backingUp}>{backingUp ? t('settings.storage.making') : t('settings.storage.make_now')}</button></div></div>
        <div class="setrow">{@render row(t('settings.storage.restore'), t('settings.storage.restore_d'))}<div class="ctl"><a class="btn btn-sm" href="/help/backup">{t('nav.help')}</a></div></div>
      </div></section>
    {:else if cur === 'about'}
      <section class="card"><div class="chead"><h2 class="h3">{t('settings.about.title')}</h2></div><div class="sect">
        <div class="setrow">{@render row(t('settings.about.version'), app.updates ? t('updates.channel_d.' + app.updates.channel) : '')}<div class="ctl stack" style="align-items:flex-end;gap:2px"><span class="mono">{versionLabel(app.updates)}</span>{#if app.updates}<span class="hint">{t('updates.channel.' + app.updates.channel)}</span>{/if}</div></div>
        <div class="setrow">{@render row(t('updates.title'), updText())}<div class="ctl row-flex" style="gap:8px">{#if app.updates?.available && app.updates.url}<a class="btn btn-sm" href={app.updates.url} target="_blank" rel="noopener noreferrer"><Icon name="ext" size={14} />{t(app.updates.channel === 'dev' ? 'updates.changes' : 'updates.notes')}</a>{/if}<button class="btn btn-sm" onclick={checkNow} disabled={updChecking}>{updChecking ? t('updates.checking') : t('updates.check_now')}</button></div></div>
        <div class="setrow">{@render row(t('updates.auto'), t('updates.auto_d'))}<div class="ctl"><label class="switch"><input type="checkbox" checked={S.update_check} onchange={(e) => patch({ update_check: (e.target as HTMLInputElement).checked }).then(() => refreshUpdates())} /><span class="tr"></span></label></div></div>
        {#if app.updates?.available}<div class="callout" style="margin:0 20px 16px"><Icon name="info" size={18} /><span>{@html t('updates.how')}</span></div>{/if}
        <div class="setrow">{@render row(t('settings.about.schema'), '')}<div class="ctl"><span class="mono">{sys?.schema_version ?? ''}</span></div></div>
        <div class="setrow">{@render row(t('settings.about.license'), t('settings.about.license_d'))}<div class="ctl"><a class="link" href="https://github.com/Rudyh0/spot-plus-plus" target="_blank" rel="noopener noreferrer">GitHub</a></div></div>
      </div></section>
    {/if}
  </div>
</div>
