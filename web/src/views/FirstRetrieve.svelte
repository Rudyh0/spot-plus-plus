<script lang="ts">
  // Progress of the first retrieve: real counters from the server, kept
  // after a refresh (snapshot first, then live updates).
  import Icon from '../components/Icon.svelte'
  import Logo from '../components/Logo.svelte'
  import { get, post } from '../lib/api'
  import { errText, has, num, t } from '../lib/i18n.svelte'
  import { app, loadBoot, refreshRetrieve, toast } from '../lib/state.svelte'
  import { navigate } from '../lib/router.svelte'
  import { clock, dateOnly, size } from '../lib/format'
  import type { Progress } from '../lib/types'

  const p = $derived(app.retrieveAdmin.initial as Progress | null)
  let sys = $state<any>(null)
  let settings = $state<any>(null)
  let countdown = $state(5)
  let busy = $state(false)

  $effect(() => {
    void refreshRetrieve()
    get<any>('/admin/settings').then((r) => (settings = r.settings)).catch(() => {})
    // Live updates come over SSE; poll as well when that connection is down.
    const iv = setInterval(() => {
      if (!app.connected) void refreshRetrieve()
    }, 3000)
    return () => clearInterval(iv)
  })

  const done = $derived(p?.status === 'completed')
  const failed = $derived(p?.status === 'failed' || p?.status === 'cancelled')

  $effect(() => {
    if (!done) return
    void loadBoot()
    get('/admin/system').then((r) => (sys = r)).catch(() => {})
    const iv = setInterval(() => {
      countdown--
      if (countdown <= 0) {
        clearInterval(iv)
        navigate('/', true)
      }
    }, 1000)
    return () => clearInterval(iv)
  })

  async function resume() {
    busy = true
    try {
      await post('/retrieve/initial', { restart: false })
      await refreshRetrieve()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      busy = false
    }
  }

  function detail(ph: Progress['phases'][number]): string {
    if (ph.state === 'wait') return ph.name === 'locate' && !p?.start_stamp ? t('first.locate_all') : t('first.phase_d.' + ph.name, { group: phaseGroup(ph.name), date: p?.start_stamp ? dateOnly(p.start_stamp) : '' })
    switch (ph.name) {
      case 'locate':
        if (p?.start_article) return p.start_stamp ? t('first.located', { article: p.start_article, date: dateOnly(p.start_stamp) }) : t('first.located_all', { article: p.start_article })
        return p?.start_stamp ? t('first.phase_d.locate', { date: dateOnly(p.start_stamp) }) : t('first.locate_all')
      case 'headers':
        return t('first.messages', { done: ph.done, total: ph.total }) + ' · ' + t('first.spots_found', { count: ph.found })
      case 'full':
        return t('first.full', { done: ph.done, total: ph.total })
      case 'comments':
        return ph.step === 'bodies' ? t('first.bodies', { done: ph.done, total: ph.total }) : t('first.messages', { done: ph.done, total: ph.total }) + ' · ' + t('first.comments_found', { count: ph.found })
      case 'moderation':
        return t('first.messages', { done: ph.done, total: ph.total }) + ' · ' + t('first.reports_found', { count: ph.found })
      case 'index':
        return t('first.phase_d.index')
    }
    return ''
  }
  function phaseGroup(name: string): string {
    const g = settings?.groups
    if (!g) return ''
    return name === 'comments' ? g.comments : name === 'moderation' ? g.reports : g.spots
  }
  const pct = (ph: Progress['phases'][number]) => (ph.total > 0 ? Math.floor((ph.done / ph.total) * 100) : 0)
  const cur = $derived(p && p.phases[p.current])
  const errLabel = (code: string) => (has('retrieve.errors.' + code) ? t('retrieve.errors.' + code) : t('retrieve.errors.internal'))
  function logText(l: { key: string; args?: Record<string, unknown> }) {
    const a = { ...(l.args || {}) }
    if (typeof a.phase === 'string') a.phase = t('first.phase.' + a.phase)
    if (typeof a.date === 'number') a.date = dateOnly(a.date)
    if (typeof a.trigger === 'string') a.trigger = t('retrieve.trigger.' + a.trigger)
    if (typeof a.code === 'string') a.code = errLabel(a.code)
    return t('first.log.' + l.key.replace('log.', ''), a)
  }
</script>

