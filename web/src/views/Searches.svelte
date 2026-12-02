<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Modal from '../components/Modal.svelte'
  import { del, get, post, put } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { codeName, refreshSaved, toast, typeLabel } from '../lib/state.svelte'
  import { size, whenText } from '../lib/format'
  import { fromSaved, run } from '../lib/browse.svelte'
  import { navigate } from '../lib/router.svelte'
  import { ui } from '../lib/ui.svelte'
  import type { SavedSearch } from '../lib/types'

  let list = $state<SavedSearch[] | null>(null)
  let err = $state<unknown>(null)
  async function load() {
    try {
      list = (await get<{ searches: SavedSearch[] }>('/searches')).searches
    } catch (e) {
      err = e
    }
  }
  void load()

  function summary(s: SavedSearch): string[] {
    const p = s.params, out: string[] = []
    ;(p.types || []).forEach((k) => out.push(typeLabel(k)))
    const cat = p.types?.length ? +p.types[0][0] : 0
    ;(p.subcats || []).forEach((c) => out.push(codeName(cat, c)))
    if (p.min_size) out.push('≥ ' + size(p.min_size))
    if (p.max_size) out.push('≤ ' + size(p.max_size))
    if (p.max_age_days) out.push(t('saved.max_age', { count: p.max_age_days }))
    if (p.fields?.length) out.push(t('search.in', { fields: p.fields.map((f) => t('search.fields.' + f)).join(', ') }))
    if (p.verified) out.push(t('browse.only_verified'))
    return out
  }
  function open(s: SavedSearch) {
    fromSaved(s.params, s.query)
    navigate('/browse')
    void run()
    void post(`/searches/${s.id}/seen`).then(() => refreshSaved())
  }
  function remove(s: SavedSearch) {
    ui.dialog = { kind: 'confirm', title: t('saved.delete_title', { name: s.name }), text: t('saved.delete_text'), confirm: t('common.delete'), danger: true, run: async () => { await del('/searches/' + s.id); await load(); void refreshSaved(); toast(t('saved.deleted')) } }
  }
  let editing = $state<SavedSearch | null>(null)
  let eName = $state(''), eQuery = $state('')
  function edit(s: SavedSearch) {
    editing = s
    eName = s.name
    eQuery = s.query
  }
  async function saveEdit(e: SubmitEvent) {
    e.preventDefault()
    if (!editing) return
    try {
      await put('/searches/' + editing.id, { name: eName.trim() || editing.name, query: eQuery.trim(), params: editing.params })
      editing = null
      await load()
      toast(t('saved.updated'))
    } catch (er) {
      toast(errText(er), { kind: 'bad' })
    }
  }
  async function move(i: number, d: number) {
    if (!list) return
    const j = i + d
    if (j < 0 || j >= list.length) return
    const l = [...list]
    ;[l[i], l[j]] = [l[j], l[i]]
    list = l
    await put('/searches/order', { ids: l.map((x) => x.id) }).catch((e) => toast(errText(e), { kind: 'bad' }))
  }
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('saved.title')}</h1><p class="sub">{t('saved.intro')}</p></div><a class="btn btn-primary" href="/browse"><Icon name="plus" size={16} sw={2} />{t('saved.new_search')}</a></div>
{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !list}<div class="skel" style="height:200px"></div>
{:else if !list.length}
  <div class="card empty"><div class="ic"><Icon name="bookmark" size={22} /></div><p class="h2">{t('saved.empty')}</p><p class="sub">{t('saved.empty_text')}</p><a class="btn" href="/browse">{t('nav.browse')}</a></div>
{:else}
  <div class="card">
    {#each list as s, i (s.id)}
      <div class="setrow" style="grid-template-columns:minmax(0,1fr) auto"><div class="stack g8">
        <div class="row-flex"><span class="t" style="font-size:15px">{s.name}</span>{#if s.new_count}<span class="pill pill-accent tab">{t('saved.new', { count: s.new_count })}</span>{/if}</div>
        <div class="chips">{#if s.query}<span class="pill mono" style="font-size:12px">{s.query}</span>{/if}{#each summary(s) as x, k (k)}<span class="pill">{x}</span>{/each}</div>
        <span class="hint">{t('saved.last_run', { when: whenText(s.last_run) })}</span></div>
        <div class="row-flex" style="gap:6px">
          <button class="icon-btn" onclick={() => move(i, -1)} disabled={i === 0} aria-label={t('saved.up')}><Icon name="chevL" size={16} style="transform:rotate(90deg)" /></button>
          <button class="icon-btn" onclick={() => move(i, 1)} disabled={i === list.length - 1} aria-label={t('saved.down')}><Icon name="chevR" size={16} style="transform:rotate(90deg)" /></button>
          <button class="btn btn-sm" onclick={() => open(s)}><Icon name="search" size={14} />{t('saved.run')}</button>
          <button class="icon-btn" onclick={() => edit(s)} aria-label={t('common.edit')}><Icon name="pencil" size={16} /></button>
          <button class="icon-btn" onclick={() => remove(s)} aria-label={t('common.delete')}><Icon name="trash" size={16} /></button>
        </div>
      </div>
    {/each}
  </div>
{/if}

{#if editing}
  <Modal onclose={() => (editing = null)} label={t('saved.edit')}>
    <form class="stack g16" onsubmit={saveEdit}>
      <h2 class="h2">{t('saved.edit')}</h2>
      <div class="field"><label for="en">{t('saved.name')}</label><input class="input" id="en" bind:value={eName} /></div>
      <div class="field"><label for="eq">{t('saved.query')}</label><input class="input mono" id="eq" bind:value={eQuery} placeholder={t('saved.query_ph')} /></div>
      <div class="stack g8"><span class="flabel">{t('saved.filters')}</span><div class="chips">{#each summary(editing) as x, k (k)}<span class="pill">{x}</span>{:else}<span class="hint">{t('common.none')}</span>{/each}</div>
        <button type="button" class="link" style="align-self:flex-start;font-size:13px" onclick={() => { const s = editing!; editing = null; open(s) }}>{t('saved.adjust')}</button></div>
      <div class="dfoot"><button type="button" class="btn" onclick={() => (editing = null)}>{t('common.cancel')}</button><button class="btn btn-primary">{t('common.save')}</button></div>
    </form>
  </Modal>
{/if}
