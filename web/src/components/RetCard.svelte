<script lang="ts">
  // Retrieve status in the sidebar: honest state of the last update.
  import Icon from './Icon.svelte'
  import { post } from '../lib/api'
  import { errText, t, num, has } from '../lib/i18n.svelte'
  import { app, can, refreshRetrieve, toast } from '../lib/state.svelte'
  import { clock } from '../lib/format'

  const upd = $derived(app.retrieve.update)
  const back = $derived(app.retrieve.backfill)
  const running = $derived(upd?.status === 'running' || upd?.status === 'queued')
  const failed = $derived(!running && upd?.status === 'failed')
  let busy = $state(false)

  // A fallback for missed live updates (for example after a sleeping laptop).
  $effect(() => {
    const iv = setInterval(() => void refreshRetrieve(), running ? 5000 : 60000)
    return () => clearInterval(iv)
  })

  async function run() {
    busy = true
    try {
      await post('/retrieve/run')
      toast(t('retrieve.started'))
      await refreshRetrieve()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      busy = false
    }
  }
  const errLabel = (code: string) => (has('retrieve.errors.' + code) ? t('retrieve.errors.' + code) : t('retrieve.errors.internal'))
</script>

{#if running && upd}
  <div class="rcard" role="status">
    <div class="top"><span class="dot run"></span><span class="lbl">{t('retrieve.card.running')}</span><span class="tab muted" style="margin-left:auto;font-weight:500">{upd.spots ? '+' + num(upd.spots) : ''}</span></div>
    <div class="bar {upd.percent < 0 ? 'indet' : ''}"><span style="width:{Math.max(0, upd.percent)}%"></span></div>
    <div class="meta">{t('retrieve.card.started_at', { time: clock(upd.started_at), conns: upd.conns })}</div>
  </div>
{:else if failed && upd}
  <div class="rcard" style="border-color:color-mix(in srgb,var(--danger) 40%,var(--border))">
    <div class="top"><span class="dot bad"></span><span class="lbl">{t('retrieve.card.failed')}</span></div>
    <div class="meta">{clock(upd.finished_at)} · {errLabel(upd.error_code)}{app.lastSuccess ? ' · ' + t('retrieve.card.last_ok', { time: clock(app.lastSuccess) }) : ''}</div>
    {#if can('view')}
      <div class="row-flex">
        <button class="btn btn-sm" onclick={run} disabled={busy}><Icon name="refresh" size={15} /><span class="lbl">{t('retrieve.card.retry')}</span></button>
        {#if app.user?.admin}<a class="link" style="font-size:13px" href="/settings/retrieve">{t('common.details')}</a>{/if}
      </div>
    {/if}
  </div>
{:else}
  <div class="rcard">
    <div class="top"><span class="dot {app.lastSuccess ? 'ok' : ''}"></span><span class="lbl">{app.lastSuccess ? t('retrieve.card.last', { time: clock(app.lastSuccess) }) : t('retrieve.card.none')}</span></div>
    <div class="meta">
      {#if app.lastSuccess}{t('retrieve.card.added', { count: app.lastSuccessSpots })}{/if}
      {#if app.nextRun}{app.lastSuccess ? ' · ' : ''}{t('retrieve.card.next', { time: clock(app.nextRun) })}{:else if app.boot?.setup_complete}{app.lastSuccess ? ' · ' : ''}{t('retrieve.card.manual')}{/if}
      {#if back?.status === 'running'}<br />{t('retrieve.card.backfill', { percent: Math.max(0, back.percent) })}{/if}
    </div>
    {#if can('view')}<button class="btn btn-sm" onclick={run} disabled={busy} title={t('retrieve.card.now')}><Icon name="refresh" size={15} /><span class="lbl">{t('retrieve.card.now')}</span></button>{/if}
  </div>
{/if}
