<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Logo from '../components/Logo.svelte'
  import { get, post, put } from '../lib/api'
  import { errText, i18n, t, th, has } from '../lib/i18n.svelte'
  import { afterLogin, app, setSession } from '../lib/state.svelte'
  import { navigate } from '../lib/router.svelte'
  import { size } from '../lib/format'
  import type { User } from '../lib/types'

  let { step }: { step: number } = $props()
  // Step order. 'arr' (Radarr & Sonarr) comes after the download client;
  // the other steps keep their own text keys.
  const ORDER = ['1', '2', '3', '4', '5', '6', '7', 'arr', '8', '9']
  const STEPS = ORDER.length
  const st = $derived(Math.min(Math.max(1, step || 1), STEPS))
  const K = $derived(ORDER[st - 1])
  const loggedIn = $derived(!!app.user?.admin)

  // Form state, filled from the stored settings once the admin exists.
  const W = $state({
    token: '', user: '', display: '', pw: '', pw2: '',
    host: '', port: 563, tls: true, nuser: '', npw: '', npwSet: false,
    postSep: false, phost: '', pport: 563, ptls: true, puser: '', ppw: '', ppwSet: false,
    init: 20, maint: 4, range: 12, backfill: true, comments: true, reports: true, adult: true,
    client: 'none', curl: '', cuser: '', csecret: '', csecretSet: false, cats: {} as Record<string, string>,
    every: 15, publicUrl: '', cacheMB: 10240, retention: 0,
  })

  // Radarr and Sonarr (step 'arr').
  type ArrTest = { ok: boolean; version?: string; profiles?: { id: number; name: string }[]; root_folders?: string[]; category?: string; error_code?: string; error?: string }
  const ARRS = ['radarr', 'sonarr'] as const
  const arrName = (k: string) => (k === 'radarr' ? 'Radarr' : 'Sonarr')
  const A = $state({
    radarr: { url: '', key: '', keySet: false, profile: 0, root: '', category: '', monitor: 'movie', enabled: false },
    sonarr: { url: '', key: '', keySet: false, profile: 0, root: '', category: '', monitor: 'future', enabled: false },
  })
  const arrTest = $state<Record<string, ArrTest | null>>({ radarr: null, sonarr: null })
  let arrBusy = $state('')
  async function testArr(k: 'radarr' | 'sonarr') {
    arrBusy = k
    arrTest[k] = null
    const f = A[k]
    try {
      const r = await post<ArrTest>('/admin/test/arr', { app: k, url: f.url.trim(), api_key: f.key.trim() || (f.keySet ? undefined : '') })
      arrTest[k] = r
      if (r.ok) {
        if (!r.profiles?.some((p) => p.id === f.profile)) f.profile = r.profiles?.[0]?.id || 0
        if (!f.root || !r.root_folders?.includes(f.root)) f.root = r.root_folders?.[0] || ''
        if (!f.category && r.category) f.category = r.category
      }
    } catch (e) {
      arrTest[k] = { ok: false, error: errText(e) }
    } finally {
      arrBusy = ''
    }
  }
  const arrUsed = $derived(ARRS.some((k) => A[k].url.trim()))
  function skipArr() {
    for (const k of ARRS) {
      A[k].url = ''
      arrTest[k] = null
    }
    void next()
  }
  let loaded = $state(false)
  let err = $state('')
  let busy = $state(false)
  let maxStep = $state(1)
  $effect(() => {
    if (st > maxStep) maxStep = st
  })

  async function load() {
    const r = await get<{ settings: any; secrets: Record<string, boolean> }>('/admin/settings')
    const s = r.settings
    Object.assign(W, {
      host: s.nntp.host, port: s.nntp.port || 563, tls: s.nntp.tls, nuser: s.nntp.username, npwSet: r.secrets['nntp.password'],
      postSep: s.post_separate, phost: s.post.host, pport: s.post.port || 563, ptls: s.post.tls, puser: s.post.username, ppwSet: r.secrets['post.password'],
      init: s.conn_initial, maint: s.conn_maint, range: s.range_months, backfill: s.backfill, comments: s.fetch_comments, reports: s.fetch_reports, adult: s.import_adult,
      client: s.client.type || 'none', curl: s.client.url, cuser: s.client.username, csecretSet: r.secrets['client.apikey'] || r.secrets['client.password'], cats: s.client.categories || {},
      every: s.retrieve_every, publicUrl: s.public_url, cacheMB: s.image_cache_mb, retention: s.retention_days,
    })
    for (const k of ARRS) {
      const a = s[k] || {}
      Object.assign(A[k], { url: a.url || '', keySet: !!r.secrets[k + '.apikey'], profile: a.quality_profile || 0, root: a.root_folder || '', category: a.category || '', monitor: a.monitor || A[k].monitor, enabled: !!a.enabled })
    }
    if (!W.publicUrl) W.publicUrl = location.origin
    loaded = true
  }
  $effect(() => {
    if (loggedIn && !loaded) void load().catch((e) => (err = errText(e)))
  })

  // Storage checks (step 3).
  let sys = $state<any>(null)
  $effect(() => {
    if (K === '3' && loggedIn && !sys) get('/admin/system').then((r) => (sys = r)).catch((e) => (err = errText(e)))
  })

  // Server test (step 4).
  let srvTest = $state<any>(null)
  let srvTesting = $state(false)
  async function testServer() {
    srvTesting = true
    srvTest = null
    try {
      srvTest = await post('/admin/test/server', { server: { host: W.host, port: +W.port, tls: W.tls, username: W.nuser }, password: W.npw || (W.npwSet ? undefined : '') })
    } catch (e) {
      srvTest = { ok: false, error_code: 'connect', error: errText(e) }
    } finally {
      srvTesting = false
    }
  }
  const spotsGroup = $derived(srvTest?.groups?.find((g: any) => g.role === 'spots'))

  // Client test (step 7).
  let clTest = $state<any>(null)
  let clTesting = $state(false)
  async function testClient() {
    clTesting = true
    clTest = null
    try {
      clTest = await post('/admin/test/client', { type: W.client, url: W.curl, username: W.cuser, secret: W.csecret || (W.csecretSet ? undefined : '') })
      if (clTest.ok) {
        // Use the client's own categories where the names match.
        const found: string[] = clTest.categories
        for (const [k, v] of Object.entries(W.cats)) if (v && !found.includes(v)) W.cats[k] = ''
      }
    } catch (e) {
      clTest = { ok: false, error: errText(e) }
    } finally {
      clTesting = false
    }
  }

  function pwScore(p: string) {
    let s = 0
    if (p.length >= 12) s++
    if (p.length >= 16) s++
    if (/[A-Z]/.test(p) && /[a-z]/.test(p)) s++
    if (/\d|[^A-Za-z]/.test(p)) s++
    return Math.min(4, s)
  }
  const pwHint = $derived(!W.pw ? t('setup.admin.pw_hint') : W.pw.length < 12 ? t('setup.admin.pw_short', { count: 12 - W.pw.length }) : t('setup.admin.strength.' + pwScore(W.pw)))

  function go(n: number) {
    err = ''
    navigate('/setup/' + n)
  }

  async function next() {
    err = ''
    busy = true
    try {
      switch (K) {
        case '2': {
          if (loggedIn) break
          if (W.pw.length < 12) throw { message: t('errors.weak_password', { min: 12 }) }
          if (W.pw !== W.pw2) throw { message: t('setup.admin.mismatch') }
          const r = await post<{ user: User; csrf: string }>('/setup/admin', { token: W.token.trim(), username: W.user.trim(), display_name: W.display.trim() || W.user.trim(), password: W.pw, language: i18n.lang })
          setSession(r.user, r.csrf)
          if (app.boot) app.boot.has_users = true
          await afterLogin()
          await load()
          W.pw = W.pw2 = ''
          break
        }
        case '4': {
          if (!srvTest?.ok) throw { message: t('setup.server.test_first') }
          const saved = await put<{ secrets?: Record<string, boolean> }>('/admin/settings', { nntp: { host: W.host.trim(), port: +W.port, tls: W.tls, username: W.nuser.trim() }, post_separate: W.postSep, post: { host: W.phost.trim(), port: +W.pport || 563, tls: W.ptls, username: W.puser.trim() } })
          if (W.npw) await put('/admin/secrets', { name: 'nntp.password', value: W.npw })
          if (W.postSep && W.ppw) await put('/admin/secrets', { name: 'post.password', value: W.ppw })
          // A new address removes the stored password (see the API).
          W.npwSet = !!W.npw || !!saved.secrets?.['nntp.password']
          break
        }
        case '5':
          await put('/admin/settings', { conn_initial: +W.init, conn_maint: +W.maint })
          break
        case '6':
          await put('/admin/settings', { range_months: +W.range, backfill: W.backfill, fetch_comments: W.comments, fetch_reports: W.reports, import_adult: W.adult })
          break
        case '7': {
          await put('/admin/settings', { client_type: W.client, client_url: W.client === 'none' ? '' : W.curl.trim(), client_username: W.cuser.trim(), client_categories: W.cats })
          if (W.client !== 'none' && W.csecret) await put('/admin/secrets', { name: W.client === 'sabnzbd' ? 'client.apikey' : 'client.password', value: W.csecret })
          break
        }
        case 'arr': {
          // Link every app whose address is filled in; it must have passed the test.
          for (const k of ARRS) {
            const f = A[k]
            if (!f.url.trim()) {
              if (f.enabled) await put('/admin/settings', { [k]: { enabled: false, url: '', quality_profile: f.profile, root_folder: f.root, category: f.category, monitor: f.monitor } })
              f.enabled = false
              continue
            }
            if (!arrTest[k]?.ok) throw { message: t('setup.sarr.test_first', { app: arrName(k) }) }
            // Address first: a new address removes the key stored for the old one.
            await put('/admin/settings', { [k]: { enabled: true, url: f.url.trim(), quality_profile: f.profile, root_folder: f.root, category: f.category.trim(), monitor: f.monitor } })
            if (f.key.trim()) await put('/admin/secrets', { name: k + '.apikey', value: f.key.trim() })
            f.enabled = true
            f.keySet = f.keySet || !!f.key.trim()
          }
          break
        }
        case '8':
          await put('/admin/settings', { retrieve_every: +W.every, public_url: W.publicUrl.trim(), image_cache_mb: +W.cacheMB, retention_days: +W.retention, language: i18n.lang })
          break
        case '9': {
          await post('/retrieve/initial', { restart: false })
          if (app.boot) app.boot.setup_stage = 'retrieving'
          navigate('/first-retrieve')
          return
        }
      }
      go(st + 1)
    } catch (e) {
      err = (e as { message?: string }).message && !(e as { code?: string }).code ? (e as { message: string }).message : errText(e)
    } finally {
      busy = false
    }
  }

  const steps = $derived(ORDER.map((k) => t('setup.steps.' + k)))
  const typeKeys = ['0z0', '0z1', '0z2', '0z3', '0z4', '1z0', '1z1', '1z2', '1z3', '2', '3']
  const ranges = [3, 6, 12, 24, 0]
  const srvErr = (code: string) => (has('setup.server.errors.' + code) ? t('setup.server.errors.' + code) : t('setup.server.errors.connect'))
