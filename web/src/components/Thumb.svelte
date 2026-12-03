<script lang="ts">
  // The spot image from the Spot++ cache; a neutral tile when there is none
  // (no generated pictures that could pass for the real image). A thumbnail
  // the mouse rests on shows an enlarged image next to it (HoverZoom).
  import Icon from './Icon.svelte'
  import { catIcon } from '../lib/icons'
  import { pref } from '../lib/state.svelte'
  import { ui } from '../lib/ui.svelte'
  let { spot, size = 'thumb', style = '', class: cls = 'thumb', reveal = false, onclick, title = '', label = '' }: {
    spot: { id: number; has_image: boolean; adult: boolean; category: number; z: string }
    size?: 'thumb' | 'full'
    style?: string
    class?: string
    reveal?: boolean
    onclick?: () => void
    title?: string
    /** Accessible name when the image can be clicked. */
    label?: string
  } = $props()
  let failed = $state(false)
  let el = $state<HTMLDivElement>()
  let timer = 0
  const icon = $derived(catIcon(spot.category <= 1 ? spot.category + (spot.z || '') : String(spot.category)))
  const blur = $derived(spot.adult && !reveal && pref('blur_adult', true))
  const zoomable = $derived(size === 'thumb' && spot.has_image && !failed && !blur)
  const canHover = typeof window !== 'undefined' && window.matchMedia?.('(hover: hover) and (pointer: fine)').matches

  function enter(e: PointerEvent) {
    if (!zoomable || !canHover || e.pointerType !== 'mouse') return
    clearTimeout(timer)
    timer = window.setTimeout(() => {
      if (!el) return
      const r = el.getBoundingClientRect()
      ui.zoom = { id: spot.id, left: r.left, top: r.top, right: r.right, bottom: r.bottom }
    }, 250)
  }
  function leave() {
    clearTimeout(timer)
    if (ui.zoom?.id === spot.id) ui.zoom = null
  }
  function key(e: KeyboardEvent) {
    if (onclick && (e.key === 'Enter' || e.key === ' ')) {
      e.preventDefault()
      onclick()
    }
  }
  $effect(() => () => leave())
</script>

{#snippet body()}
  {#if spot.has_image && !failed}
    <img src="/api/v1/spots/{spot.id}/image{size === 'full' ? '?size=full' : ''}" alt="" loading="lazy" decoding="async" onerror={() => (failed = true)} />
  {:else}
    <span class="noimg"><Icon name={icon} size={size === 'full' ? 40 : 16} sw={1.5} /></span>
  {/if}
{/snippet}

{#if onclick}
  <div
    bind:this={el}
    class="{cls} {blur ? 'blur' : ''}"
    style={style + ';cursor:' + (blur ? 'pointer' : 'zoom-in')}
    {title}
    role="button"
    tabindex="0"
    aria-label={label || title || undefined}
    onclick={() => { leave(); onclick?.() }}
    onkeydown={key}
  >{@render body()}</div>
{:else}
  <div bind:this={el} class="{cls} {blur ? 'blur' : ''}" {style} {title} role="presentation" onpointerenter={enter} onpointerleave={leave}>{@render body()}</div>
{/if}
