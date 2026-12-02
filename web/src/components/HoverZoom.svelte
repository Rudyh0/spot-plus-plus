<script lang="ts">
  // The enlarged image next to a thumbnail the mouse rests on. It never
  // takes the pointer, so moving on just closes it.
  import { ui } from '../lib/ui.svelte'
  const W = 320, H = 460, GAP = 12
  let loaded = $state(false)
  let shown = $state(0)
  $effect(() => {
    const id = ui.zoom?.id ?? 0
    if (id !== shown) {
      shown = id
      loaded = false
    }
  })
  const pos = $derived.by(() => {
    const z = ui.zoom
    if (!z) return ''
    const vw = window.innerWidth, vh = window.innerHeight
    const mid = (z.top + z.bottom) / 2
    const top = Math.max(8, Math.min(mid - H / 2, vh - H - 8))
    return z.right + GAP + W <= vw - 8 ? `left:${z.right + GAP}px;top:${top}px` : `right:${vw - z.left + GAP}px;top:${top}px`
  })
  function hide() {
    ui.zoom = null
  }
</script>

<svelte:window onscroll={hide} onblur={hide} />

{#if ui.zoom}
  <div class="hoverzoom" class:on={loaded} style={pos} aria-hidden="true">
    <img src="/api/v1/spots/{ui.zoom.id}/image?size=full" alt="" onload={() => (loaded = true)} onerror={hide} />
  </div>
{/if}
