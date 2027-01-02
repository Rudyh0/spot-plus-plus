<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Thumb from '../components/Thumb.svelte'
  import { SMILEYS } from '../lib/smileys'
  import { parseUbb, type UbbNode } from '../lib/ubb'
  import { get, post } from '../lib/api'
  import { errText, has, num, t, th } from '../lib/i18n.svelte'
  import { app, can, codeName, lang, newznabName, onEvent, pref, refreshRetrieve, toast } from '../lib/state.svelte'
  import { fullDate, size, when, whenText } from '../lib/format'
  import { chips, genres, typeOf } from '../lib/spot'
  import { browse, run } from '../lib/browse.svelte'
  import { navigate } from '../lib/router.svelte'
  import { arrTarget, clientName, saveNZB, sendDownload, startDownload, toggleFavorite, ui } from '../lib/ui.svelte'
  import { offerPill } from '../lib/offers'
  import type { Offer, RetrieveSummary, Spot, SpotDetail } from '../lib/types'

  let { id }: { id: number } = $props()
  let spot = $state<SpotDetail | null>(null)
  let offer = $state<Offer | null>(null)
  let more = $state<Spot[]>([])
  let groups = $state<{ spots: string; nzb: string; comments: string; reports: string } | null>(null)
  let error = $state<unknown>(null)
  let tab = $state<'desc' | 'cmt' | 'files' | 'tech'>('desc')
  let revealed = $state(false)
  // A spotnet:// link in a comment: open that spot if it has been retrieved.
  async function openSpotLink(msgid: string) {
    try {
      const r = await get<{ id: number }>('/spot-by-msgid?m=' + encodeURIComponent(msgid))
      navigate('/spot/' + r.id)
    } catch {
      toast(t('comments.spot_unknown'), { kind: 'bad' })
    }
  }
  // How Radarr and Sonarr see the spot only matters when one is linked.
  const arrLinked = $derived(!!(app.boot?.arr?.radarr || app.boot?.arr?.sonarr))

  $effect(() => {
    get<{ spot: SpotDetail; more_by_poster: Spot[]; groups: typeof groups; arr?: string; offer?: Offer | null }>(`/spots/${id}`)
      .then((r) => {
        ui.arrApp[r.spot.id] = r.arr || ''
        spot = r.spot
        offer = r.offer || null
        more = r.more_by_poster || []
        groups = r.groups
        const inList = browse.list.find((x) => x.id === id)
        if (inList && !app.incognito) inList.seen = true
      })
      .catch((e) => (error = e))
  })

  const idx = $derived(browse.list.findIndex((x) => x.id === id))
  const prev = $derived(idx > 0 ? browse.list[idx - 1] : null)
  const next = $derived(idx >= 0 && idx < browse.list.length - 1 ? browse.list[idx + 1] : null)

  // Comments.
  type C = { id: number; poster: string; spotter_id: string; verified: boolean; body: string; rating: number; stamp: number; own: boolean; pending: boolean }
  let comments = $state<C[] | null>(null)
  let cText = $state('')
  let cBox = $state<HTMLTextAreaElement>()
  let showEmo = $state(false)
  // Inserts the Spotnet code at the cursor, so other clients show their
  // own smiley for it.
  function insertSmiley(code: string) {
    const tag = `[img=${code}]`
    const el = cBox
    const at = el ? el.selectionStart : cText.length
    const end = el ? el.selectionEnd : cText.length
    cText = cText.slice(0, at) + tag + cText.slice(end)
    requestAnimationFrame(() => {
      el?.focus()
      el?.setSelectionRange(at + tag.length, at + tag.length)
    })
  }
  let cRating = $state(0)
  let cBusy = $state(false)
  let cState = $state('')
  let cFetchedAt = $state(0)
  /** The kind of retrieve that is fetching comments now; '' = none. */
  let cFetching = $state('')
  /** Set after a click on refresh: the number of comments before it. */
  let cBefore = -1
  async function loadComments() {
    try {
      const r = await get<{ comments: C[]; fetched_at: number; fetching: string }>(`/spots/${id}/comments`)
      const was = cFetching
      comments = r.comments
      cFetchedAt = r.fetched_at
      cFetching = r.fetching
      if (spot) spot.comments = r.comments.length
      if (was && !r.fetching && cBefore >= 0) {
        const added = r.comments.length - cBefore
        cBefore = -1
        await refreshRetrieve()
        const job = app.retrieve[was]
        if (job?.status === 'failed') toast(t('comments.refresh_failed', { reason: has('retrieve.errors.' + job.error_code) ? t('retrieve.errors.' + job.error_code) : t('retrieve.errors.internal') }), { kind: 'bad' })
        else toast(added > 0 ? t('comments.new', { count: added }) : t('comments.no_new'))
      }
    } catch (e) {
      cFetching = ''
      cBefore = -1
      toast(errText(e), { kind: 'bad' })
    }
  }
  async function refreshComments() {
    try {
      const before = comments?.length ?? 0
      const r = await post<{ kind: string }>('/retrieve/comments', {})
      if (!r.kind) {
        toast(t('comments.fresh'))
        await loadComments()
        return
      }
      cBefore = before
      cFetching = r.kind
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  // While comments come in, look every second; also when a scheduled
  // retrieve finishes with this tab open.
  $effect(() => {
    if (tab !== 'cmt' || !cFetching) return
    const iv = setInterval(() => void loadComments(), 1000)
    return () => clearInterval(iv)
  })
  $effect(() =>
    onEvent((type, data) => {
      if (type !== 'retrieve' || tab !== 'cmt' || cFetching) return
      const s = data as RetrieveSummary
      if (s.status === 'completed' && (s.kind === 'update' || s.kind === 'comments')) void loadComments()
    }),
  )
  async function postComment(e: SubmitEvent) {
    e.preventDefault()
    if (!cText.trim()) return
    cBusy = true
    cState = t('comments.posting')
    try {
      await post(`/spots/${id}/comments`, { body: cText.trim(), rating: +cRating, incognito: app.incognito })
      cText = ''
      cRating = 0
      cState = t('comments.posted')
      await loadComments()
    } catch (err) {
      cState = ''
      toast(errText(err), { kind: 'bad' })
    } finally {
      cBusy = false
    }
  }

  // Files from the NZB.
  let files = $state<{ name: string; bytes: number; segments: number }[] | null>(null)
  let filesCached = $state(false)
  let filesBusy = $state(false)
  let filesErr = $state('')
  async function loadFiles(fetch = false) {
    filesBusy = true
    filesErr = ''
    try {
      const r = await get<{ files: typeof files; cached: boolean }>(`/spots/${id}/files${fetch ? '?fetch=1' : ''}`)
      files = r.files
      filesCached = r.cached
    } catch (e) {
      filesErr = errText(e)
    } finally {
      filesBusy = false
    }
  }

  function setTab(k: typeof tab) {
    tab = k
    if (k === 'cmt' && !comments) void loadComments()
    if (k === 'files' && !files && !filesBusy) void loadFiles()
  }

  function onKey(e: KeyboardEvent) {
    const el = e.target as HTMLElement
    if (['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || ui.dialog || ui.drawer || e.metaKey || e.ctrlKey || e.altKey || !pref('shortcuts', true) || !spot) return
    if (e.key === 'j' && next) navigate('/spot/' + next.id)
    else if (e.key === 'k' && prev) navigate('/spot/' + prev.id)
    else if (e.key === 'd') startDownload(spot)
    else if (e.key === 'f') void toggleFavorite(spot)
    else if (e.key === 'Backspace') navigate('/browse')
  }

  let menu = $state(false)
  const recognized = $derived(!!spot && !!(spot.imdb || spot.tvdb || spot.tvmaze))
  const nzbFiles = $derived(files?.length ?? null)
  const par2 = $derived(files?.filter((f) => f.name.toLowerCase().endsWith('.par2')).length ?? 0)
  const blurred = $derived(!!spot?.adult && pref('blur_adult', true) && !revealed)
</script>

<svelte:window onkeydown={onKey} />
<svelte:document onclick={(e) => { if (menu && !(e.target as Element).closest('.menuwrap')) menu = false }} />

{#snippet ubb(nodes: UbbNode[])}{#each nodes as n, i (i)}{#if n.t === 'text'}{n.v}{:else if n.t === 'emoji'}<span class="emo" role="img" aria-label={n.code} title="[img={n.code}]">{n.e}</span>{:else if n.t === 'br'}<br />{:else if n.t === 'b'}<strong>{@render ubb(n.c)}</strong>{:else if n.t === 'i'}<em>{@render ubb(n.c)}</em>{:else if n.t === 'u'}<u>{@render ubb(n.c)}</u>{:else if n.t === 's'}<s>{@render ubb(n.c)}</s>{:else if n.t === 'quote'}<blockquote class="cquote">{#if n.who}<span class="cqwho">{t('comments.quote_by', { name: n.who })}</span>{/if}{@render ubb(n.c)}</blockquote>{:else if n.t === 'link'}<a class="link" href={n.href} target="_blank" rel="noopener noreferrer nofollow">{@render ubb(n.c)}</a>{:else if n.t === 'spot'}<a class="link" href="/browse" title={t('comments.open_spot')} onclick={(e) => { e.preventDefault(); void openSpotLink(n.msgid) }}><Icon name="link" size={13} /> {@render ubb(n.c)}</a>{/if}{/each}{/snippet}

{#if error}
  <div class="card empty"><div class="ic"><Icon name="search" size={22} /></div><p class="h2">{(error as { code?: string }).code === 'not_found' ? t('spot.not_found') : errText(error)}</p><a class="btn" href="/browse">{t('spot.back')}</a></div>
{:else if !spot}
  <div class="stack g16"><div class="skel" style="height:28px;width:200px"></div><div class="skel" style="height:300px"></div></div>
{:else}
  <div class="stack">
    <div class="spread" style="margin-bottom:20px">
      <a class="btn btn-ghost btn-sm" href="/browse" style="padding-left:6px"><Icon name="chevL" size={16} />{t('spot.back')}</a>
      {#if idx >= 0}
        <div class="row-flex" style="gap:6px"><span class="hint tab">{t('spot.n_of', { n: idx + 1, total: browse.total })}</span>
          <a class="icon-btn" href={prev ? '/spot/' + prev.id : undefined} aria-disabled={!prev} style={prev ? '' : 'opacity:.35'} aria-label={t('spot.prev')}><Icon name="chevL" /></a>
          <a class="icon-btn" href={next ? '/spot/' + next.id : undefined} aria-disabled={!next} style={next ? '' : 'opacity:.35'} aria-label={t('spot.next')}><Icon name="chevR" /></a></div>
      {/if}
    </div>
    <div class="dhero" class:noside={!arrLinked}>
      <Thumb {spot} size="full" class="poster" reveal={revealed} onclick={spot.has_image || blurred ? () => { if (blurred && !revealed) revealed = true; else if (spot && spot.has_image) ui.lightbox = { id: spot.id, title: spot.title } } : undefined} title={blurred && !revealed ? t('spot.reveal') : spot.has_image ? t('spot.enlarge') : ''} />
      <div class="stack g16">
        <div class="stack g8"><span class="sub">{lang(app.catalog!.categories[spot.category])} › {typeOf(spot)}{genres(spot).length ? ' › ' + genres(spot).join(', ') : ''}</span><h1 class="dtitle">{spot.title}</h1>{#if spot.tag}<p class="sub" style="font-size:15px">{spot.tag}</p>{/if}</div>
        <div class="chips">{#if spot.adult}<span class="pill pill-warn">18+</span>{/if}{#each chips(spot, true) as c (c)}<span class="pill">{c}</span>{/each}{#if spot.reports}<span class="pill pill-bad"><Icon name="flag" size={12} />{t('spot.reports', { count: spot.reports })}</span>{/if}</div>
        <dl class="facts" style="margin:0">
          <div><dt>{t('spot.poster')}</dt><dd><span class="row-flex" style="gap:6px;flex-wrap:nowrap"><a class="link" href="/browse" onclick={(e) => { e.preventDefault(); browse.q = ''; browse.f.poster = spot!.poster; navigate('/browse'); void run() }}>{spot.poster}</a>{#if spot.verified}<span style="color:var(--accent)" title={t('spot.verified')}><Icon name="shield" size={15} /></span>{/if}</span></dd></div>
          <div><dt>{t('spot.posted')}</dt><dd class="tab">{fullDate(spot.stamp)}</dd></div>
          <div><dt>{t('spot.size')}</dt><dd class="tab">{size(spot.size)}</dd></div>
          <div><dt>{t('spot.files')}</dt><dd class="tab">{nzbFiles !== null ? t('spot.files_v', { count: nzbFiles, par2 }) : '—'}</dd></div>
          <div><dt>{t('spot.comments')}</dt><dd class="tab">{spot.comments}{spot.rating ? ' · ★ ' + num(spot.rating, 1) : ''}</dd></div>
          <div><dt>{t('spot.website')}</dt><dd>{#if spot.website && /^https?:\/\//i.test(spot.website)}<a class="link" href={spot.website} target="_blank" rel="noopener noreferrer nofollow">{spot.website.replace(/^https?:\/\//, '').slice(0, 40)}</a>{:else}<span class="muted">{t('common.none')}</span>{/if}</dd></div>
        </dl>
        <div class="row-flex">
          {#if can('download')}
            <button class="btn btn-accent btn-lg" onclick={() => startDownload(spot!)}><Icon name="download" size={18} sw={2} />{app.boot?.client && app.boot.client !== 'none' ? (app.incognito ? t('spot.download_incognito') : t('spot.to_client', { client: clientName() })) : t('spot.save_nzb')}</button>
            <div class="menuwrap">
              <button class="btn btn-lg" onclick={() => (menu = !menu)} aria-label={t('spot.more_download')} aria-expanded={menu}><Icon name="chevD" size={16} /></button>
              {#if menu}
                <div class="menu" role="menu" style="left:0;right:auto">
                  {#if app.boot?.client && app.boot.client !== 'none'}<button role="menuitem" onclick={() => { menu = false; startDownload(spot!) }}><Icon name="download" size={16} />{t('spot.to_client', { client: clientName() })}</button>{/if}
                  <button role="menuitem" onclick={() => { menu = false; saveNZB(spot!) }}><Icon name="file" size={16} />{t('spot.save_nzb')}</button>
                  {#if app.boot?.client && app.boot.client !== 'none' && app.boot.client_categories?.length}
                    <hr /><div class="mh">{t('spot.other_category', { client: clientName() })}</div>
                    {#each app.boot.client_categories as c (c)}<button role="menuitem" onclick={() => { menu = false; void sendDownload(spot!, '', c) }}>{c}</button>{/each}
                  {/if}
                </div>
              {/if}
            </div>
          {/if}
          {#if can('download') && arrTarget(spot)}
            {@const target = arrTarget(spot)}
            <label class="check" title={t('arrlink.toggle_d', { app: target === 'sonarr' ? 'Sonarr' : 'Radarr' })}><input type="checkbox" checked={ui.arrOn[spot.id] ?? true} onchange={(e) => (ui.arrOn[spot!.id] = e.currentTarget.checked)} /> {t('arrlink.toggle', { app: target === 'sonarr' ? 'Sonarr' : 'Radarr' })}</label>
          {/if}
          <button class="btn" onclick={() => toggleFavorite(spot!)} aria-pressed={spot.favorite}><Icon name={spot.favorite ? 'starf' : 'star'} size={17} />{spot.favorite ? t('spot.is_favorite') : t('spot.make_favorite')}</button>
          {#if can('comment')}<button class="btn btn-ghost" onclick={() => (ui.dialog = { kind: 'report', spot: spot! })}><Icon name="flag" size={16} />{t('report.button')}</button>{/if}
        </div>
      </div>
      {#if arrLinked}
      <aside class="side card pad stack g12">
        <div class="spread"><p class="h3">{t('spot.arr_title')}</p><span class="pill {recognized ? 'pill-ok' : ''}">{recognized ? t('spot.recognized') : t('spot.name_only')}</span></div>
        <dl class="kv" style="grid-template-columns:110px minmax(0,1fr);font-size:13px">
          <dt>{t('spot.release')}</dt><dd class="mono" style="font-size:12px;word-break:break-all">{spot.release || '—'}</dd>
          <dt>{t('spot.category')}</dt><dd>{spot.newznab_cat} {newznabName(spot.newznab_cat)}</dd>
          {#if spot.imdb}<dt>IMDb</dt><dd class="mono" style="font-size:12px">tt{spot.imdb}</dd>{/if}
          {#if spot.tvdb}<dt>TVDB</dt><dd class="mono" style="font-size:12px">{spot.tvdb}</dd>{/if}
          {#if spot.tvmaze}<dt>TVMaze</dt><dd class="mono" style="font-size:12px">{spot.tvmaze}</dd>{/if}
          {#if spot.season >= 0}<dt>{t('spot.season')}</dt><dd>{spot.season}{spot.episode >= 0 ? ' · ' + t('spot.episode') + ' ' + spot.episode : ' (' + t('spot.full_season') + ')'}</dd>{/if}
          {#if spot.year}<dt>{t('spot.year')}</dt><dd>{spot.year}</dd>{/if}
          {#if spot.resolution}<dt>{t('spot.resolution')}</dt><dd>{spot.resolution}</dd>{/if}
          {#if offer}{@const name = offer.app === 'sonarr' ? 'Sonarr' : 'Radarr'}<dt>{t('spot.offer')}</dt><dd><span class="pill {offerPill(offer.state)}">{t('offers.states.' + offer.state, { app: name })}</span> <span class="hint">{offer.state === 'unknown' ? '' : name + ' · '}{whenText(offer.at)}{#if offer.state !== 'unknown' && offer.reasons.length}<br />{offer.reasons.join(' · ')}{/if}</span></dd>{/if}
        </dl>
        <p class="hint">{t('spot.arr_hint')}</p>
      </aside>
      {/if}
    </div>
    <div class="tabs" role="tablist">
      {#each [['desc', t('spot.tab_desc'), null], ['cmt', t('spot.tab_comments'), spot.comments], ['files', t('spot.tab_files'), nzbFiles], ['tech', t('spot.tab_tech'), null]] as [k, l, c] (k)}
        <button role="tab" aria-selected={tab === k} onclick={() => setTab(k as typeof tab)}>{l}{#if c !== null}<span class="c tab">{c}</span>{/if}</button>
      {/each}
    </div>
    <div id="tabpanel">
      {#if tab === 'desc'}
        <div class="cols-detail">
          {#if spot.full_state === 1}<div class="prose desc-html">{@html spot.description_html || '<p class="hint">' + t('spot.no_description') + '</p>'}</div>
          {:else}<p class="hint">{spot.full_state === 0 ? t('spot.full_pending') : t('spot.full_unavailable')}</p>{/if}
          <div class="stack g12"><p class="h3">{t('spot.more_by', { poster: spot.poster })}</p>
            <div class="card">{#each more as x (x.id)}<a class="mini" href="/spot/{x.id}"><Thumb spot={x} /><div><div class="t">{x.title}</div><div class="m">{typeOf(x)} · {size(x.size)} · {whenText(x.stamp)}</div></div></a>{:else}<p class="hint pad">{t('spot.no_more')}</p>{/each}</div></div>
        </div>
      {:else if tab === 'cmt'}
        <div class="cols-detail">
          <div class="stack">
            <div class="spread" style="margin-bottom:8px">
              <span class="hint" role="status">{#if cFetching}<span class="row-flex" style="gap:8px"><span class="dot run"></span>{t('comments.refreshing')}</span>{:else if comments}{cFetchedAt ? t('comments.fetched_at', { time: whenText(cFetchedAt) }) : t('comments.never')}{/if}</span>
              <button class="btn btn-sm" onclick={refreshComments} disabled={!!cFetching || !comments}><Icon name="refresh" size={14} />{t('comments.refresh')}</button>
            </div>
            {#if !comments}<div class="skel" style="height:60px"></div>
            {:else if !comments.length}<p class="hint">{t('comments.none')}</p>
            {:else}
              {#each comments as c (c.id)}
                <div class="cmt"><span class="avatar" style="background:var(--tone-{c.poster.length % 4})">{(c.poster || '?')[0]}</span>
                  <div><div class="who">{c.poster || t('comments.unknown')}{#if c.verified}<span style="color:var(--accent)" title={t('spot.verified_short')}><Icon name="shield" size={14} /></span>{/if}{#if c.own}<span class="pill">{t('comments.you')}</span>{/if}<span class="muted">{when(c.stamp).join(' ')}</span>{#if c.rating > 0}<span class="pill" style="margin-left:auto">★ {c.rating}</span>{/if}</div>
                    <div class="cbody">{#if c.pending}{t('comments.pending')}{:else}{@render ubb(parseUbb(c.body))}{/if}</div></div></div>
              {/each}
            {/if}
          </div>
          {#if can('comment')}
            <form class="card pad stack g12 cform" onsubmit={postComment}>
              <p class="h3">{t('comments.post_title')}</p>
              <textarea class="input" rows="4" bind:this={cBox} bind:value={cText} placeholder={t('comments.placeholder')} required maxlength="4000"></textarea>
              {#if showEmo}<div class="emopick" id="emopick" role="group" aria-label={t('comments.smileys')}>{#each Object.entries(SMILEYS) as [code, emoji] (code)}<button type="button" class="emo-btn" title="[img={code}]" aria-label={code} onclick={() => insertSmiley(code)}>{emoji}</button>{/each}</div>{/if}
              <div class="spread"><div class="row-flex" style="gap:12px"><button type="button" class="btn btn-ghost btn-sm" aria-expanded={showEmo} aria-controls="emopick" onclick={() => (showEmo = !showEmo)}><span style="font-size:16px;line-height:1">🙂</span>{t('comments.smileys')}</button><label class="row-flex" style="gap:8px;font-size:13px">{t('comments.rating')}<select class="input" style="height:34px;width:auto;font-size:13px" bind:value={cRating}><option value={0}>{t('comments.no_rating')}</option>{#each [10, 9, 8, 7, 6, 5, 4, 3, 2, 1] as x (x)}<option value={x}>{x}</option>{/each}</select></label></div>
                <button class="btn btn-primary" disabled={cBusy || !cText.trim()}>{t('comments.post')}</button></div>
              <div class="hint">{#if cState}<span class="row-flex" style="gap:8px">{#if cBusy}<span class="dot run"></span>{:else}<Icon name="check" size={16} sw={2} />{/if}{cState}</span>{:else}{@html th('comments.signed', { name: app.incognito ? t('comments.anonymous') : app.user?.display_name || '', group: groups?.comments || '' })}{/if}</div>
            </form>
          {/if}
        </div>
      {:else if tab === 'files'}
        {#if filesErr}<div class="callout bad"><Icon name="alert" size={18} /><span>{filesErr}</span></div>{/if}
        {#if files && files.length}
          <div class="card" style="overflow:auto"><table class="tbl"><thead><tr><th>{t('files.file')}</th><th class="r">{t('files.size')}</th><th class="r">{t('files.segments')}</th><th>{t('files.type')}</th></tr></thead><tbody>
            {#each files as f (f.name)}<tr><td class="mono" style="font-size:12.5px">{f.name}</td><td class="r tab">{size(f.bytes)}</td><td class="r tab">{num(f.segments)}</td><td>{#if f.name.toLowerCase().endsWith('.par2')}<span class="pill pill-accent">par2</span>{:else if f.name.toLowerCase().endsWith('.nfo')}<span class="pill">nfo</span>{:else}<span class="pill">{(f.name.split('.').pop() || '').slice(0, 6)}</span>{/if}</td></tr>{/each}
          </tbody></table></div>
          <p class="hint" style="margin-top:10px">{t('files.from_nzb')}</p>
        {:else if files && !files.length}<p class="hint">{t('files.empty')}</p>
        {:else if !filesCached && !filesBusy}
          <div class="card pad stack g12" style="align-items:flex-start"><p class="sub">{t('files.not_cached')}</p><button class="btn" onclick={() => loadFiles(true)}><Icon name="download" size={16} />{t('files.fetch')}</button></div>
        {:else}<div class="callout"><span class="dot run" style="margin-top:6px"></span><span>{t('files.fetching')}</span></div>{/if}
      {:else}
        <dl class="kv card pad" style="padding:4px 20px">
          <dt>Message-ID</dt><dd><span class="mono">&lt;{spot.message_id}&gt;</span></dd>
          <dt>{t('tech.nzb')}</dt><dd>{#if spot.nzb_segments.length}<span class="mono">{spot.nzb_segments.map((s) => '<' + s + '>').join(' ')}</span> · {groups?.nzb}{:else}<span class="muted">{t('common.none')}</span>{/if}</dd>
          <dt>{t('tech.image')}</dt><dd>{#if spot.image.segments?.length}<span class="mono">{spot.image.segments.map((s) => '<' + s + '>').join(' ')}</span>{:else if spot.image.url}<span class="mono">{spot.image.url}</span>{:else}<span class="muted">{t('common.none')}</span>{/if}</dd>
          <dt>{t('tech.spotter')}</dt><dd><span class="mono">{spot.spotter_id || '—'}</span> · {spot.verified ? t('tech.verified') : t('tech.not_verified')}</dd>
          <dt>{t('tech.codes')}</dt><dd><span class="mono">{spot.subcats.join(' ')}</span> <span class="hint">({spot.subcats.map((c) => (c[0] === 'z' ? typeOf(spot!) : codeName(spot!.category, c))).join(', ')})</span></dd>
          {#if spot.filename}<dt>{t('tech.filename')}</dt><dd class="mono" style="word-break:break-all">{spot.filename}</dd>{/if}
          <dt>{t('tech.group')}</dt><dd>{groups?.spots}</dd>
          <dt>{t('tech.fetched')}</dt><dd>{fullDate(spot.added_at)}</dd>
        </dl>
      {/if}
    </div>
  </div>
{/if}
