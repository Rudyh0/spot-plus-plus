<script lang="ts">
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'
  import { get, post, put } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { app, toast } from '../lib/state.svelte'
  import { ui, closeDialog, sendDownload, clientName, arrTarget, type ArrCandidate } from '../lib/ui.svelte'

  const d = $derived(ui.dialog)

  // Download (incognito or "always ask for a name").
  let rename = $state(false)
  let dlName = $state('')
  let dlCat = $state('')
  $effect(() => {
    if (d?.kind === 'download') {
      rename = false
      dlName = d.spot.release || d.spot.title
      dlCat = ''
    }
  })

  // Choosing the film or series for Radarr or Sonarr.
  let pickTerm = $state('')
  let pickList = $state<ArrCandidate[]>([])
  let picked = $state(0)
  let pickBusy = $state(false)
  let pickErr = $state('')
  $effect(() => {
    if (d?.kind === 'arrpick') {
      pickTerm = d.term
      pickList = d.candidates
      picked = 0
      pickErr = ''
    }
  })
  const arrApp = $derived(d?.kind === 'arrpick' && d.app === 'sonarr' ? 'Sonarr' : 'Radarr')
  async function pickSearch(e?: Event) {
    e?.preventDefault()
    if (d?.kind !== 'arrpick' || !pickTerm.trim()) return
    pickBusy = true
    pickErr = ''
    try {
      const r = await get<{ candidates: ArrCandidate[] }>(`/arr/search?app=${d.app}&term=${encodeURIComponent(pickTerm.trim())}`)
      pickList = r.candidates
      picked = 0
    } catch (err) {
      pickErr = errText(err)
    } finally {
      pickBusy = false
    }
  }
  function pickSend(noArr: boolean) {
    if (d?.kind !== 'arrpick') return
    const { spot, name, category } = d
    const pick = picked
    closeDialog()
    void sendDownload(spot, name, category, noArr ? { noArr: true } : { pick })
  }

  // Password.
  let p1 = $state(''), p2 = $state(''), p3 = $state(''), pwErr = $state(''), pwBusy = $state(false)
  async function savePassword() {
    pwErr = ''
    if (p2.length < 12) return (pwErr = t('errors.weak_password', { min: 12 }))
    if (p2 !== p3) return (pwErr = t('setup.admin.mismatch'))
    pwBusy = true
    try {
      const r = await put<{ ended_sessions: number }>('/me/password', { current: p1, new: p2 })
      closeDialog()
      p1 = p2 = p3 = ''
      toast(t('password.changed', { count: r.ended_sessions }))
    } catch (e) {
      pwErr = errText(e)
    } finally {
      pwBusy = false
    }
  }

  // Report.
  let reason = $state('spam')
  let reportBusy = $state(false)
  async function sendReport() {
    if (d?.kind !== 'report') return
    reportBusy = true
    try {
      await post(`/spots/${d.spot.id}/report`, { reason: t('report.reasons.' + reason) })
      closeDialog()
      toast(t('report.sent'))
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      reportBusy = false
    }
  }

  let confirmBusy = $state(false)
  async function doConfirm() {
    if (d?.kind !== 'confirm') return
    confirmBusy = true
    try {
      await d.run()
      closeDialog()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      confirmBusy = false
    }
  }

  const shortcuts = $derived([
    ['/', t('shortcuts.search')], ['j k', t('shortcuts.next_prev')], ['Enter', t('shortcuts.open')], [t('shortcuts.space'), t('shortcuts.preview')],
    ['d', t('shortcuts.download')], ['f', t('shortcuts.favorite')], ['g o', t('shortcuts.go_overview')], ['g b', t('shortcuts.go_browse')],
    ['g z', t('shortcuts.go_searches')], ['g d', t('shortcuts.go_downloads')], ['Shift I', t('shortcuts.incognito')], ['Esc', t('shortcuts.close')], ['?', t('shortcuts.this')],
  ])
</script>

