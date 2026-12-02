<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Thumb from '../components/Thumb.svelte'
  import SpotRow from '../components/SpotRow.svelte'
  import { get } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { can, pref, setPrefs } from '../lib/state.svelte'
  import { size } from '../lib/format'
  import { typeOf } from '../lib/spot'
  import { startDownload, toggleFavorite } from '../lib/ui.svelte'
  import type { HistoryItem } from '../lib/types'

  let items = $state<HistoryItem[] | null>(null)
  let err = $state<unknown>(null)
  get<{ items: HistoryItem[] }>('/favorites').then((r) => (items = r.items.map((x) => ({ ...x, favorite: true })))).catch((e) => (err = e))
  const view = $derived(pref('fav_view', 'grid'))
  const shown = $derived((items || []).filter((x) => x.favorite !== false))
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.favorites')}</h1><p class="sub">{t('favorites.intro', { count: shown.length })}</p></div>
  <div class="seg" role="group" aria-label={t('browse.view')}><button aria-pressed={view === 'grid'} onclick={() => setPrefs({ fav_view: 'grid' })} aria-label={t('favorites.grid')}><Icon name="grid" size={16} /></button><button aria-pressed={view === 'list'} onclick={() => setPrefs({ fav_view: 'list' })} aria-label={t('favorites.list')}><Icon name="list" size={16} /></button></div></div>
{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !items}<div class="skel" style="height:200px"></div>
{:else if !shown.length}
  <div class="card empty"><div class="ic"><Icon name="star" size={22} /></div><p class="h2">{t('favorites.empty')}</p><p class="sub">{@html t('favorites.empty_text')}</p><a class="btn" href="/browse">{t('nav.browse')}</a></div>
{:else if view === 'grid'}
  <div class="favgrid">
    {#each shown as s (s.id)}
      <div class="stack g8" style="position:relative">
        <a class="fcard" href="/spot/{s.id}"><Thumb spot={s} size="full" /><span class="t">{s.title}</span><span class="m">{typeOf(s)} · {size(s.size)}</span></a>
        <div class="row-flex" style="gap:4px">{#if can('download')}<button class="btn btn-sm" onclick={() => startDownload(s)}><Icon name="download" size={14} />{t('spot.download')}</button>{/if}<button class="icon-btn on" onclick={() => toggleFavorite(s)} aria-label={t('favorites.remove')}><Icon name={s.favorite ? 'starf' : 'star'} size={16} /></button></div>
      </div>
    {/each}
  </div>
{:else}
  <div class="results">{#each shown as s (s.id)}<SpotRow spot={s} />{/each}</div>
{/if}
