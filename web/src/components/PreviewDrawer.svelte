<script lang="ts">
  import Drawer from './Drawer.svelte'
  import Icon from './Icon.svelte'
  import Thumb from './Thumb.svelte'
  import { get } from '../lib/api'
  import { errText, t, num } from '../lib/i18n.svelte'
  import { app, can, lang } from '../lib/state.svelte'
  import { fullDate, size } from '../lib/format'
  import { chips, typeOf } from '../lib/spot'
  import { ui, startDownload, toggleFavorite } from '../lib/ui.svelte'
  import { navigate } from '../lib/router.svelte'
  import type { SpotDetail } from '../lib/types'

  let { id }: { id: number } = $props()
  let spot = $state<SpotDetail | null>(null)
  let error = $state('')
  $effect(() => {
    spot = null
    error = ''
    get<{ spot: SpotDetail }>(`/spots/${id}?preview=1`).then((r) => (spot = r.spot)).catch((e) => (error = errText(e)))
  })
  const close = () => (ui.drawer = null)
  function open() {
    close()
    navigate('/spot/' + id)
  }
  function onKey(e: KeyboardEvent) {
    const el = e.target as HTMLElement
    if (['INPUT', 'TEXTAREA'].includes(el.tagName)) return
    if (e.key === ' ') {
      e.preventDefault()
      close()
    } else if (e.key === 'Enter') {
      e.preventDefault()
      open()
    }
  }
</script>

<svelte:window onkeydown={onKey} />

<Drawer onclose={close} label={t('spot.preview')}>
  <div class="dh"><span class="sub">{spot ? lang(app.catalog!.categories[spot.category]) + ' › ' + typeOf(spot) : ''}</span><button class="icon-btn" onclick={close} aria-label={t('common.close')}><Icon name="close" /></button></div>
  <div class="db stack g20">
    {#if error}<div class="callout bad"><Icon name="alert" size={18} /><span>{error}</span></div>
    {:else if !spot}<div class="skel" style="height:172px"></div>
    {:else}
      <div class="row-flex" style="align-items:flex-start;gap:16px;flex-wrap:nowrap">
        <Thumb {spot} size="full" style="width:120px;height:172px;border-radius:10px" />
        <div class="stack g8"><h2 style="font-size:20px;font-weight:600;line-height:1.25;letter-spacing:-.015em">{spot.title}</h2>{#if spot.tag}<p class="sub">{spot.tag}</p>{/if}
          <div class="chips">{#each chips(spot, true) as c (c)}<span class="pill">{c}</span>{/each}</div></div>
      </div>
      <dl class="kv">
        <dt>{t('spot.poster')}</dt><dd>{spot.poster} {#if spot.verified}<span class="pill pill-accent" style="margin-left:4px">{t('spot.verified_short')}</span>{/if}</dd>
        <dt>{t('spot.posted')}</dt><dd>{fullDate(spot.stamp)}</dd>
        <dt>{t('spot.size')}</dt><dd class="tab">{size(spot.size)}</dd>
        <dt>{t('spot.comments')}</dt><dd>{spot.comments}{spot.rating ? ' · ' + t('spot.avg_rating', { rating: num(spot.rating, 1) }) : ''}</dd>
      </dl>
      {#if spot.full_state === 1}<div class="prose desc-html" style="font-size:14px">{@html spot.description_html}</div>
      {:else}<p class="hint">{spot.full_state === 0 ? t('spot.full_pending') : t('spot.full_unavailable')}</p>{/if}
    {/if}
  </div>
  <div class="df">
    <a class="btn" href="/spot/{id}" onclick={(e) => { e.preventDefault(); open() }}>{t('spot.full_page')} <span class="kbd">Enter</span></a>
    {#if spot}
      <div class="row-flex">
        <button class="icon-btn {spot.favorite ? 'on' : ''}" onclick={() => toggleFavorite(spot!)} aria-label={t('spot.favorite')}><Icon name={spot.favorite ? 'starf' : 'star'} /></button>
        {#if can('download')}<button class="btn btn-accent" onclick={() => startDownload(spot!)}><Icon name="download" size={16} sw={2} />{t('spot.download')}</button>{/if}
      </div>
    {/if}
  </div>
</Drawer>
