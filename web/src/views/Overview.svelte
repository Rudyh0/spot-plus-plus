<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Thumb from '../components/Thumb.svelte'
  import { get, post } from '../lib/api'
  import { errText, locale, num, t, has } from '../lib/i18n.svelte'
  import { app, can, onEvent, refreshRetrieve, refreshSaved, toast, typeLabel } from '../lib/state.svelte'
  import { clock, size, when, whenText } from '../lib/format'
  import { typeOf } from '../lib/spot'
  import { browse, emptyFilters, fromSaved, run } from '../lib/browse.svelte'
  import { navigate } from '../lib/router.svelte'
  import { clientName } from '../lib/ui.svelte'
  import type { Download, HistoryItem, SavedSearch, Spot } from '../lib/types'

  interface Ov {
    stats: { spots: number; newest: number; oldest: number; comments: number }
    new: Record<string, number>
    new_total: number
    prev_visit: number
    latest: Spot[]
    recent: HistoryItem[]
    downloads: Download[]
    client: string
    api_today: number
    api_clients: string[]
  }
  let ov = $state<Ov | null>(null)
  let err = $state<unknown>(null)
  let saved = $state<SavedSearch[]>([])

  // Requests stop when the page is left, so they do not hold one of the
  // few connections a browser allows per server.
  const ctl = new AbortController()
  $effect(() => () => ctl.abort())
  async function load() {
    try {
      const r = await get<Ov>('/overview', ctl.signal)
      // An empty list may arrive as null from older servers; never let
      // that take the whole page down.
      r.latest ??= []
      r.recent ??= []
      r.downloads ??= []
      r.api_clients ??= []
      ov = r
    } catch (e) {
      if ((e as Error).name !== 'AbortError') err = e
    }
  }
  void load()
  if (can('view')) get<{ searches: SavedSearch[] }>('/searches', ctl.signal).then((r) => (saved = r.searches)).catch(() => {})
  $effect(() =>
    onEvent((type, data) => {
      if (type === 'download' && ov) {
        const d = data as Download
        const i = ov.downloads.findIndex((x) => x.id === d.id)
        if (i >= 0) {
          if (['queued', 'downloading', 'postprocessing'].includes(d.status)) ov.downloads[i] = d
          else ov.downloads.splice(i, 1)
        }
      }
      if (type === 'retrieve' && (data as { status: string }).status === 'completed') void load()
    }),
  )

  const newTypes = $derived(ov ? Object.entries(ov.new).sort((a, b) => b[1] - a[1]) : [])
  const today = $derived(new Date().toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long' }))
  const upd = $derived(app.retrieve.update)
  const back = $derived(app.retrieve.backfill)

  function openType(k: string) {
    browse.q = ''
    browse.f = emptyFilters()
    browse.f.cat = +k[0]
    browse.f.types = [k]
    browse.f.newOnly = true
    navigate('/browse')
    void run()
  }
  function latest() {
    browse.q = ''
    browse.f = emptyFilters()
    browse.sort = 'date'
    navigate('/browse')
    void run()
  }
  function openSaved(s: SavedSearch) {
    fromSaved(s.params, s.query)
    navigate('/browse')
    void run()
    void post(`/searches/${s.id}/seen`).then(() => refreshSaved())
  }
  async function retrieveNow() {
    try {
      await post('/retrieve/run')
      toast(t('retrieve.started'))
      await refreshRetrieve()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  const errLabel = (code: string) => (has('retrieve.errors.' + code) ? t('retrieve.errors.' + code) : t('retrieve.errors.internal'))
  const dlState = (d: Download) => (d.status === 'downloading' ? num(d.progress, 0) + '%' : t('downloads.status.' + d.status))
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.overview')}</h1><p class="sub">{today}{ov ? ' · ' + t('overview.in_index', { count: ov.stats.spots }) : ''}</p></div><a class="btn" href="/browse"><Icon name="browse" size={16} />{t('nav.browse')}</a></div>

{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !ov}<div class="stack g16"><div class="skel" style="height:90px"></div><div class="skel" style="height:300px"></div></div>
{:else}
  <div class="stack g24">
    <section class="stack g12">
      <div class="spread"><h2 class="h2">{t('overview.new_since')}</h2><span class="hint">{ov.prev_visit ? t('overview.last_visit', { when: whenText(ov.prev_visit) }) : t('overview.first_visit')}</span></div>
      {#if !ov.prev_visit}<p class="sub">{t('overview.first_visit_text')}</p>
      {:else if !newTypes.length}<p class="sub">{t('overview.nothing_new')}</p>
      {:else}
        <div class="catgrid">{#each newTypes.slice(0, 6) as [k, n] (k)}<a class="catbtn" href="/browse" onclick={(e) => { e.preventDefault(); openType(k) }}><span class="l">{typeLabel(k)}</span><span class="v tab">{num(n)}<small>{t('overview.new')}</small></span></a>{/each}</div>
      {/if}
    </section>
    <div class="cols-dash">
      <section class="card"><div class="chead"><h2 class="h3">{t('overview.latest')}</h2><button class="link" style="font-size:13px" onclick={latest}>{t('overview.view_all')}</button></div>
        {#each ov.latest as x (x.id)}<a class="mini" href="/spot/{x.id}"><Thumb spot={x} /><div><div class="t">{x.title}</div><div class="m">{typeOf(x)} · {size(x.size)} · {x.poster}</div></div><span class="hint tab">{when(x.stamp)[0]}</span></a>
        {:else}<p class="hint pad">{t('overview.no_spots')}</p>{/each}
      </section>
      <div class="stack g24">
        <section class="card"><div class="chead"><h2 class="h3">{t('overview.status')}</h2><span class="pill {upd?.status === 'failed' ? 'pill-bad' : 'pill-ok'}">{upd?.status === 'failed' ? t('overview.action_needed') : t('overview.all_ok')}</span></div>
          <div class="checklist" style="padding:0 16px">
            <div><span class="dot {upd?.status === 'failed' ? 'bad' : upd?.status === 'running' ? 'run' : 'ok'}" style="margin-top:7px"></span><div><p class="t">{t('overview.retrieve')}</p>
              <p class="d">{#if upd?.status === 'running'}{t('retrieve.card.running')}{:else if upd?.status === 'failed'}{t('overview.retrieve_failed', { time: clock(upd.finished_at), reason: errLabel(upd.error_code) })}{:else if app.lastSuccess}{t('overview.retrieve_ok', { time: clock(app.lastSuccess), count: app.lastSuccessSpots })}{app.nextRun ? ' · ' + t('retrieve.card.next', { time: clock(app.nextRun) }) : ''}{:else}{t('retrieve.card.none')}{/if}</p></div>
              {#if can('view')}<button class="btn btn-sm" onclick={retrieveNow} disabled={upd?.status === 'running'}><Icon name="refresh" size={14} />{t('overview.now')}</button>{:else}<span></span>{/if}</div>
            {#if ov.client && ov.client !== 'none' && can('download')}
              <div><span class="dot ok" style="margin-top:7px"></span><div><p class="t">{clientName()}</p><p class="d">{t('overview.client_queue', { count: ov.downloads.length })}</p></div><span></span></div>
            {/if}
            {#if can('api')}
              <div><span class="dot {ov.api_today ? 'ok' : ''}" style="margin-top:7px"></span><div><p class="t">{t('overview.newznab')}</p><p class="d">{t('overview.api_today', { count: ov.api_today })}{ov.api_clients.length ? ' · ' + ov.api_clients.join(', ') : ''}</p></div><span></span></div>
            {/if}
            {#if back}
              <div><span class="dot {back.status === 'running' ? 'warn' : back.status === 'failed' ? 'bad' : 'ok'}" style="margin-top:7px"></span><div><p class="t">{t('overview.backfill')}</p>
                <p class="d">{back.status === 'running' ? t('overview.backfill_running', { percent: Math.max(0, back.percent) }) : back.status === 'completed' ? t('overview.backfill_done') : back.status === 'failed' ? errLabel(back.error_code) : t('overview.backfill_paused')}</p></div><span></span></div>
            {/if}
          </div></section>
        {#if can('view')}
          <section class="card"><div class="chead"><h2 class="h3">{t('nav.searches')}</h2><a class="link" style="font-size:13px" href="/searches">{t('overview.manage')}</a></div>
            {#each saved.slice(0, 4) as s (s.id)}
              <button class="mini" style="width:100%;border:0;background:none;text-align:left;grid-template-columns:20px minmax(0,1fr) auto;cursor:pointer" onclick={() => openSaved(s)}><span class="muted"><Icon name="bookmark" size={16} /></span><div class="t">{s.name}</div>{#if s.new_count}<span class="pill pill-accent tab">{t('saved.new', { count: s.new_count })}</span>{:else}<span class="hint">{t('saved.nothing_new')}</span>{/if}</button>
            {:else}<p class="hint pad">{t('saved.none_short')}</p>{/each}
          </section>
        {/if}
        {#if can('download')}
          <section class="card"><div class="chead"><h2 class="h3">{t('nav.downloads')}</h2><a class="link" style="font-size:13px" href="/downloads">{t('overview.all')}</a></div>
            {#each ov.downloads as d (d.id)}
              <a class="mini" href={d.spot_id ? '/spot/' + d.spot_id : '/downloads'}><span class="thumb"><span class="noimg"><Icon name="download" size={14} /></span></span><div class="stack g4"><div class="t">{d.title}</div><div class="bar {d.status === 'postprocessing' ? 'indet' : ''}" style="height:4px"><span style="width:{d.status === 'downloading' ? d.progress : 0}%"></span></div></div><span class="hint tab" style="min-width:86px;text-align:right">{dlState(d)}</span></a>
            {:else}<p class="hint pad">{t('overview.no_downloads')}</p>{/each}
          </section>
        {/if}
      </div>
    </div>
    {#if ov.recent.length}
      <section class="stack g12"><div class="spread"><h2 class="h2">{t('overview.continue')}</h2><a class="link" style="font-size:13px" href="/history">{t('nav.history')}</a></div>
        <div class="g4cards">{#each ov.recent as x (x.id)}<a class="card row-flex" style="padding:10px;gap:12px;flex-wrap:nowrap;text-decoration:none" href="/spot/{x.id}"><Thumb spot={x} style="width:36px;height:52px" /><div class="stack" style="min-width:0"><span style="font-size:14px;font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">{x.title}</span><span class="hint">{typeOf(x)} · {size(x.size)}</span></div></a>{/each}</div></section>
    {/if}
  </div>
{/if}