{#if d}
  <Modal onclose={closeDialog} label={d.kind}>
    {#if d.kind === 'download'}
      <div class="stack g16">
        <div class="row-flex"><Icon name={app.incognito ? 'incog' : 'download'} size={20} /><h2 class="h2">{app.incognito ? t('download.incognito_title') : t('download.title')}</h2></div>
        <p class="sub">{app.incognito ? t('download.incognito_text', { client: clientName() }) : t('download.ask_text', { client: clientName() })}</p>
        <div class="stack g8">
          <label class="check"><input type="radio" name="rn" checked={!rename} onchange={() => (rename = false)} /> {t('download.keep_name')}</label>
          <label class="check"><input type="radio" name="rn" checked={rename} onchange={() => (rename = true)} /> {t('download.rename')}</label>
        </div>
        <div class="field"><label for="rnname">{t('download.name')}</label><input class="input mono" id="rnname" bind:value={dlName} disabled={!rename} /></div>
        {#if app.boot?.client_categories?.length}
          <div class="field"><label for="rncat">{t('download.category')}</label>
            <select class="input" id="rncat" bind:value={dlCat}><option value="">{t('download.category_auto')}</option>{#each app.boot.client_categories as c (c)}<option value={c}>{c}</option>{/each}</select></div>
        {/if}
        {#if arrTarget(d.spot)}
          {@const target = arrTarget(d.spot) === 'sonarr' ? 'Sonarr' : 'Radarr'}
          <label class="check"><input type="checkbox" checked={ui.arrOn[d.spot.id] ?? true} onchange={(e) => (ui.arrOn[d.spot.id] = e.currentTarget.checked)} /> {t('arrlink.toggle', { app: target })}</label>
        {/if}
        {#if app.incognito}<div class="callout"><Icon name="info" size={18} /><span style="font-size:13px">{t('download.incognito_note', { client: clientName() })}</span></div>{/if}
        <div class="dfoot"><button class="btn" onclick={closeDialog}>{t('common.cancel')}</button>
          <button class="btn btn-primary" onclick={() => { const s = d.spot; closeDialog(); void sendDownload(s, rename ? dlName.trim() : '', dlCat) }}><Icon name="download" size={16} />{t('download.send')}</button></div>
      </div>
    {:else if d.kind === 'arrpick'}
      <div class="stack g16">
        <div class="stack g4"><h2 class="h2">{t(d.app === 'sonarr' ? 'arrpick.title_series' : 'arrpick.title_movie')}</h2>
          <p class="sub">{t('arrpick.text', { app: arrApp, name: d.term })}</p>
          <p class="hint mono" style="word-break:break-all">{d.spot.title}</p></div>
        <form class="row-flex" style="flex-wrap:nowrap" onsubmit={pickSearch}>
          <input class="input" bind:value={pickTerm} aria-label={t('arrpick.search', { app: arrApp })} placeholder={t('arrpick.search', { app: arrApp })} style="flex:1;min-width:0" />
          <button class="btn" type="submit" disabled={pickBusy || !pickTerm.trim()}><Icon name="search" size={16} />{t('arrpick.search_btn')}</button>
        </form>
        {#if pickErr}<div class="callout bad" role="alert"><Icon name="alert" size={18} /><span>{pickErr}</span></div>{/if}
        <div class="picklist" role="radiogroup" aria-label={t(d.app === 'sonarr' ? 'arrpick.title_series' : 'arrpick.title_movie')}>
          {#each pickList as c (c.id)}
            <div class="pickitem" class:on={picked === c.id}>
              <label class="check" style="align-items:flex-start;gap:10px;flex:1;min-width:0;cursor:pointer">
                <input type="radio" name="arrpick" checked={picked === c.id} onchange={() => (picked = c.id)} style="margin-top:3px" />
                <span class="pickcover" aria-hidden="true">{#if c.poster}<img src={'/api/v1/arr/poster?u=' + encodeURIComponent(c.poster)} alt="" loading="lazy" onerror={(e) => ((e.currentTarget as HTMLImageElement).style.display = 'none')} />{/if}<Icon name={d.app === 'sonarr' ? 'tv' : 'film'} size={18} /></span>
                <span class="stack g4" style="min-width:0">
                  <span class="t">{c.title}{c.year ? ` (${c.year})` : ''}{#if c.in_library} <span class="pill pill-ok">{t('arrpick.in_library', { app: arrApp })}</span>{/if}</span>
                  {#if c.overview}<span class="d">{c.overview}</span>{/if}
                </span>
              </label>
              {#if c.link}<a class="link" href={c.link} target="_blank" rel="noopener noreferrer nofollow" style="font-size:12.5px;white-space:nowrap;display:inline-flex;align-items:center;gap:3px">{d.app === 'sonarr' ? 'TVDB' : 'TMDB'} <Icon name="ext" size={12} /></a>{/if}
            </div>
          {:else}
            <p class="hint" style="padding:8px 2px">{pickBusy ? t('arrpick.searching') : t('arrpick.none', { app: arrApp })}</p>
          {/each}
        </div>
        <div class="dfoot" style="flex-wrap:wrap;gap:8px">
          <button class="btn btn-ghost" onclick={() => pickSend(true)}>{t('arrpick.without', { app: arrApp })}</button>
          <button class="btn btn-primary" disabled={!picked} onclick={() => pickSend(false)}><Icon name="download" size={16} />{t('arrpick.add', { app: arrApp })}</button>
        </div>
      </div>
    {:else if d.kind === 'password'}
      <form class="stack g16" onsubmit={(e) => { e.preventDefault(); void savePassword() }}>
        <h2 class="h2">{t('password.title')}</h2>
        <div class="field"><label for="p1">{t('password.current')}</label><input class="input" id="p1" type="password" autocomplete="current-password" bind:value={p1} /></div>
        <div class="field"><label for="p2">{t('password.new')}</label><input class="input" id="p2" type="password" autocomplete="new-password" bind:value={p2} /><span class="hint">{t('password.hint')}</span></div>
        <div class="field"><label for="p3">{t('password.repeat')}</label><input class="input" id="p3" type="password" autocomplete="new-password" bind:value={p3} /></div>
        {#if pwErr}<div class="callout bad"><Icon name="alert" size={18} /><span>{pwErr}</span></div>{/if}
        <div class="dfoot"><button type="button" class="btn" onclick={closeDialog}>{t('common.cancel')}</button><button class="btn btn-primary" disabled={pwBusy}>{t('common.save')}</button></div>
      </form>
    {:else if d.kind === 'shortcuts'}
      <div class="stack g16">
        <div class="spread"><h2 class="h2">{t('shortcuts.title')}</h2><button class="icon-btn" onclick={closeDialog} aria-label={t('common.close')}><Icon name="close" /></button></div>
        <div class="stack">
          {#each shortcuts as [k, l] (k)}
            <div class="spread" style="padding:9px 0;border-bottom:1px solid var(--divider)"><span style="font-size:14px">{l}</span><span class="row-flex" style="gap:4px">{#each k.split(' ') as x, i (i)}<span class="kbd">{x}</span>{/each}</span></div>
          {/each}
        </div>
        <p class="hint">{t('shortcuts.hint')}</p>
      </div>
    {:else if d.kind === 'incognito'}
      <div class="stack g16">
        <div class="spread"><h2 class="h2">{t('incognito.info_title')}</h2><button class="icon-btn" onclick={closeDialog} aria-label={t('common.close')}><Icon name="close" /></button></div>
        <p class="sub">{t('incognito.info_intro')}</p>
        <div class="stack g8"><p class="h3">{t('incognito.info_not')}</p><ul class="sub" style="margin:0;padding-left:18px"><li>{t('incognito.not1')}</li><li>{t('incognito.not2')}</li><li>{t('incognito.not3')}</li><li>{t('incognito.not4')}</li></ul></div>
        <div class="stack g8"><p class="h3">{t('incognito.info_yes')}</p><ul class="sub" style="margin:0;padding-left:18px"><li>{t('incognito.yes1')}</li><li>{t('incognito.yes2')}</li><li>{t('incognito.yes3')}</li><li>{t('incognito.yes4')}</li></ul></div>
      </div>
    {:else if d.kind === 'syntax'}
      <div class="stack g16">
        <div class="spread"><h2 class="h2">{t('syntax.title')}</h2><button class="icon-btn" onclick={closeDialog} aria-label={t('common.close')}><Icon name="close" /></button></div>
        <p class="sub">{t('syntax.intro')}</p>
        <table class="tbl"><tbody>
          {#each [['blender 2160p', 'all'], ['"nl ondertitels"', 'phrase'], ['-cam', 'not'], ['poster:Teemong', 'poster'], ['cat:series', 'cat'], ['>4gb  <700mb', 'size']] as [a, b] (a)}
            <tr><td class="mono" style="white-space:nowrap">{a}</td><td>{t('syntax.' + b)}</td></tr>
          {/each}
        </tbody></table>
        <p class="hint">{t('syntax.fields_hint')}</p>
      </div>
    {:else if d.kind === 'report'}
      <div class="stack g16">
        <h2 class="h2">{t('report.title')}</h2>
        <p class="sub">{@html t('report.text')}</p>
        <div class="field"><label for="rr">{t('report.reason')}</label>
          <select class="input" id="rr" bind:value={reason}>{#each ['spam', 'category', 'broken', 'other'] as r (r)}<option value={r}>{t('report.reasons.' + r)}</option>{/each}</select></div>
        <div class="dfoot"><button class="btn" onclick={closeDialog}>{t('common.cancel')}</button><button class="btn btn-primary" onclick={sendReport} disabled={reportBusy}>{t('report.send')}</button></div>
      </div>
    {:else if d.kind === 'confirm'}
      <div class="stack g16">
        <h2 class="h2">{d.title}</h2>
        <p class="sub">{d.text}</p>
        <div class="dfoot"><button class="btn" onclick={closeDialog}>{t('common.cancel')}</button>
          <button class="btn btn-primary" style={d.danger ? 'background:var(--danger);border-color:var(--danger)' : ''} onclick={doConfirm} disabled={confirmBusy}>{d.confirm}</button></div>
      </div>
    {/if}
  </Modal>
{/if}
