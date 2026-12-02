<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import { del, get, post } from '../lib/api'
  import { errText, num, t } from '../lib/i18n.svelte'
  import { app, connectEvents, onEvent, refreshBadges, toast } from '../lib/state.svelte'
  import { size, whenText } from '../lib/format'
  import { ui } from '../lib/ui.svelte'
  import type { Download, IncognitoJob } from '../lib/types'

  let list = $state<Download[] | null>(null)
  let incog = $state<IncognitoJob[]>([])
  let client = $state('')
  let err = $state<unknown>(null)
  let tab = $state<'all' | 'active' | 'completed' | 'failed'>('all')

  async function load() {
    try {
      const r = await get<{ downloads: Download[]; incognito: IncognitoJob[]; client: string }>('/downloads')
      list = r.downloads
      incog = r.incognito
      client = r.client
    } catch (e) {
      err = e
    }
  }
  void load()
  // Faster progress polling while this page is open.
  $effect(() => {
    connectEvents(true)
    const off = onEvent((type, data) => {
      if (type !== 'download' || !list) return
      const d = data as Download
      const i = list.findIndex((x) => x.id === d.id)
      if (i < 0) return
      if (d.status === 'removed') {
        // Removed in the download client: gone here as well.
        list.splice(i, 1)
        void refreshBadges()
      } else list[i] = d
    })
    const iv = setInterval(async () => {
      try {
        incog = (await get<{ incognito: IncognitoJob[] }>('/downloads')).incognito
      } catch {
        /* next time */
      }
    }, 10000)
    return () => {
      off()
      clearInterval(iv)
      connectEvents(false)
    }
  })

  const active = (d: Download) => ['queued', 'downloading', 'postprocessing'].includes(d.status)
  const shown = $derived((list || []).filter((d) => tab === 'all' || (tab === 'active' ? active(d) : tab === 'completed' ? d.status === 'completed' || d.status === 'sent' : d.status === 'failed')))
  const pillCls: Record<string, string> = { downloading: 'pill-accent', postprocessing: 'pill-accent', completed: 'pill-ok', sent: 'pill-ok', failed: 'pill-bad', queued: '' }

  async function remove(d: Download) {
    try {
      await del('/downloads/' + d.id)
      list = list!.filter((x) => x.id !== d.id)
      toast(t('downloads.removed'))
      void refreshBadges()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  async function retry(d: Download) {
    try {
      await post(`/spots/${d.spot_id}/download`, { name: d.name, category: d.category, incognito: false })
      toast(t('download.sent', { client: d.client === 'nzbget' ? 'NZBGet' : 'SABnzbd' }))
      await load()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  function clearAll() {
    ui.dialog = { kind: 'confirm', title: t('downloads.clear_title'), text: t('downloads.clear_text'), confirm: t('downloads.clear'), run: async () => { await del('/downloads'); await load(); toast(t('downloads.cleared')) } }
  }
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.downloads')}</h1><p class="sub">{client && client !== 'none' ? t('downloads.intro', { client: client === 'nzbget' ? 'NZBGet' : 'SABnzbd' }) : t('downloads.intro_none')}</p></div>
  <div class="row-flex" style="gap:8px">
    {#if app.boot?.client_web_url}<a class="btn" href={app.boot.client_web_url} target="_blank" rel="noopener noreferrer"><Icon name="ext" size={16} />{t('downloads.open_client', { client: client === 'nzbget' ? 'NZBGet' : 'SABnzbd' })}</a>{/if}
    {#if list?.length}<button class="btn btn-ghost" onclick={clearAll}><Icon name="trash" size={16} />{t('downloads.clear')}</button>{/if}
  </div></div>
<div class="spread" style="margin-bottom:14px">
  <div class="seg" role="group">{#each [['all', t('downloads.tabs.all')], ['active', t('downloads.tabs.active')], ['completed', t('downloads.tabs.completed')], ['failed', t('downloads.tabs.failed')]] as [v, l] (v)}<button aria-pressed={tab === v} onclick={() => (tab = v as typeof tab)}>{l}</button>{/each}</div>
  <span class="hint">{t('downloads.no_incognito')}</span>
</div>
{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !list}<div class="skel" style="height:200px"></div>
{:else}
  <div class="card" id="dllist">
    {#each shown as d (d.id)}
      <div class="drow">
        <div class="thumb"><span class="noimg"><Icon name={d.client === 'file' ? 'file' : 'download'} size={16} /></span></div>
        <div class="stack g4">{#if d.spot_id}<a href="/spot/{d.spot_id}" style="font-weight:600;text-decoration:none;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">{d.title}</a>{:else}<span style="font-weight:600">{d.title}</span>{/if}
          <span class="hint">{whenText(d.created_at)} · {d.client === 'file' ? t('downloads.as_file') : d.client === 'nzbget' ? 'NZBGet' : 'SABnzbd'}{d.category ? ' · ' + t('downloads.category') + ' ' : ''}{#if d.category}<span class="mono" style="font-size:12px">{d.category}</span>{/if}{d.name !== d.title && d.client !== 'file' ? ' · ' + d.name : ''}</span></div>
        <div>
          {#if d.status === 'downloading'}<div class="stack g4"><div class="spread tab" style="font-size:13px"><span>{num(d.progress, 0)}%</span><span class="muted">{size(d.size)}</span></div><div class="bar"><span style="width:{d.progress}%"></span></div></div>
          {:else if d.status === 'postprocessing'}<div class="stack g4"><span class="hint">{t('downloads.post_hint')}</span><div class="bar indet"><span></span></div></div>
          {:else if d.status === 'failed'}<span style="color:var(--danger);font-size:13px">{d.error || t('downloads.status.failed')}</span>
          {:else if d.status === 'queued'}<span class="hint">{t('downloads.queued_hint')}</span>
          {:else}<span class="hint tab">{size(d.size)}{d.error ? ' · ' + d.error : ''}</span>{/if}
        </div>
        <div class="row-flex" style="justify-content:flex-end;gap:6px;flex-wrap:nowrap">
          <span class="pill {pillCls[d.status]}">{t('downloads.status.' + d.status)}</span>
          {#if d.status === 'failed' && d.spot_id && client !== 'none'}<button class="btn btn-sm" onclick={() => retry(d)}>{t('common.retry')}</button>{/if}
          <button class="icon-btn" aria-label={t('downloads.remove')} onclick={() => remove(d)}><Icon name="close" size={16} /></button>
        </div>
      </div>
    {:else}
      <div class="empty"><div class="ic"><Icon name="download" size={22} /></div><p class="h2">{t('downloads.empty')}</p><p class="sub">{t('downloads.empty_text')}</p></div>
    {/each}
  </div>
  {#if incog.length && app.incognito}
    <section class="card" style="margin-top:20px"><div class="chead"><h2 class="h3">{t('downloads.incognito_title')}</h2><span class="hint">{t('downloads.incognito_hint')}</span></div>
      {#each incog as j (j.ref)}<div class="setrow"><div><p class="t">{t('downloads.incognito_item', { time: whenText(j.at) })}</p></div><div class="ctl"><span class="pill">{t('downloads.status.' + j.status)}{j.status === 'downloading' ? ' ' + num(j.progress, 0) + '%' : ''}</span></div></div>{/each}
    </section>
  {/if}
{/if}
