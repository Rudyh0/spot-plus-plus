<script lang="ts">
  import Icon from './Icon.svelte'
  import { app } from '../lib/state.svelte'
</script>

<div class="toasts" role="status" aria-live="polite">
  {#each app.toasts as t (t.id)}
    <div class="toast">
      <Icon name={t.kind === 'bad' ? 'alert' : 'check'} size={16} sw={2} />
      <span>{t.text}</span>
      {#if t.action}<button class="link" onclick={() => { t.action!.run(); app.toasts = app.toasts.filter((x) => x.id !== t.id) }}>{t.action.label}</button>{/if}
    </div>
  {/each}
</div>
