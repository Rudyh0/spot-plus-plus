<script lang="ts">
  import { ICONS } from '../lib/icons'
  let { name, size = 18, sw = 1.8, class: cls = '', style = '' }: { name: string; size?: number; sw?: number; class?: string; style?: string } = $props()
  const p = $derived(ICONS[name] || ICONS.info)
  const fill = $derived(p.startsWith('fill:'))
</script>

{#if fill}
  <svg class={cls} {style} width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">{@html p.slice(5)}</svg>
{:else}
  <svg class={cls} {style} width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={sw} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">{@html p}</svg>
{/if}
