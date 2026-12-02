<script lang="ts">
  import Icon from './Icon.svelte'
  import Thumb from './Thumb.svelte'
  import { t, num } from '../lib/i18n.svelte'
  import { can, pref } from '../lib/state.svelte'
  import { fullDate, highlight, size, when } from '../lib/format'
  import { chips, typeOf } from '../lib/spot'
  import { ui, startDownload, toggleFavorite } from '../lib/ui.svelte'
  import { navigate } from '../lib/router.svelte'
  import type { Spot } from '../lib/types'

  let { spot, terms = [], sel = false, onselect }: { spot: Spot; terms?: string[]; sel?: boolean; onselect?: () => void } = $props()
  const w = $derived(when(spot.stamp))
  const dim = $derived(spot.seen && pref('dim_seen', true))

  function rowClick(e: MouseEvent) {
    if ((e.target as Element).closest('button,a,input')) return
    onselect?.()
    navigate('/spot/' + spot.id)
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<div class="srow {sel ? 'sel' : ''} {dim ? 'seen' : ''}" data-row={spot.id} role="listitem" onclick={rowClick}>
  <Thumb {spot} />
  <div>
    <div class="ttl">{#if spot.new && !spot.seen}<span class="newdot" title={t('spot.new_since')}></span>{/if}<a href="/spot/{spot.id}" onclick={() => onselect?.()}><span>{@html highlight(spot.title, terms)}</span></a></div>
    <div class="meta"><span>{typeOf(spot)}</span><span>·</span><span class="poster">{@html highlight(spot.poster, terms)}</span>{#if spot.verified}<span title={t('spot.verified')} style="color:var(--accent)"><Icon name="shield" size={13} /></span>{/if}{#if spot.tag}<span class="tagpart">·</span><span class="tagpart" style="overflow:hidden;text-overflow:ellipsis">{@html highlight(spot.tag, terms)}</span>{/if}</div>
    {#if spot.snippet}<div class="snip"><span class="muted">{t('spot.snippet_in', { field: t('search.fields.' + spot.snippet.field).toLowerCase() })}</span> {@html highlight(spot.snippet.text, terms)}</div>{/if}
    <div class="tags">{#if spot.adult}<span class="pill pill-warn">18+</span>{/if}{#if spot.reports > 0}<span class="pill pill-bad" title={t('spot.reports', { count: spot.reports })}><Icon name="flag" size={12} />{num(spot.reports)}</span>{/if}{#each chips(spot) as c (c)}<span class="pill">{c}</span>{/each}</div>
    <div class="mmeta tab">{size(spot.size)} · {w[0]} {w[1]} · <Icon name="msg" size={12} style="display:inline;vertical-align:-1px" /> {spot.comments}</div>
  </div>
  <div class="num r tab">{size(spot.size)}</div>
  <div class="num r tab" title={fullDate(spot.stamp)}>{w[0]}<small>{w[1]}</small></div>
  <div class="num r tab"><span class="row-flex" style="justify-content:flex-end;gap:5px;color:{spot.comments ? 'var(--text-2)' : 'var(--muted)'}"><Icon name="msg" size={14} />{spot.comments}</span></div>
  <div class="acts">
    <button class="icon-btn" onclick={() => (ui.drawer = { kind: 'preview', id: spot.id })} aria-label={t('spot.preview')} title={t('spot.preview') + ' (' + t('shortcuts.space') + ')'}><Icon name="eye" size={17} /></button>
    {#if can('download')}<button class="icon-btn" onclick={() => startDownload(spot)} aria-label={t('spot.download')} title={t('spot.download') + ' (d)'}><Icon name="download" size={17} /></button>{/if}
    <button class="icon-btn {spot.favorite ? 'on fav-on' : ''}" onclick={() => toggleFavorite(spot)} aria-label={t('spot.favorite')} aria-pressed={spot.favorite} title={t('spot.favorite') + ' (f)'}><Icon name={spot.favorite ? 'starf' : 'star'} size={17} /></button>
  </div>
</div>
