<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import SpotRow from '../components/SpotRow.svelte'
  import Drawer from '../components/Drawer.svelte'
  import Modal from '../components/Modal.svelte'
  import { get, post, qs } from '../lib/api'
  import { errText, num, t } from '../lib/i18n.svelte'
  import { app, can, codeName, lang, pref, refreshSaved, setPrefs, toast, typeLabel } from '../lib/state.svelte'
  import { size } from '../lib/format'
  import { navigate } from '../lib/router.svelte'
  import { ui, startDownload, toggleFavorite } from '../lib/ui.svelte'
  import { activeFields, browse, catTypes, defaultFields, effectiveSort, emptyFilters, fromSaved, params, rememberQuery, run, saveFieldsAsDefault, toSaved } from '../lib/browse.svelte'
  import type { SavedSearch } from '../lib/types'

  let pop = $state('')
  let qInput: HTMLInputElement
  let showSug = $state(false)
  let sugIndex = $state(-1)
  let posterSug = $state<{ poster: string; spots: number; verified: boolean }[]>([])
  let saved = $state<SavedSearch[]>([])
  let typeCounts = $state<Record<string, number> | null>(null)
  let facetCounts = $state<Record<string, { code: string; count: number }[]>>({})
  let timer: ReturnType<typeof setTimeout>

  if (browse.total < 0 || !browse.list.length) void run()
  get<{ searches: SavedSearch[] }>('/searches').then((r) => (saved = r.searches)).catch(() => {})

  const FACETS = ['a', 'b', 'c', 'd']
  const SIZES: [string, number | null, number | null][] = [['any', null, null], ['s', null, 1 << 30], ['m', 1 << 30, 5 * (1 << 30)], ['l', 5 * (1 << 30), 15 * (1 << 30)], ['xl', 15 * (1 << 30), null]]
  const AGES = ['all', '24h', '7d', '30d', '1y']
  const SORTS = ['relevance', 'date', 'size', 'comments']
  const cat = $derived(browse.f.cat)
  const headCat = $derived(cat !== null ? app.catalog?.categories[cat] : null)

  function onInput() {
    browse.sel = 0
    showSug = true
    sugIndex = -1
    clearTimeout(timer)
    timer = setTimeout(() => {
      void run()
      void loadPosterSug()
    }, 180)
  }

  async function loadPosterSug() {
    const last = browse.q.trim().split(/\s+/).pop() || ''
    if (last.length < 2 || last.includes(':')) {
      posterSug = []
      return
    }
    try {
      posterSug = (await get<{ posters: typeof posterSug }>('/posters' + qs({ q: last }))).posters.slice(0, 4)
    } catch {
      posterSug = []
    }
  }

  const recent = $derived(pref('recent_searches', [] as string[]))
  const catSug = $derived.by(() => {
    const q = browse.q.trim().toLowerCase()
    if (!q || !app.catalog) return []
    const out: { key: string; label: string }[] = []
    app.catalog.categories.forEach((c) => {
      const keys = catTypes(c.id)
      keys.forEach((k) => {
        if (k === '0z3' && !can('adult')) return
        const label = k.length > 1 ? typeLabel(k) : lang(c)
        if (label.toLowerCase().startsWith(q)) out.push({ key: k, label: lang(c) + ' › ' + label })
      })
    })
    return out.slice(0, 4)
  })

  type Sug = { label: string; icon: string; run: () => void; extra?: string }
  const suggestions = $derived.by((): Sug[] => {
    if (!browse.q.trim()) {
      return [
        ...recent.map((r) => ({ label: r, icon: 'history', run: () => setQuery(r) })),
        ...saved.slice(0, 3).map((s) => ({ label: s.name, icon: 'bookmark', extra: s.new_count ? t('saved.new', { count: s.new_count }) : '', run: () => runSaved(s) })),
      ]
    }
    return [
      ...posterSug.map((p) => ({ label: 'poster:' + (p.poster.includes(' ') ? '"' + p.poster + '"' : p.poster), icon: 'users', extra: t('browse.poster_spots', { count: p.spots }), run: () => setQuery(browse.q.trim().split(/\s+/).slice(0, -1).concat('poster:' + (p.poster.includes(' ') ? '"' + p.poster + '"' : p.poster)).join(' ')) })),
      ...catSug.map((c) => ({ label: c.label, icon: 'browse', run: () => { browse.q = ''; setType(c.key) } })),
    ]
  })

  function setQuery(q: string) {
    browse.q = q
    showSug = false
    rememberQuery(q)
    void run()
  }

  function runSaved(s: SavedSearch) {
    showSug = false
    fromSaved(s.params, s.query)
    typeCounts = null
    facetCounts = {}
    void run()
    void post(`/searches/${s.id}/seen`).then(() => refreshSaved())
  }

  function qKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' && suggestions.length) {
      e.preventDefault()
      sugIndex = (sugIndex + 1) % suggestions.length
    } else if (e.key === 'ArrowUp' && suggestions.length) {
      e.preventDefault()
      sugIndex = sugIndex <= 0 ? suggestions.length - 1 : sugIndex - 1
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (sugIndex >= 0 && showSug && suggestions[sugIndex]) suggestions[sugIndex].run()
      else {
        rememberQuery(browse.q)
        showSug = false
        qInput.blur()
        void run()
      }
    }
  }

  function afterFilter(keepPop = false) {
    if (!keepPop) pop = ''
    typeCounts = null
    facetCounts = {}
    void run()
  }

  function setType(key: string | null) {
    if (key === null) {
      browse.f.cat = null
      browse.f.types = []
    } else {
      browse.f.cat = +key[0]
      browse.f.types = [key]
    }
    browse.f.subcats = []
    afterFilter()
  }

  async function openPop(k: string) {
    pop = pop === k ? '' : k
    if (pop === 'type' && !typeCounts) {
      try {
        typeCounts = (await get<{ counts: Record<string, number> }>('/spots/types' + qs(params()))).counts
      } catch {
        typeCounts = {}
      }
    }
    if (FACETS.includes(pop) && cat !== null && !facetCounts[pop]) {
      try {
        facetCounts[pop] = (await get<{ counts: { code: string; count: number }[] }>('/spots/facets' + qs({ ...params(), letter: pop }))).counts
      } catch {
        facetCounts[pop] = []
      }
    }
  }

  function toggleCode(code: string, on: boolean) {
    browse.f.subcats = on ? [...browse.f.subcats, code] : browse.f.subcats.filter((x) => x !== code)
    const keepPop = pop
    afterFilter(true)
    pop = keepPop
    if (FACETS.includes(pop)) {
      // Recount the other facets later; keep this one as is.
      const keep = facetCounts[pop]
      facetCounts = { [pop]: keep }
    }
  }

  const fieldLabel = (f: string) => t('search.fields.' + f)
  const fieldsSummary = $derived(activeFields().map(fieldLabel).join(', '))
  const fieldsCustom = $derived(browse.fields.length > 0 && browse.fields.join() !== defaultFields().join())

  function toggleField(f: string, on: boolean) {
    let list = [...activeFields()]
    list = on ? [...list, f] : list.filter((x) => x !== f)
    if (!list.length) list = ['title']
    browse.fields = list
    void run()
  }

  const chipList = $derived.by(() => {
    const f = browse.f
    const out: { label: string; remove: () => void }[] = []
    if (f.types.length === 1) out.push({ label: f.types[0].length > 1 ? typeLabel(f.types[0]) : lang(app.catalog!.categories[+f.types[0]]), remove: () => setType(null) })
    f.subcats.forEach((c) => out.push({ label: cat !== null ? codeName(cat, c) : c, remove: () => toggleCode(c, false) }))
    if (f.min !== null || f.max !== null) out.push({ label: sizeLabel(), remove: () => { f.min = f.max = null; afterFilter() } })
    if (f.age !== 'all') out.push({ label: t('browse.ages.' + f.age), remove: () => { f.age = 'all'; afterFilter() } })
    if (f.poster) out.push({ label: t('browse.poster_is', { name: f.poster }), remove: () => { f.poster = ''; afterFilter() } })
    if (f.verified) out.push({ label: t('browse.only_verified'), remove: () => { f.verified = false; afterFilter() } })
    if (f.unseen) out.push({ label: t('browse.only_unseen'), remove: () => { f.unseen = false; afterFilter() } })
    if (f.newOnly) out.push({ label: t('browse.only_new'), remove: () => { f.newOnly = false; afterFilter() } })
    return out
  })

  function sizeLabel() {
    const s = SIZES.find((x) => x[1] === browse.f.min && x[2] === browse.f.max)
    if (s) return t('browse.sizes.' + s[0])
    return [browse.f.min !== null ? '≥ ' + size(browse.f.min) : '', browse.f.max !== null ? '≤ ' + size(browse.f.max) : ''].join(' ').trim()
  }

  let minGB = $state(''), maxGB = $state('')
  function customSize() {
    const a = parseFloat(minGB.replace(',', '.')), b = parseFloat(maxGB.replace(',', '.'))
    browse.f.min = isNaN(a) ? null : Math.round(a * (1 << 30))
    browse.f.max = isNaN(b) ? null : Math.round(b * (1 << 30))
    afterFilter()
  }

  let posterIn = $state(browse.f.poster)
  let posterPop = $state<typeof posterSug>([])
  async function posterInput() {
    clearTimeout(timer)
    timer = setTimeout(async () => {
      posterPop = posterIn.trim().length >= 1 ? (await get<{ posters: typeof posterSug }>('/posters' + qs({ q: posterIn.trim() })).catch(() => ({ posters: [] }))).posters : []
    }, 200)
  }

  // Save search dialog.
  let saving = $state(false)
  let saveName = $state('')
  function openSave() {
    saveName = browse.q || (browse.f.types.length === 1 ? typeLabel(browse.f.types[0]) : t('saved.default_name'))
    saving = true
  }
  async function doSave() {
    try {
      await post('/searches', { name: saveName.trim() || t('saved.default_name'), query: browse.q, params: toSaved() })
      saving = false
      toast(t('saved.saved', { name: saveName }), { action: { label: t('common.view'), run: () => navigate('/searches') } })
      void refreshSaved()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }

  // Keyboard navigation in the list.
  function onKey(e: KeyboardEvent) {
    const el = e.target as HTMLElement
    if (['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || ui.dialog || ui.drawer || saving || e.metaKey || e.ctrlKey || e.altKey || !pref('shortcuts', true)) return
    const L = browse.list
    const cur = L[browse.sel]
    if (e.key === 'j' || e.key === 'ArrowDown') {
      e.preventDefault()
      browse.sel = Math.min(L.length - 1, browse.sel + 1)
      scrollSel()
    } else if (e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault()
      browse.sel = Math.max(0, browse.sel - 1)
      scrollSel()
    } else if (e.key === 'Enter' && cur) navigate('/spot/' + cur.id)
    else if (e.key === ' ' && cur) {
      e.preventDefault()
      ui.drawer = { kind: 'preview', id: cur.id }
    } else if (e.key === 'd' && cur) startDownload(cur)
    else if (e.key === 'f' && cur) void toggleFavorite(cur)
  }
  function scrollSel() {
    requestAnimationFrame(() => document.querySelector('.srow.sel')?.scrollIntoView({ block: 'nearest' }))
  }

  function docClick(e: MouseEvent) {
    const tgt = e.target as Element
    if (pop && !tgt.closest('.popwrap')) pop = ''
    if (showSug && !tgt.closest('#hero')) showSug = false
  }

  const density = $derived(pref('density', 'comfy'))
  let drawer = $state(false)
  let drawerCounts = $state<Record<string, number>>({})
  async function openDrawer() {
    pop = ''
    drawer = true
    drawerCounts = (await get<{ counts: Record<string, number> }>('/spots/types' + qs(params())).catch(() => ({ counts: {} }))).counts
    for (const l of FACETS) if (cat !== null) facetCounts[l] = (await get<{ counts: { code: string; count: number }[] }>('/spots/facets' + qs({ ...params(), letter: l })).catch(() => ({ counts: [] }))).counts
  }
  const resultsText = $derived(t('browse.results', { count: browse.total }) + (browse.q.trim() ? ' ' + t('browse.for', { q: browse.q.trim() }) : ''))
  const fieldOf = (l: string) => headCat?.fields.find((f) => f.letter === l)
</script>

<svelte:window onkeydown={onKey} />
<svelte:document onclick={docClick} />

{#snippet facetOptions(l: string, cls: string)}
  {@const counts = facetCounts[l]}
  {@const fld = fieldOf(l)}
  {#if cat === null}
    <p class="hint" style="padding:8px">{t('browse.choose_category')}</p>
  {:else if !counts}
    <p class="hint" style="padding:8px">{t('common.loading')}</p>
  {:else}
    {@const sel = new Set(browse.f.subcats)}
    {@const list = [...counts, ...browse.f.subcats.filter((c) => c[0] === l && !counts.some((x) => x.code === c)).map((c) => ({ code: c, count: 0 }))]}
    {#if !list.length}<p class="hint" style="padding:8px">{t('browse.no_values')}</p>{/if}
    <div class={cls}>
      {#each list as fc (fc.code)}
        {@const opt = fld?.options.find((o) => o.code === fc.code)}
        <label class="check"><input type="checkbox" checked={sel.has(fc.code)} onchange={(e) => toggleCode(fc.code, (e.target as HTMLInputElement).checked)} /><span>{opt ? lang(opt) : fc.code}</span><span class="c tab">{num(fc.count)}</span></label>
      {/each}
    </div>
  {/if}
{/snippet}

<div class="stack">
  <div class="searchhero popwrap" id="hero">
    <Icon name="search" size={20} class="lead" />
    <input id="hq" bind:this={qInput} type="search" enterkeyhint="search" placeholder={t('search.placeholder')} aria-label={t('search.label')} autocomplete="off" bind:value={browse.q} oninput={onInput} onfocus={() => (showSug = true)} onkeydown={qKey} />
    <div class="right">
      <div class="popwrap fieldsel" style="position:relative">
        <button class="btn btn-ghost btn-sm" onclick={() => { pop = pop === 'fields' ? '' : 'fields'; showSug = false }} aria-expanded={pop === 'fields'} title={t('search.fields_title')}>{t('search.in', { fields: fieldsSummary })}<Icon name="chevD" size={14} sw={2} /></button>
        {#if pop === 'fields'}
          <div class="fpop" role="dialog" aria-label={t('search.fields_title')}>
            <div class="mh" style="padding:8px 8px 4px;color:var(--muted);font-size:12px;font-weight:600">{t('search.fields_title')}</div>
            {#each app.catalog?.fields || [] as f (f)}
              <label class="check"><input type="checkbox" checked={activeFields().includes(f)} onchange={(e) => toggleField(f, (e.target as HTMLInputElement).checked)} />{fieldLabel(f)}</label>
            {/each}
            <p class="hint" style="padding:6px 8px">{t('search.fields_hint')}</p>
            <div class="row-flex" style="padding:4px 8px 8px">
              <button class="btn btn-sm" disabled={!fieldsCustom} onclick={() => { void saveFieldsAsDefault(); toast(t('search.fields_saved')) }}>{t('search.save_default')}</button>
              {#if browse.fields.length}<button class="link" style="font-size:13px" onclick={() => { browse.fields = []; void run() }}>{t('search.reset_fields')}</button>{/if}
            </div>
          </div>
        {/if}
      </div>
      <button class="btn btn-ghost btn-sm" onclick={() => (ui.dialog = { kind: 'syntax' })}>{t('syntax.button')}</button>
      {#if pref('shortcuts', true)}<span class="kbd" style="align-self:center">/</span>{/if}
    </div>
    {#if showSug && suggestions.length}
      <div class="suggest" role="listbox">
        {#if !browse.q.trim() && recent.length}<div class="mh">{t('search.recent')}</div>{/if}
        {#each suggestions as s, i (i)}
          {#if !browse.q.trim() && i === recent.length && saved.length}<div class="mh">{t('search.saved')}</div>{/if}
          <button class={i === sugIndex ? 'on' : ''} onclick={s.run} role="option" aria-selected={i === sugIndex}><Icon name={s.icon} size={16} />{s.label}{#if s.extra}<span class="r">{s.extra}</span>{/if}</button>
        {/each}
        <div class="spread" style="padding:8px 10px 4px;border-top:1px solid var(--divider);margin-top:6px"><span class="hint">{t('search.sug_hint')}</span></div>
      </div>
    {/if}
  </div>

  <div class="fbar" id="fbar">
    <div class="popwrap" style="position:relative">
      <button class="fpill {browse.f.types.length ? 'act' : ''}" onclick={() => openPop('type')} aria-expanded={pop === 'type'}>{browse.f.types.length === 1 ? (browse.f.types[0].length > 1 ? typeLabel(browse.f.types[0]) : lang(app.catalog!.categories[+browse.f.types[0]])) : t('browse.category')}<Icon name="chevD" size={14} sw={2} /></button>
      {#if pop === 'type'}
        <div class="fpop" role="dialog" aria-label={t('browse.category')}>
          {#each app.catalog?.categories || [] as c (c.id)}
            <div class="mh" style="padding:8px 8px 4px;color:var(--muted);font-size:12px;font-weight:600">{lang(c)}</div>
            {#each catTypes(c.id).filter((k) => k !== '0z3' || can('adult')) as k (k)}
              <label class="check"><input type="radio" name="ty" checked={browse.f.types.length === 1 && browse.f.types[0] === k} onchange={() => setType(k)} />{k.length > 1 ? typeLabel(k) : t('tree.all_platforms')}<span class="c tab">{typeCounts ? num(typeCounts[k] || 0) : ''}</span></label>
            {/each}
          {/each}
          <div style="padding:8px"><button class="link" onclick={() => setType(null)}>{t('browse.all_categories')}</button></div>
        </div>
      {/if}
    </div>
    {#each FACETS as l (l)}
      {@const n = browse.f.subcats.filter((c) => c[0] === l).length}
      <div class="popwrap" style="position:relative">
        <button class="fpill {n ? 'act' : ''}" onclick={() => openPop(l)} aria-expanded={pop === l} disabled={cat === null} title={cat === null ? t('browse.choose_category') : ''}>{fieldOf(l) ? lang(fieldOf(l)!) : t('browse.facet.' + l)}{#if n}<span class="n tab">{n}</span>{/if}<Icon name="chevD" size={14} sw={2} /></button>
        {#if pop === l}<div class="fpop" role="dialog">{@render facetOptions(l, '')}</div>{/if}
      </div>
    {/each}
    <div class="popwrap" style="position:relative">
      <button class="fpill {browse.f.min !== null || browse.f.max !== null ? 'act' : ''}" onclick={() => openPop('size')}>{browse.f.min !== null || browse.f.max !== null ? sizeLabel() : t('browse.size')}<Icon name="chevD" size={14} sw={2} /></button>
      {#if pop === 'size'}
        <div class="fpop">
          {#each SIZES as [id, mn, mx] (id)}<label class="check"><input type="radio" name="sz" checked={browse.f.min === mn && browse.f.max === mx} onchange={() => { browse.f.min = mn; browse.f.max = mx; afterFilter() }} />{t('browse.sizes.' + id)}</label>{/each}
          <div class="grid2" style="padding:8px;gap:8px"><div class="field"><label for="smin" style="font-size:12px">{t('browse.min_gb')}</label><input class="input" id="smin" inputmode="decimal" bind:value={minGB} /></div><div class="field"><label for="smax" style="font-size:12px">{t('browse.max_gb')}</label><input class="input" id="smax" inputmode="decimal" bind:value={maxGB} /></div></div>
          <div style="padding:0 8px 8px"><button class="btn btn-sm" onclick={customSize}>{t('common.apply')}</button></div>
        </div>
      {/if}
    </div>
    <div class="popwrap" style="position:relative">
      <button class="fpill {browse.f.age !== 'all' ? 'act' : ''}" onclick={() => openPop('age')}>{browse.f.age !== 'all' ? t('browse.ages.' + browse.f.age) : t('browse.date')}<Icon name="chevD" size={14} sw={2} /></button>
      {#if pop === 'age'}<div class="fpop">{#each AGES as a (a)}<label class="check"><input type="radio" name="ag" checked={browse.f.age === a} onchange={() => { browse.f.age = a; afterFilter() }} />{t('browse.ages.' + a)}</label>{/each}</div>{/if}
    </div>
    <div class="popwrap" style="position:relative">
      <button class="fpill {browse.f.poster ? 'act' : ''}" onclick={() => { posterIn = browse.f.poster; void openPop('poster') }}>{browse.f.poster ? t('browse.poster_is', { name: browse.f.poster }) : t('browse.poster')}<Icon name="chevD" size={14} sw={2} /></button>
      {#if pop === 'poster'}
        <div class="fpop">
          <form style="padding:4px 4px 8px" onsubmit={(e) => { e.preventDefault(); browse.f.poster = posterIn.trim(); afterFilter() }}><input class="input" placeholder={t('browse.poster_name')} bind:value={posterIn} oninput={posterInput} /></form>
          {#each posterPop as p (p.poster)}
            <button class="check" style="width:100%;border:0;background:none;text-align:left;padding:7px 8px;border-radius:8px" onclick={() => { browse.f.poster = p.poster; afterFilter() }}><span class="avatar" style="width:22px;height:22px;font-size:10px">{p.poster[0]}</span>{p.poster}{#if p.verified}<span style="color:var(--accent)"><Icon name="shield" size={14} /></span>{/if}<span class="c tab">{t('browse.poster_spots', { count: p.spots })}</span></button>
          {/each}
          {#if browse.f.poster}<div style="padding:8px"><button class="link" onclick={() => { browse.f.poster = ''; afterFilter() }}>{t('browse.any_poster')}</button></div>{/if}
        </div>
      {/if}
    </div>
    <button class="fpill" onclick={openDrawer}><Icon name="filter" size={15} />{t('browse.all_filters')}</button>
  </div>

  {#if chipList.length || browse.q}
    <div class="spread" style="margin-top:12px">
      <div class="chips">
        {#each chipList as c, i (i)}<span class="chip">{c.label}<button onclick={c.remove} aria-label={t('browse.remove_filter', { name: c.label })}><Icon name="close" size={13} sw={2} /></button></span>{/each}
        {#if chipList.length}<button class="link" style="font-size:13px;margin-left:4px" onclick={() => { browse.f = emptyFilters(); afterFilter() }}>{t('browse.clear_filters')}</button>{/if}
      </div>
      <button class="btn btn-sm" onclick={openSave}><Icon name="bookmark" size={15} />{t('saved.save')}</button>
    </div>
  {/if}

  <div class="rhead" id="rhead">
    <p class="sub">{#if browse.total >= 0}<b class="tab" style="color:var(--text)">{num(browse.total)}</b> {resultsText} <span class="muted tab">· {browse.ms} ms</span>{:else}&nbsp;{/if}</p>
    <div class="row-flex" style="gap:8px">
      <label class="sr" for="sortsel">{t('browse.sort')}</label>
      <select class="input" id="sortsel" style="height:34px;width:auto;font-size:13px" value={effectiveSort()} onchange={(e) => { browse.sort = (e.target as HTMLSelectElement).value; void run() }}>
        {#each SORTS as s (s)}<option value={s}>{t('browse.sorts.' + s)}</option>{/each}
      </select>
      <div class="seg" role="group" aria-label={t('browse.view')}>
        <button aria-pressed={density === 'comfy'} onclick={() => setPrefs({ density: 'comfy' })} title={t('settings.density_comfy')}><Icon name="rows" size={16} /></button>
        <button aria-pressed={density === 'dense'} onclick={() => setPrefs({ density: 'dense' })} title={t('settings.density_dense')}><Icon name="list" size={16} /></button>
      </div>
    </div>
  </div>

  <div id="results" class={density === 'dense' ? 'dense' : ''}>
    {#if browse.loading && !browse.list.length}
      <div class="results">{#each Array(6) as _, i (i)}<div class="srow" style="cursor:default"><div class="thumb skel"></div><div class="stack g8"><div class="skel" style="height:14px;width:60%"></div><div class="skel" style="height:11px;width:40%"></div></div><div class="skel" style="height:12px"></div><div class="skel" style="height:12px"></div><div></div><div></div></div>{/each}</div>
    {:else if browse.error}
      <div class="results"><div class="empty"><div class="ic"><Icon name="alert" size={22} /></div><p class="h2">{errText(browse.error)}</p><button class="btn" onclick={() => run()}>{t('common.retry')}</button></div></div>
    {:else if !browse.list.length}
      <div class="results"><div class="empty"><div class="ic"><Icon name="search" size={22} /></div>
        <p class="h2">{browse.q.trim() ? t('browse.empty_q', { q: browse.q.trim() }) : t('browse.empty_f')}</p>
        <p class="sub" style="max-width:52ch">{browse.q.trim() ? t('browse.empty_q_text', { fields: fieldsSummary.toLowerCase() }) : t('browse.empty_f_text')}</p>
        <div class="row-flex" style="justify-content:center">
          {#if browse.suggestion}<button class="btn" onclick={() => setQuery(browse.suggestion)}>{t('browse.did_you_mean', { q: browse.suggestion })}</button>{/if}
          {#if browse.q.trim() && activeFields().length < 6}<button class="btn" onclick={() => (pop = 'fields')}>{t('browse.more_fields')}</button>{/if}
          {#if chipList.length}<button class="btn" onclick={() => { browse.f = emptyFilters(); afterFilter() }}>{t('browse.clear_filters')}</button>{/if}
          <button class="btn btn-ghost" onclick={() => { browse.f = emptyFilters(); browse.q = ''; afterFilter() }}>{t('browse.clear_all')}</button>
        </div>
      </div></div>
    {:else}
      <div class="results" role="list">
        <div class="colhead"><span></span><span>{t('browse.col_spot')}</span><span class="r">{t('browse.col_size')}</span><span class="r">{t('browse.col_posted')}</span><span class="r"><Icon name="msg" size={13} /></span><span></span></div>
        {#each browse.list as s, i (s.id)}<SpotRow spot={s} terms={browse.terms} sel={i === browse.sel} onselect={() => (browse.sel = i)} />{/each}
      </div>
      {#if browse.list.length < browse.total}
        <div class="loadmore"><button class="btn" onclick={() => run(false)} disabled={browse.loading}>{t('browse.load_more')} <span class="muted tab">{t('browse.shown_of', { shown: browse.list.length, total: browse.total })}</span></button></div>
      {:else}
        <p class="hint" style="text-align:center;padding:14px">{t('browse.end')}</p>
      {/if}
    {/if}
  </div>
</div>

{#if drawer}
  <Drawer onclose={() => (drawer = false)} label={t('browse.all_filters')}>
    <div class="dh"><div class="stack g4"><h2 class="h2">{t('browse.all_filters')}</h2><span class="hint">{t('browse.live_hint')}</span></div><button class="icon-btn" onclick={() => (drawer = false)} aria-label={t('common.close')}><Icon name="close" /></button></div>
    <div class="db">
      <div class="fsec"><h4>{t('browse.category')}</h4><div class="stack g4">
        {#each app.catalog?.categories || [] as c (c.id)}
          <div class="optgrid"><span class="flabel" style="grid-column:1/-1;margin-top:6px">{lang(c)}</span>
            {#each catTypes(c.id).filter((k) => k !== '0z3' || can('adult')) as k (k)}
              <label class="check"><input type="radio" name="dwt" checked={browse.f.types.length === 1 && browse.f.types[0] === k} onchange={async () => { setType(k); drawerCounts = (await get<{ counts: Record<string, number> }>('/spots/types' + qs(params())).catch(() => ({ counts: {} }))).counts; for (const l of FACETS) facetCounts[l] = (await get<{ counts: { code: string; count: number }[] }>('/spots/facets' + qs({ ...params(), letter: l })).catch(() => ({ counts: [] }))).counts }} /><span>{k.length > 1 ? typeLabel(k) : t('tree.all_platforms')}</span><span class="c tab">{num(drawerCounts[k] || 0)}</span></label>
            {/each}
          </div>
        {/each}
        <label class="check" style="margin-top:6px"><input type="radio" name="dwt" checked={!browse.f.types.length} onchange={() => setType(null)} />{t('browse.all_categories')}</label>
      </div></div>
      {#each FACETS as l (l)}<div class="fsec"><h4>{fieldOf(l) ? lang(fieldOf(l)!) : t('browse.facet.' + l)}</h4>{@render facetOptions(l, 'optgrid')}</div>{/each}
      <div class="fsec"><h4>{t('browse.size')}</h4><div class="optgrid">{#each SIZES as [id, mn, mx] (id)}<label class="check"><input type="radio" name="dws" checked={browse.f.min === mn && browse.f.max === mx} onchange={() => { browse.f.min = mn; browse.f.max = mx; afterFilter(true) }} />{t('browse.sizes.' + id)}</label>{/each}</div></div>
      <div class="fsec"><h4>{t('browse.posted')}</h4><div class="optgrid">{#each AGES as a (a)}<label class="check"><input type="radio" name="dwa" checked={browse.f.age === a} onchange={() => { browse.f.age = a; afterFilter(true) }} />{t('browse.ages.' + a)}</label>{/each}</div></div>
      <div class="fsec"><h4>{t('browse.other')}</h4><div class="stack g12">
        <label class="switch"><input type="checkbox" bind:checked={browse.f.verified} onchange={() => afterFilter(true)} /><span class="tr"></span>{t('browse.only_verified')}</label>
        <label class="switch"><input type="checkbox" bind:checked={browse.f.unseen} onchange={() => afterFilter(true)} /><span class="tr"></span>{t('browse.hide_seen')}</label>
        <label class="switch"><input type="checkbox" bind:checked={browse.f.newOnly} onchange={() => afterFilter(true)} /><span class="tr"></span>{t('browse.only_new_long')}</label>
        {#if can('adult')}<label class="switch" style="align-items:flex-start"><input type="checkbox" checked={pref('adult_overview', false)} onchange={async (e) => { await setPrefs({ adult_overview: (e.target as HTMLInputElement).checked }); afterFilter(true) }} /><span class="tr" style="margin-top:2px"></span><span>{t('browse.adult_toggle')}<span class="hint" style="display:block">{t('browse.adult_toggle_hint')}</span></span></label>{/if}
      </div></div>
    </div>
    <div class="df"><button class="btn btn-ghost" onclick={() => { browse.f = emptyFilters(); afterFilter(true) }}>{t('browse.clear_all')}</button>
      <div class="row-flex"><button class="btn" onclick={openSave}><Icon name="bookmark" size={15} />{t('common.save')}</button><button class="btn btn-primary" onclick={() => (drawer = false)}>{t('browse.show_results', { count: Math.max(0, browse.total) })}</button></div></div>
  </Drawer>
{/if}

{#if saving}
    <Modal onclose={() => (saving = false)} label={t('saved.save')}>
      <form class="stack g16" onsubmit={(e) => { e.preventDefault(); void doSave() }}>
        <h2 class="h2">{t('saved.save')}</h2>
        <div class="field"><label for="ssn">{t('saved.name')}</label><input class="input" id="ssn" bind:value={saveName} /></div>
        <div class="stack g8"><span class="flabel">{t('saved.contains')}</span><div class="chips">
          {#if browse.q}<span class="pill">“{browse.q}”</span>{/if}
          {#each chipList as c, i (i)}<span class="pill">{c.label}</span>{/each}
          {#if browse.fields.length}<span class="pill">{t('search.in', { fields: fieldsSummary })}</span>{/if}
          {#if !browse.q && !chipList.length}<span class="hint">{t('saved.no_filters')}</span>{/if}
        </div></div>
        <div class="dfoot"><button type="button" class="btn" onclick={() => (saving = false)}>{t('common.cancel')}</button><button class="btn btn-primary">{t('common.save')}</button></div>
      </form>
    </Modal>
{/if}