</script>

<div class="wiz">
  <aside class="wrail">
    <div class="row-flex" style="gap:10px"><Logo size={34} /><span style="font-size:19px;font-weight:600">Spot<b style="color:var(--accent);font-weight:600">++</b></span></div>
    <div class="stack g8">
      <p class="slabel" style="padding:0 10px">{t('setup.title')}</p>
      <nav class="steps" aria-label={t('setup.steps_label')}>
        {#each steps as label, i (i)}
          {@const n = i + 1}
          <button class={n === st ? 'cur' : n < maxStep || n < st ? 'done' : ''} disabled={n > maxStep || (n > 2 && !loggedIn)} onclick={() => go(n)} aria-current={n === st ? 'step' : undefined}>
            <span class="n">{#if n < st || (n < maxStep && n !== st)}<Icon name="check" size={13} sw={2.4} />{:else}{n}{/if}</span>{label}
          </button>
        {/each}
      </nav>
    </div>
    <p class="hint" style="margin-top:auto;padding:0 10px">{t('setup.rail_hint')}</p>
  </aside>
  <main class="wmain"><div class="wstep">
    <div class="wmob"><div class="spread"><span class="row-flex" style="gap:8px"><Logo size={26} /><b style="font-weight:600">Spot<span style="color:var(--accent)">++</span></b></span><span class="hint">{steps[st - 1]}</span></div><div class="bar" style="height:4px"><span style="width:{(st / STEPS) * 100}%"></span></div></div>
    <div class="stack g8"><p class="eyebrow">{t('setup.step_of', { n: st, total: STEPS })}</p><h1>{t('setup.s' + K + '.title')}</h1><p class="body">{t('setup.s' + K + '.text')}</p></div>

    {#if K === '1'}
      <div class="field"><span class="flabel">{t('setup.s1.language')}</span><div class="seg" role="group">
        <button aria-pressed={i18n.lang === 'nl'} onclick={() => (i18n.lang = 'nl')}>Nederlands</button>
        <button aria-pressed={i18n.lang === 'en'} onclick={() => (i18n.lang = 'en')}>English</button>
      </div></div>
      <div class="card"><div class="chead"><p class="h3">{t('setup.s1.need')}</p></div><div class="checklist" style="padding:0 16px">
        {#each [['server', 'usenet'], ['db', 'storage'], ['download', 'client']] as [icon, k] (k)}
          <div><span class="muted"><Icon name={icon} size={20} /></span><div><p class="t">{t('setup.s1.' + k + '_t')}</p><p class="d">{t('setup.s1.' + k + '_d')}</p></div><span></span></div>
        {/each}
      </div></div>
    {:else if K === '2'}
      {#if loggedIn}
        <div class="callout acc"><Icon name="check" size={18} sw={2.2} /><span>{t('setup.s2.done', { name: app.user?.username || '' })}</span></div>
      {:else}
        <div class="stack g16">
          <div class="field"><label for="wt">{t('setup.s2.token')}</label><input class="input mono" id="wt" bind:value={W.token} autocomplete="off" placeholder="XXXX-XXXX-XXXX-XXXX" style="height:44px" /><span class="hint">{@html t('setup.s2.token_hint')}</span></div>
          <div class="grid2"><div class="field"><label for="wu">{t('setup.s2.username')}</label><input class="input" id="wu" bind:value={W.user} autocomplete="username" style="height:44px" /></div>
            <div class="field"><label for="wd">{t('setup.s2.display')}</label><input class="input" id="wd" bind:value={W.display} style="height:44px" /></div></div>
          <div class="field"><label for="wp">{t('login.password')}</label><input class="input" id="wp" type="password" bind:value={W.pw} autocomplete="new-password" style="height:44px" />
            <div class="bar" style="height:4px;margin-top:4px"><span style="width:{pwScore(W.pw) * 25}%;background:{['var(--danger)', 'var(--danger)', 'var(--warning)', 'var(--success)', 'var(--success)'][pwScore(W.pw)]}"></span></div><span class="hint">{pwHint}</span></div>
          <div class="field"><label for="wp2">{t('password.repeat')}</label><input class="input" id="wp2" type="password" bind:value={W.pw2} autocomplete="new-password" style="height:44px" /></div>
        </div>
      {/if}
    {:else if K === '3'}
      {#if !sys}<div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('setup.s3.checking')}</span></div>
      {:else}
        <div class="card"><div class="checklist" style="padding:0 16px">
          {#each [
            [sys.writable, t('setup.s3.volume', { dir: sys.data_dir }), sys.writable ? (sys.free_bytes ? t('setup.s3.free', { free: size(sys.free_bytes) }) : t('setup.s3.writable')) : t('setup.s3.not_writable')],
            [true, t('setup.s3.database'), t('setup.s3.database_d', { version: sys.sqlite_version, mode: sys.journal_mode, path: sys.db_path })],
            [sys.key_source === 'docker-secret', t('setup.s3.key'), sys.key_source === 'docker-secret' ? t('setup.s3.key_secret', { id: sys.key_id }) : t('setup.s3.key_generated', { path: sys.key_path })],
            [true, t('setup.s3.schema'), t('setup.s3.schema_d', { version: sys.schema_version })],
            [sys.fts, t('setup.s3.index'), sys.fts ? t('setup.s3.index_d') : t('setup.s3.index_missing')],
          ] as [okv, title, detail], i (i)}
            <div><span class={okv ? 'ok-ic' : 'bad-ic'}><Icon name={okv ? 'check' : 'alert'} size={20} sw={2.2} /></span><div><p class="t">{title}</p><p class="d">{detail}</p></div><span class="pill {okv ? 'pill-ok' : 'pill-warn'}">{okv ? t('setup.s3.ok') : t('setup.s3.attention')}</span></div>
          {/each}
        </div></div>
        <details class="card"><summary class="chead" style="cursor:pointer;list-style:none;border-bottom:0"><span class="h3">{t('setup.s3.key_how')}</span><Icon name="chevD" size={16} /></summary>
          <div class="pad stack g12" style="padding-top:0"><p class="sub">{t('setup.s3.key_how_text')}</p>
            <div class="code">{`services:
  spotpp:
    image: ghcr.io/rudyh0/spot-plus-plus:latest
    ports: [ "8384:8384" ]
    volumes: [ "./data:/data" ]
    secrets: [ spotpp_master_key ]
secrets:
  spotpp_master_key:
    file: ./spotpp_master_key   # openssl rand -base64 32`}</div>
            <p class="hint">{t('setup.s3.key_how_hint')}</p></div></details>
      {/if}
    {:else if K === '4'}
      <div class="stack g16">
        <div class="grid2" style="grid-template-columns:minmax(0,1fr) 120px"><div class="field"><label for="nh">{t('setup.s4.host')}</label><input class="input" id="nh" bind:value={W.host} placeholder="news.provider.nl" autocomplete="off" /></div>
          <div class="field"><label for="np">{t('setup.s4.port')}</label><input class="input" id="np" type="number" bind:value={W.port} /></div></div>
        <label class="switch"><input type="checkbox" bind:checked={W.tls} onchange={() => { W.port = W.tls ? 563 : 119; srvTest = null }} /><span class="tr"></span>{t('setup.s4.tls')}</label>
        <div class="grid2"><div class="field"><label for="nu">{t('login.username')}</label><input class="input" id="nu" bind:value={W.nuser} autocomplete="off" /></div>
          <div class="field"><label for="npw">{t('login.password')}</label><input class="input" id="npw" type="password" bind:value={W.npw} autocomplete="off" placeholder={W.npwSet ? t('common.stored') : ''} /></div></div>
        <div class="row-flex"><button class="btn" onclick={testServer} disabled={srvTesting || !W.host}><Icon name="plug" size={16} />{t('setup.s4.test')}</button></div>
        {#if srvTesting}<div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('setup.s4.connecting', { host: W.host })}</span></div>
        {:else if srvTest && !srvTest.ok}<div class="callout bad" role="alert"><Icon name="alert" size={18} /><span><b>{srvErr(srvTest.error_code)}</b><br /><span class="mono" style="font-size:12.5px">{srvTest.error}</span></span></div>
        {:else if srvTest?.ok}
          <div class="card"><div class="checklist" style="padding:0 16px">
            <div><span class="ok-ic"><Icon name="check" size={20} sw={2.2} /></span><div><p class="t">{t('setup.s4.connected', { host: W.host })}</p><p class="d">{srvTest.tls ? srvTest.tls + ' · ' : ''}{W.nuser ? t('setup.s4.logged_in', { user: W.nuser }) : t('setup.s4.no_login')}</p></div><span></span></div>
            {#each srvTest.groups as g (g.name)}
              <div><span class={g.ok ? 'ok-ic' : 'bad-ic'}><Icon name={g.ok ? 'check' : 'alert'} size={20} sw={2.2} /></span><div><p class="t">{g.name} ({t('setup.s4.role.' + g.role)})</p><p class="d">{g.ok ? (g.high >= g.low && g.high > 0 ? t('setup.s4.range', { low: g.low, high: g.high }) : t('setup.s4.empty')) : g.error}</p></div><span></span></div>
            {/each}
            <div><span class={srvTest.posting ? 'ok-ic' : 'muted'}><Icon name={srvTest.posting ? 'check' : 'info'} size={20} sw={2.2} /></span><div><p class="t">{t('setup.s4.posting')}</p><p class="d">{srvTest.posting ? t('setup.s4.posting_yes') : t('setup.s4.posting_no')}</p></div><span></span></div>
          </div></div>
        {/if}
        <label class="switch" style="align-items:flex-start"><input type="checkbox" bind:checked={W.postSep} /><span class="tr" style="margin-top:2px"></span><span>{t('setup.s4.post_sep')}<span class="hint" style="display:block">{t('setup.s4.post_sep_hint')}</span></span></label>
        {#if W.postSep}
          <div class="card pad stack g12">
            <div class="grid2" style="grid-template-columns:minmax(0,1fr) 120px"><div class="field"><label for="ph">{t('setup.s4.post_host')}</label><input class="input" id="ph" bind:value={W.phost} placeholder="post.provider.nl" /></div><div class="field"><label for="pp">{t('setup.s4.port')}</label><input class="input" id="pp" type="number" bind:value={W.pport} /></div></div>
            <label class="switch"><input type="checkbox" bind:checked={W.ptls} /><span class="tr"></span>{t('setup.s4.tls')}</label>
            <div class="grid2"><div class="field"><label for="pu">{t('login.username')}</label><input class="input" id="pu" bind:value={W.puser} autocomplete="off" /></div><div class="field"><label for="ppw">{t('login.password')}</label><input class="input" id="ppw" type="password" bind:value={W.ppw} autocomplete="off" placeholder={W.ppwSet ? t('common.stored') : ''} /></div></div>
          </div>
        {/if}
      </div>
    {:else if K === '5'}
      <div class="grid2">
        {#each [['init', 'initial', 'accent'], ['maint', 'maint', '']] as [k, name, pill] (k)}
          <div class="card pad stack g12"><div class="spread"><p class="h3">{t('setup.s5.' + name)}</p><span class="pill {pill ? 'pill-accent' : ''}">{t('setup.s5.' + name + '_pill')}</span></div><p class="hint">{t('setup.s5.' + name + '_hint')}</p>
            <div class="stepper" role="group" aria-label={t('setup.s5.' + name)}>
              <button class="icon-btn" onclick={() => ((W as any)[k] = Math.max(1, (W as any)[k] - 1))} aria-label={t('common.less')}><Icon name="chevL" size={18} /></button>
              <input class="input tab" type="number" min="1" max="100" bind:value={(W as any)[k]} aria-label={t('setup.s5.' + name)} />
              <button class="icon-btn" onclick={() => ((W as any)[k] = Math.min(100, (W as any)[k] + 1))} aria-label={t('common.more')}><Icon name="chevR" size={18} /></button>
            </div></div>
        {/each}
      </div>
      <div class="callout"><Icon name="info" size={18} /><span style="font-size:13.5px">{t('setup.s5.note')}</span></div>
    {:else if K === '6'}
      <div class="field"><span class="flabel">{t('setup.s6.start')}</span>
        <div class="g5">{#each ranges as r (r)}<button class="optcard" aria-pressed={W.range === r} onclick={() => (W.range = r)}><span class="t">{t('setup.s6.range.' + r)}</span><span class="d">{r ? t('setup.s6.from', { date: new Date(Date.now() - r * 30.44 * 864e5).toLocaleDateString(i18n.lang === 'en' ? 'en-GB' : 'nl-NL', { month: 'short', year: 'numeric' }) }) : t('setup.s6.retention')}</span></button>{/each}</div>
        <span class="hint">{t('setup.s6.counts_hint')}</span></div>
      <label class="switch"><input type="checkbox" bind:checked={W.backfill} /><span class="tr"></span><span>{t('setup.s6.backfill')} <span class="hint" style="display:block">{t('setup.s6.backfill_hint')}</span></span></label>
      <div class="card"><div class="chead"><p class="h3">{t('setup.s6.content')}</p></div><div class="stack g12 pad">
        <label class="switch" style="align-items:flex-start"><input type="checkbox" checked disabled /><span class="tr" style="margin-top:2px"></span><span>{t('setup.s6.full')}<span class="hint" style="display:block">{t('setup.s6.full_hint')}</span></span></label>
        <label class="switch" style="align-items:flex-start"><input type="checkbox" bind:checked={W.comments} /><span class="tr" style="margin-top:2px"></span><span>{t('setup.s6.comments')}<span class="hint" style="display:block">{t('setup.s6.comments_hint')}</span></span></label>
        <label class="switch" style="align-items:flex-start"><input type="checkbox" bind:checked={W.reports} /><span class="tr" style="margin-top:2px"></span><span>{t('setup.s6.reports')}<span class="hint" style="display:block">{t('setup.s6.reports_hint')}</span></span></label>
        <label class="switch" style="align-items:flex-start"><input type="checkbox" bind:checked={W.adult} /><span class="tr" style="margin-top:2px"></span><span>{t('setup.s6.adult')}<span class="hint" style="display:block">{t('setup.s6.adult_hint')}</span></span></label>
      </div></div>
      <p class="hint">{t('setup.s6.images_hint')}</p>
    {:else if K === '7'}
      <div class="grid3">
        {#each [['sabnzbd', 'SABnzbd'], ['nzbget', 'NZBGet'], ['none', t('setup.s7.later')]] as [k, l] (k)}
          <button class="optcard" aria-pressed={W.client === k} onclick={() => { W.client = k; clTest = null; if (!W.curl && k !== 'none') W.curl = k === 'sabnzbd' ? 'http://sabnzbd:8080' : 'http://nzbget:6789' }}><span class="t">{l}</span><span class="d">{t('setup.s7.' + k + '_d')}</span></button>
        {/each}
      </div>
      {#if W.client === 'none'}
        <div class="callout"><Icon name="info" size={18} /><span>{t('setup.s7.none_note')}</span></div>
      {:else}
        <div class="stack g16">
          <div class="field"><label for="du">{t('setup.s7.url')}</label><input class="input" id="du" bind:value={W.curl} /><span class="hint">{t('setup.s7.url_hint')}</span></div>
          {#if W.client === 'nzbget'}<div class="field"><label for="dun">{t('login.username')}</label><input class="input" id="dun" bind:value={W.cuser} autocomplete="off" /></div>{/if}
          <div class="field"><label for="dk">{W.client === 'sabnzbd' ? t('setup.s7.apikey') : t('login.password')}</label><input class="input mono" id="dk" type="password" bind:value={W.csecret} autocomplete="off" placeholder={W.csecretSet ? t('common.stored') : W.client === 'sabnzbd' ? t('setup.s7.apikey_where') : ''} /></div>
          <div class="row-flex"><button class="btn" onclick={testClient} disabled={clTesting || !W.curl}><Icon name="plug" size={16} />{t('setup.s4.test')}</button></div>
          {#if clTesting}<div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('setup.s4.connecting', { host: W.curl })}</span></div>
          {:else if clTest && !clTest.ok}<div class="callout bad"><Icon name="alert" size={18} /><span>{has('errors.' + clTest.error_code) ? t('errors.' + clTest.error_code) : ''} <span class="mono" style="font-size:12.5px">{clTest.error}</span></span></div>
          {:else if clTest?.ok}
            <div class="callout acc"><Icon name="check" size={18} sw={2.2} /><span>{t('setup.s7.connected', { client: W.client === 'sabnzbd' ? 'SABnzbd' : 'NZBGet', version: clTest.version })} {clTest.categories.length ? t('setup.s7.found', { cats: clTest.categories.join(', ') }) : t('setup.s7.no_cats')}</span></div>
            <section class="card"><div class="chead"><h2 class="h3">{t('settings.client.mapping')}</h2></div><table class="tbl"><tbody>
              {#each typeKeys as k (k)}
                <tr><td>{t('typekeys.' + k)}</td><td style="width:220px"><select class="input" style="height:34px" bind:value={W.cats[k]}><option value="">{t('settings.client.no_category')}</option>{#each clTest.categories as c (c)}<option value={c}>{c}</option>{/each}</select></td></tr>
              {/each}
            </tbody></table></section>
          {/if}
        </div>
      {/if}
    {:else if K === 'arr'}
      {#if W.client === 'none'}
        <div class="callout"><Icon name="info" size={18} /><span>{t('setup.sarr.no_client')}</span></div>
      {:else}
        {#each ARRS as k (k)}
          {@const f = A[k]}
          {@const r = arrTest[k]}
          <section class="card"><div class="chead"><h2 class="h3">{arrName(k)}</h2><span class="hint">{t(k === 'radarr' ? 'arrlink.radarr_d' : 'arrlink.sonarr_d')}</span></div>
            <div class="pad stack g16">
              <div class="grid2"><div class="field"><label for="au-{k}">{t('arrlink.url')}</label><input class="input mono" id="au-{k}" bind:value={f.url} oninput={() => (arrTest[k] = null)} placeholder={k === 'radarr' ? 'http://radarr:7878' : 'http://sonarr:8989'} autocomplete="off" /></div>
                <div class="field"><label for="ak-{k}">{t('setup.s7.apikey')}</label><input class="input mono" id="ak-{k}" type="password" bind:value={f.key} oninput={() => (arrTest[k] = null)} autocomplete="off" placeholder={f.keySet ? t('common.stored') : t('setup.sarr.key_where')} /></div></div>
              <div class="row-flex"><button class="btn" onclick={() => testArr(k)} disabled={!!arrBusy || !f.url.trim()}><Icon name="plug" size={16} />{t('setup.s4.test')}</button></div>
              {#if arrBusy === k}<div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('setup.s4.connecting', { host: f.url })}</span></div>
              {:else if r && !r.ok}<div class="callout bad" role="alert"><Icon name="alert" size={18} /><span>{has('errors.' + r.error_code) ? t('errors.' + r.error_code, { app: arrName(k) }) : ''} <span class="mono" style="font-size:12.5px">{r.error}</span></span></div>
              {:else if r?.ok}
                <div class="callout acc"><Icon name="check" size={18} sw={2.2} /><span>{t('arrlink.connected', { app: arrName(k), version: r.version || '' })}{r.category ? '' : ' · ' + t('arrlink.no_client_category', { app: arrName(k) })}</span></div>
                <div class="grid2">
                  <div class="field"><label for="ap-{k}">{t('arrlink.profile')}</label><select class="input" id="ap-{k}" bind:value={f.profile}>{#each r.profiles || [] as p (p.id)}<option value={p.id}>{p.name}</option>{/each}</select></div>
                  <div class="field"><label for="ar-{k}">{t('arrlink.root')}</label><select class="input mono" id="ar-{k}" bind:value={f.root}>{#each r.root_folders || [] as p (p)}<option value={p}>{p}</option>{/each}</select></div>
                  <div class="field"><label for="am-{k}">{t('arrlink.monitor')}</label><select class="input" id="am-{k}" bind:value={f.monitor}>{#each k === 'radarr' ? ['movie', 'none'] : ['future', 'all', 'none'] as m (m)}<option value={m}>{t('arrlink.monitors.' + m)}</option>{/each}</select></div>
                  <div class="field"><label for="ac-{k}">{t('arrlink.category')}</label><input class="input mono" id="ac-{k}" bind:value={f.category} placeholder={t('settings.client.no_category')} autocomplete="off" /></div>
                </div>
              {/if}
            </div></section>
        {/each}
        <div class="callout"><Icon name="info" size={18} /><span style="font-size:13.5px">{t('setup.sarr.note')}</span></div>
      {/if}
    {:else if K === '8'}
      <div class="card"><div class="sect">
        <div class="setrow"><div><p class="t">{t('setup.s8.timezone')}</p><p class="d">{t('setup.s8.timezone_d')}</p></div><div class="ctl"><span class="mono">{Intl.DateTimeFormat().resolvedOptions().timeZone}</span></div></div>
        <div class="setrow"><div><p class="t">{t('setup.s8.every')}</p><p class="d">{t('setup.s8.every_d')}</p></div><div class="ctl"><select class="input" style="width:220px" bind:value={W.every}>{#each [5, 15, 30, 60, 0] as v (v)}<option value={v}>{t('settings.every.' + v)}</option>{/each}</select></div></div>
        <div class="setrow"><div><p class="t">{t('setup.s8.public')}</p><p class="d">{t('setup.s8.public_d')}</p></div><div class="ctl"><input class="input" style="width:220px" bind:value={W.publicUrl} /></div></div>
        <div class="setrow"><div><p class="t">{t('setup.s8.cache')}</p><p class="d">{t('setup.s8.cache_d')}</p></div><div class="ctl"><select class="input" style="width:220px" bind:value={W.cacheMB}>{#each [2048, 10240, 25600, 0] as v (v)}<option value={v}>{v ? size(v * 1048576) : t('settings.unlimited')}</option>{/each}</select></div></div>
        <div class="setrow"><div><p class="t">{t('setup.s8.retention')}</p><p class="d">{t('setup.s8.retention_d')}</p></div><div class="ctl"><select class="input" style="width:220px" bind:value={W.retention}>{#each [0, 730, 365, 180] as v (v)}<option value={v}>{t('settings.retention.' + v)}</option>{/each}</select></div></div>
      </div></div>
    {:else if K === '9'}
      <div class="card"><dl class="kv" style="padding:4px 20px">
        <dt>{t('setup.s9.admin')}</dt><dd>{app.user?.username}</dd>
        <dt>{t('setup.s9.storage')}</dt><dd>{t('setup.s9.storage_v')}</dd>
        <dt>{t('setup.s9.server')}</dt><dd>{W.host}:{W.port} · {W.tls ? 'TLS' : t('setup.s9.no_tls')}{W.postSep ? ' · ' + t('setup.s9.post', { host: W.phost }) : ''}</dd>
        <dt>{t('setup.s9.conns')}</dt><dd>{@html th('setup.s9.conns_v', { init: W.init, maint: W.maint })}</dd>
        <dt>{t('setup.s9.period')}</dt><dd>{t('setup.s6.range.' + W.range)}{W.backfill ? t('setup.s9.then_backfill') : ''}</dd>
        <dt>{t('setup.s9.content')}</dt><dd>{[t('setup.s9.full'), W.comments && t('setup.s9.comments'), W.reports && t('setup.s9.reports'), W.adult && t('setup.s9.adult')].filter(Boolean).join(', ')}</dd>
        <dt>{t('setup.s9.client')}</dt><dd>{W.client === 'none' ? t('setup.s9.no_client') : (W.client === 'sabnzbd' ? 'SABnzbd' : 'NZBGet') + ' · ' + W.curl}</dd>
        <dt>{t('setup.s9.arr')}</dt><dd>{ARRS.filter((k) => A[k].enabled).map(arrName).join(', ') || t('setup.s9.no_arr')}</dd>
        <dt>{t('setup.s8.every')}</dt><dd>{t('settings.every.' + W.every)}</dd>
      </dl></div>
    {/if}

    {#if err}<div class="callout bad" role="alert"><Icon name="alert" size={18} /><span>{err}</span></div>{/if}
    <div class="wfoot">
      {#if st > 1}<button class="btn btn-ghost" onclick={() => go(st - 1)} disabled={K === '3' && !loggedIn}><Icon name="chevL" size={16} />{t('common.previous')}</button>{:else}<span></span>{/if}
      <div class="row-flex">
        {#if K === '7' && W.client !== 'none'}<button class="btn btn-ghost" onclick={() => { W.client = 'none'; void next() }}>{t('common.skip')}</button>{/if}
        {#if K === 'arr' && W.client !== 'none' && arrUsed}<button class="btn btn-ghost" onclick={skipArr}>{t('common.skip')}</button>{/if}
        <button class="btn btn-primary btn-lg" onclick={next} disabled={busy || (st > 2 && !loggedIn) || (K === '3' && !sys)}>
          {#if K === '9'}<Icon name="play" size={16} />{t('setup.s9.start')}{:else}{K === '1' ? t('setup.begin') : (K === '7' && W.client === 'none') || (K === 'arr' && !arrUsed) ? t('common.skip') : t('common.next')}<Icon name="chevR" size={16} />{/if}
        </button>
      </div>
    </div>
    {#if K === '4' && spotsGroup?.ok}<p class="hint">{t('setup.s4.articles', { count: spotsGroup.high - spotsGroup.low + 1, group: spotsGroup.name })}</p>{/if}
  </div></main>
</div>
