<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import { del, get, post } from '../lib/api'
  import { errText, num, t } from '../lib/i18n.svelte'
  import { toast } from '../lib/state.svelte'
  import { dateOnly, whenText } from '../lib/format'
  import { copy, ui } from '../lib/ui.svelte'

  let info = $state<{ key: { hint: string; created_at: number; last_used: number } | null; base_url: string } | null>(null)
  let newKey = $state('')
  let log = $state<{ at: number; client: string; function: string; query: string; results: number; ms: number }[]>([])
  async function load() {
    try {
      info = await get('/me/apikey')
      log = (await get<{ entries: typeof log }>('/arr/log')).entries
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  void load()

  function regen() {
    ui.dialog = {
      kind: 'confirm', title: info?.key ? t('arr.regen_title') : t('arr.create_title'), text: info?.key ? t('arr.regen_text') : t('arr.create_text'), confirm: info?.key ? t('arr.regen') : t('arr.create'),
      run: async () => { const r = await post<{ api_key: string }>('/me/apikey'); newKey = r.api_key; await load(); toast(t('arr.created')) },
    }
  }
  function revoke() {
    ui.dialog = { kind: 'confirm', title: t('arr.revoke_title'), text: t('arr.regen_text'), confirm: t('arr.revoke'), danger: true, run: async () => { await del('/me/apikey'); newKey = ''; await load() } }
  }

  const tests: [string, Record<string, string>][] = [
    ['t=caps', { t: 'caps' }],
    ['t=search&q=…', { t: 'search', q: '' }],
    ['t=movie&imdbid=…', { t: 'movie', imdbid: '' }],
    ['t=tvsearch&tvdbid=…&season=…', { t: 'tvsearch', tvdbid: '', season: '' }],
  ]
  let ti = $state(0)
  let tparams = $state<Record<string, string>>({ ...tests[0][1] })
  let out = $state('')
  let outMeta = $state('')
  let running = $state(false)
  async function runTest() {
    running = true
    out = ''
    try {
      const r = await post<{ body: string; ms: number; items: number }>('/arr/test', { params: tparams })
      out = r.body
      outMeta = tparams.t === 'caps' ? t('arr.test_caps', { ms: r.ms }) : t('arr.test_result', { count: r.items, ms: r.ms })
      log = (await get<{ entries: typeof log }>('/arr/log')).entries
    } catch (e) {
      out = errText(e)
      outMeta = ''
    } finally {
      running = false
    }
  }
  const mapping: [string, string, string][] = [
    ['map.movie', 'map.uhd', '2045 Movies/UHD'], ['map.movie', 'map.hd', '2040 Movies/HD'], ['map.movie', 'map.sd', '2030 Movies/SD'],
    ['map.series', 'map.series_q', '5045 / 5040 / 5030'], ['map.book', 'map.ebook', '7020 Books/EBook'], ['map.album', 'map.lossless', '3040 Audio/Lossless'],
    ['map.album', 'map.mp3', '3010 Audio/MP3'], ['map.audiobook', '—', '3030 Audio/Audiobook'], ['map.erotica', 'map.any', '6000 XXX'],
    ['map.games', 'map.pc', '4050 PC/Games'], ['map.games', 'map.console', '1000 Console'], ['map.apps', '—', '4000 PC'],
  ]
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('arr.title')}</h1><p class="sub">{t('arr.intro')}</p></div><a class="btn" href="/help/prowlarr"><Icon name="help" size={16} />{t('arr.manual')}</a></div>
<div class="grid2" style="gap:24px;align-items:start">
  <div class="stack g24">
    <section class="card pad stack g16"><h2 class="h3">{t('arr.connection')}</h2>
      <div class="field"><span class="flabel">URL</span><div class="row-flex" style="flex-wrap:nowrap"><input class="input mono" readonly value={info?.base_url || ''} /><button class="btn" onclick={() => copy(info?.base_url || '')} aria-label={t('common.copy')}><Icon name="copy" size={16} /></button></div><span class="hint">{@html t('arr.path_hint')}</span></div>
      <div class="field"><span class="flabel">{t('arr.your_key')}</span>
        {#if newKey}
          <div class="row-flex" style="flex-wrap:nowrap"><input class="input mono" readonly value={newKey} /><button class="btn" onclick={() => copy(newKey)} aria-label={t('common.copy')}><Icon name="copy" size={16} /></button></div>
          <div class="callout acc"><Icon name="info" size={18} /><span style="font-size:13px">{t('arr.shown_once')}</span></div>
        {:else if info?.key}
          <div class="row-flex" style="flex-wrap:nowrap"><input class="input mono" readonly value={info.key.hint} /></div>
        {:else}<p class="hint">{t('arr.no_key')}</p>{/if}
        <div class="spread"><span class="hint">{info?.key ? t('arr.key_meta', { created: dateOnly(info.key.created_at), used: info.key.last_used ? whenText(info.key.last_used) : t('arr.never') }) : ''}</span>
          <div class="row-flex">{#if info?.key}<button class="link" style="font-size:13px" onclick={revoke}>{t('arr.revoke')}</button>{/if}<button class="link" style="font-size:13px" onclick={regen}>{info?.key ? t('arr.regen') : t('arr.create')}</button></div></div>
      </div>
      <div class="callout acc"><Icon name="info" size={18} /><span style="font-size:13px">{@html t('arr.tip')}</span></div>
    </section>
    <section class="card"><div class="chead"><h2 class="h3">{t('arr.functions')}</h2><span class="pill pill-ok">Newznab</span></div><table class="tbl"><tbody>
      {#each [['caps', 'caps'], ['search', 'search'], ['tvsearch', 'tvsearch'], ['movie', 'movie'], ['music', 'music'], ['book', 'book'], ['details, get', 'get']] as [a, b] (a)}<tr><td class="mono" style="width:120px">t={a}</td><td class="hint">{t('arr.fn.' + b)}</td></tr>{/each}
    </tbody></table></section>
  </div>
  <div class="stack g24">
    <section class="card pad stack g12"><h2 class="h3">{t('arr.test')}</h2>
      <div class="row-flex" style="flex-wrap:nowrap"><select class="input mono" style="font-size:13px" bind:value={ti} onchange={() => (tparams = { ...tests[ti][1] })}>{#each tests as [l], i (i)}<option value={i}>{l}</option>{/each}</select><button class="btn btn-primary" onclick={runTest} disabled={running}>{t('arr.run')}</button></div>
      {#if Object.keys(tparams).length > 1}<div class="grid2">{#each Object.keys(tparams).filter((k) => k !== 't') as k (k)}<div class="field"><label for={'tp' + k} class="mono" style="font-size:12px">{k}</label><input class="input mono" id={'tp' + k} bind:value={tparams[k]} /></div>{/each}</div>{/if}
      <div class="code pre-out" style="min-height:120px">{out || t('arr.test_hint')}</div>
      {#if outMeta}<span class="hint" style="color:var(--success)">{outMeta}</span>{/if}
    </section>
    <section class="card"><div class="chead"><h2 class="h3">{t('arr.recent')}</h2><span class="hint">{t('arr.recent_hint')}</span></div>
      <div style="overflow:auto"><table class="tbl"><tbody>
        {#each log as r, i (i)}<tr><td class="tab hint" style="white-space:nowrap">{whenText(r.at)}</td><td><b style="color:var(--text);font-weight:500">{r.client.split('/')[0] || '?'}</b></td><td class="mono" style="font-size:12px">t={r.function}{r.query ? ' · ' + r.query : ''}</td><td class="hint" style="white-space:nowrap">{t('arr.results', { count: r.results })}</td><td class="r tab hint" style="white-space:nowrap">{num(r.ms)} ms</td></tr>
        {:else}<tr><td class="hint">{t('arr.no_requests')}</td></tr>{/each}
      </tbody></table></div></section>
  </div>
</div>
<section class="card" style="margin-top:24px;overflow:auto"><div class="chead"><h2 class="h3">{t('arr.mapping')}</h2><span class="hint">{t('arr.mapping_hint')}</span></div><table class="tbl tstack"><thead><tr><th>Spotnet</th><th>{t('arr.condition')}</th><th>Newznab</th></tr></thead><tbody>
  {#each mapping as [a, b, c], i (i)}<tr><td>{t('arr.' + a)}</td><td class="hint">{b === '—' ? '—' : t('arr.' + b)}</td><td class="mono" style="font-size:12.5px">{c}</td></tr>{/each}
</tbody></table></section>
