<script lang="ts">
  import Icon from './Icon.svelte'
  import { app } from '../lib/state.svelte'
  import { t as tr } from '../lib/i18n.svelte'
</script>

<div class="toasts" role="status" aria-live="polite">
  {#each app.toasts as t (t.id)}
    <div class="toast">
      <Icon name={t.kind === 'bad' ? 'alert' : 'check'} size={16} sw={2} />
      <span>{t.text}</span>
      {#if t.action}<button class="link" onclick={() => { t.action!.run(); app.toasts = app.toasts.filter((x) => x.id !== t.id) }}>{t.action.label}</button>{/if}
      {#if t.sticky}<button class="icon-btn" style="width:28px;height:28px" aria-label={tr('common.close')} onclick={() => (app.toasts = app.toasts.filter((x) => x.id !== t.id))}><Icon name="close" size={14} /></button>{/if}
    </div>
  {/each}
</div>
