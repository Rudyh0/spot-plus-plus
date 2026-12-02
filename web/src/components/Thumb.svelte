<script lang="ts">
  // The spot image from the Spot++ cache; a neutral tile when there is none
  // (no generated pictures that could pass for the real image).
  import Icon from './Icon.svelte'
  import { pref } from '../lib/state.svelte'
  let { spot, size = 'thumb', style = '', class: cls = 'thumb', reveal = false, onclick, title = '' }: {
    spot: { id: number; has_image: boolean; adult: boolean; category: number; z: string }
    size?: 'thumb' | 'full'
    style?: string
    class?: string
    reveal?: boolean
    onclick?: () => void
    title?: string
  } = $props()
  let failed = $state(false)
  const icon = $derived(spot.category === 1 ? 'box' : spot.category === 2 ? 'grid' : spot.category === 3 ? 'box' : spot.z === 'z2' ? 'file' : 'image')
  const blur = $derived(spot.adult && !reveal && pref('blur_adult', true))
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="{cls} {blur ? 'blur' : ''}" style={style + (onclick && blur ? ';cursor:pointer' : '')} {title} onclick={onclick}>
  {#if spot.has_image && !failed}
    <img src="/api/v1/spots/{spot.id}/image{size === 'full' ? '?size=full' : ''}" alt="" loading="lazy" decoding="async" onerror={() => (failed = true)} />
  {:else}
    <span class="noimg"><Icon name={icon} size={size === 'full' ? 40 : 16} sw={1.5} /></span>
  {/if}
</div>
