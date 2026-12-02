<script lang="ts">
  // A dialog with a scrim; Escape and the scrim close it, focus moves in.
  import type { Snippet } from 'svelte'
  import { onMount } from 'svelte'
  let { onclose, children, label = '' }: { onclose: () => void; children: Snippet; label?: string } = $props()
  let box: HTMLDivElement
  let prev: Element | null = null
  onMount(() => {
    prev = document.activeElement
    const f = box.querySelector<HTMLElement>('input:not([disabled]),textarea,select,button.btn-primary,button')
    f?.focus()
    return () => (prev as HTMLElement | null)?.focus?.()
  })
  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopPropagation()
      onclose()
    }
    if (e.key === 'Tab') {
      const items = [...box.querySelectorAll<HTMLElement>('a[href],button:not([disabled]),input:not([disabled]),select,textarea')]
      if (!items.length) return
      const first = items[0], last = items[items.length - 1]
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus() }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus() }
    }
  }
</script>

<div class="scrim top" onclick={onclose} role="presentation"></div>
<div class="dialog" role="dialog" aria-modal="true" aria-label={label} bind:this={box} onkeydown={key} tabindex="-1">
  {@render children()}
</div>
