<script lang="ts">
  import type { Snippet } from 'svelte'
  import { onMount } from 'svelte'
  let { onclose, children, label = '' }: { onclose: () => void; children: Snippet; label?: string } = $props()
  let box: HTMLElement
  onMount(() => {
    const prev = document.activeElement as HTMLElement | null
    box.querySelector<HTMLElement>('button')?.focus()
    return () => prev?.focus?.()
  })
</script>

<div class="scrim" onclick={onclose} role="presentation"></div>
<div class="drawer" role="dialog" tabindex="-1" aria-modal="true" aria-label={label} bind:this={box} onkeydown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); onclose() } }}>
  {@render children()}
</div>