<div class="solo" style="align-items:flex-start;padding-top:64px"><div class="prep">
  <div class="row-flex" style="gap:10px"><Logo size={34} /><span style="font-size:19px;font-weight:600">Spot<b style="color:var(--accent);font-weight:600">++</b></span></div>
  {#if !p}
    <div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('common.loading')}</span></div>
  {:else if done}
    <div class="stack g24">
      <div class="stack g8"><p class="eyebrow">{t('first.done_eyebrow')}</p><h1 class="h1" style="font-size:36px">{t('first.done_title')}</h1>
        <p class="sub" style="font-size:15.5px">{settings?.retrieve_every ? t('first.done_text', { every: settings.retrieve_every, conns: settings.conn_maint }) : t('first.done_text_manual')}</p></div>
      <div class="grid3">
        <div class="card stat"><span class="v tab">{num(p.spots)}</span><span class="l">{t('first.stat_spots')}</span></div>
        <div class="card stat"><span class="v tab">{num(p.comments)}</span><span class="l">{t('first.stat_comments')}</span></div>
        <div class="card stat"><span class="v tab">{sys ? size(sys.db_bytes) : '—'}</span><span class="l">{t('first.stat_db')}</span></div>
      </div>
      <div class="row-flex"><a class="btn btn-primary btn-lg" href="/">{t('first.to_app')}<Icon name="chevR" size={16} /></a><span class="hint">{t('first.redirect', { count: countdown })}</span></div>
    </div>
  {:else}
    <div class="stack g24">
      <div class="stack g8"><p class="eyebrow">{t('first.eyebrow')}</p><h1 class="h1" style="font-size:36px">{t('first.title')}</h1><p class="sub" style="font-size:15.5px">{t('first.text')}</p></div>
      {#if failed}
        <div class="callout bad" role="alert"><Icon name="alert" size={18} /><div class="stack g8">
          <span><b>{p.status === 'cancelled' ? t('first.cancelled') : errLabel(p.error_code)}</b>{#if p.error}: <span class="mono">{p.error}</span>{/if}. {p.checkpoint ? t('first.saved_until', { article: p.checkpoint }) : ''}</span>
          <div class="row-flex"><button class="btn btn-sm btn-primary" onclick={resume} disabled={busy}><Icon name="play" size={14} />{t('first.resume')}</button><a class="btn btn-sm" href="/setup/4">{t('first.edit_server')}</a></div>
        </div></div>
      {/if}
      <div class="card pad stack g16">
        <div class="spread" style="align-items:flex-end">
          <div class="stack g4"><span class="big tab">{num(p.spots)}</span><span class="sub">{t('first.spots_fetched')}</span></div>
          <div class="stack g4" style="text-align:right"><span class="h2 tab" style="font-size:22px">{p.percent >= 0 ? num(p.percent, 1) + '%' : '—'}</span><span class="hint">{p.percent >= 0 ? t('first.total_done') : t('first.not_yet')}</span></div>
        </div>
        <div class="bar {p.percent < 0 ? 'indet' : ''}" style="height:8px"><span style="width:{Math.max(0, p.percent)}%"></span></div>
        <div class="row-flex tab" style="gap:18px;font-size:13px;color:var(--muted)">
          <span class="row-flex" style="gap:6px"><span class="dot {failed ? 'bad' : 'run'}"></span>{failed ? t('first.interrupted') : cur ? t('first.phase.' + cur.name) : ''}</span>
          {#if p.rate > 0 && !failed}<span>≈ {num(p.rate)} {cur?.unit === 'spots' ? t('first.per_sec_spots') : cur?.unit === 'comments' ? t('first.per_sec_comments') : t('first.per_sec')}</span>{/if}
          {#if settings}<span>{t('first.conns', { count: settings.conn_initial })}</span>{/if}
          {#if p.eta > 0 && !failed}<span>{t('first.eta', { min: Math.max(1, Math.round(p.eta / 60)) })}</span>{/if}
        </div>
      </div>
      <div class="phases card" style="padding:0 18px">
        {#each p.phases as ph (ph.name)}
          {@const state = ph.state === 'done' || ph.state === 'skipped' ? 'done' : ph.state === 'run' ? 'run' : ph.state === 'failed' ? 'err' : 'wait'}
          {@const showBar = state === 'run' || state === 'err'}
          {@const indet = ph.total <= 0}
          <div class="phase {state}">
            {#if state === 'done'}<span class="ok-ic"><Icon name="check" size={20} sw={2.2} /></span>{:else if state === 'run'}<span class="dot run" style="margin:6px 0 0 6px"></span>{:else if state === 'err'}<span class="bad-ic"><Icon name="alert" size={20} /></span>{:else}<span class="dot" style="margin:6px 0 0 6px;opacity:.5"></span>{/if}
            <div><p class="t">{t('first.phase.' + ph.name)}</p><p class="d tab">{ph.state === 'skipped' ? t('first.skipped') : detail(ph)}</p>
              {#if showBar}<div class="bar {indet ? 'indet' : ''}"><span style="width:{pct(ph)}%"></span></div>{/if}</div>
            <span class="tab muted" style="font-size:13px">{state === 'done' ? t('first.ready') : showBar && !indet ? pct(ph) + '%' : state === 'wait' ? t('first.waiting') : ''}</span>
          </div>
        {/each}
      </div>
      <details class="card"><summary class="chead" style="cursor:pointer;list-style:none;border-bottom:0"><span class="h3">{t('first.log_title')}</span><Icon name="chevD" size={16} /></summary>
        <div class="log pad" style="padding-top:0">{#each p.log as l, i (i)}<b>{clock(l.at)}</b>  {logText(l)}<br />{/each}</div></details>
    </div>
  {/if}
</div></div>
