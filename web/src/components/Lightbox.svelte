<script lang="ts">
  // A spot image shown large in the middle of the screen. The cross, a click
  // beside the image and Escape close it; focus returns where it was.
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { t } from '../lib/i18n.svelte'
  import { ui } from '../lib/ui.svelte'
  let { id, title }: { id: number; title: string } = $props()
  let closeBtn: HTMLButtonElement
  let failed = $state(false)
  function close() {
    ui.lightbox = null
  }
  onMount(() => {
    const prev = document.activeElement as HTMLElement | null
    closeBtn.focus()
    return () => prev?.focus?.()
  })
  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopPropagation()
      close()
    }
    if (e.key === 'Tab') {
      e.preventDefault()
      closeBtn.focus()
    }
  }
</script>

<svelte:window onkeydown={key} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="lightbox" role="dialog" aria-modal="true" tabindex="-1" aria-label={t('image.enlarged', { title })} onclick={(e) => { if (e.target === e.currentTarget) close() }}>
  <button class="icon-btn lb-close" bind:this={closeBtn} aria-label={t('image.close')} onclick={close}><Icon name="close" size={20} /></button>
  {#if failed}
    <p class="lb-msg">{t('image.unavailable')}</p>
  {:else}
    <img src="/api/v1/spots/{id}/image?size=full" alt={t('image.enlarged', { title })} onerror={() => (failed = true)} />
  {/if}
</div>
