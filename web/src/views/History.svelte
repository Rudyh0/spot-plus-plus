<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Thumb from '../components/Thumb.svelte'
  import { del, get } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { pref, setPrefs, toast } from '../lib/state.svelte'
  import { clock, size } from '../lib/format'
  import { typeOf } from '../lib/spot'
  import { ui } from '../lib/ui.svelte'
  import type { HistoryItem } from '../lib/types'

  let items = $state<HistoryItem[] | null>(null)
  let err = $state<unknown>(null)
  get<{ items: HistoryItem[] }>('/history').then((r) => (items = r.items)).catch((e) => (err = e))

  const groups = $derived.by(() => {
    if (!items) return []
    const today = new Date().toDateString()
    const y = new Date()
    y.setDate(y.getDate() - 1)
    const g: Record<string, HistoryItem[]> = { today: [], yesterday: [], earlier: [] }
    for (const it of items) {
      const d = new Date(it.at * 1000).toDateString()
      g[d === today ? 'today' : d === y.toDateString() ? 'yesterday' : 'earlier'].push(it)
    }
    return Object.entries(g).filter(([, l]) => l.length)
  })
  async function remove(it: HistoryItem) {
    await del('/history/' + it.id).catch((e) => toast(errText(e), { kind: 'bad' }))
    items = items!.filter((x) => x.id !== it.id)
  }
  function clearAll() {
    ui.dialog = { kind: 'confirm', title: t('history.clear_title'), text: t('history.clear_text'), confirm: t('history.clear'), run: async () => { await del('/history'); items = []; toast(t('history.cleared')) } }
  }
  const track = $derived(pref('track_views', true))
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.history')}</h1><p class="sub">{t('history.intro')}</p></div>
  <div class="row-flex"><label class="switch"><input type="checkbox" checked={track} onchange={(e) => setPrefs({ track_views: (e.target as HTMLInputElement).checked })} /><span class="tr"></span>{t('history.track')}</label>{#if items?.length}<button class="btn btn-ghost" onclick={clearAll}><Icon name="trash" size={16} />{t('history.clear')}</button>{/if}</div></div>
{#if !track}<div class="callout" style="margin-bottom:16px"><Icon name="info" size={18} /><span>{t('history.off')}</span></div>{/if}
{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !items}<div class="skel" style="height:200px"></div>
{:else if !groups.length}
  <div class="card empty"><div class="ic"><Icon name="history" size={22} /></div><p class="h2">{t('history.empty')}</p><p class="sub">{t('history.empty_text')}</p><a class="btn" href="/browse">{t('nav.browse')}</a></div>
{:else}
  <div class="stack g24">
    {#each groups as [g, list] (g)}
      <section class="stack g8"><h2 class="h3 muted">{t('history.' + g)}</h2><div class="card">
        {#each list as it (it.id)}
          <div class="mini" style="grid-template-columns:30px minmax(0,1fr) auto auto"><Thumb spot={it} /><a href="/spot/{it.id}" style="text-decoration:none;min-width:0"><div class="t">{it.title}</div><div class="m">{typeOf(it)} · {it.poster} · {size(it.size)}</div></a><span class="hint tab">{clock(it.at)}</span><button class="icon-btn" onclick={() => remove(it)} aria-label={t('history.remove')}><Icon name="close" size={16} /></button></div>
        {/each}
      </div></section>
    {/each}
  </div>
{/if}
