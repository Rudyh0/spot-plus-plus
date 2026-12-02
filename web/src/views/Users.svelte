<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Modal from '../components/Modal.svelte'
  import { del, get, post, put } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { app, toast } from '../lib/state.svelte'
  import { whenText } from '../lib/format'
  import { copy, ui } from '../lib/ui.svelte'
  import type { User } from '../lib/types'

  let users = $state<User[] | null>(null)
  let defaults = $state<Record<string, Record<string, boolean>>>({})
  let perms = $state<string[]>([])
  let err = $state<unknown>(null)
  async function load() {
    try {
      const r = await get<{ users: User[]; defaults: typeof defaults; perms: string[] }>('/admin/users')
      users = r.users
      defaults = r.defaults
      perms = r.perms
    } catch (e) {
      err = e
    }
  }
  void load()

  // Add / edit form.
  let form = $state<null | { id: number; username: string; display_name: string; role: string; perms: Record<string, boolean>; disabled: boolean }>(null)
  let busy = $state(false)
  function openNew() {
    form = { id: 0, username: '', display_name: '', role: 'user', perms: { ...defaults.user }, disabled: false }
  }
  function openEdit(u: User) {
    form = { id: u.id, username: u.username, display_name: u.display_name, role: u.role, perms: { ...u.perms }, disabled: u.disabled }
  }
  function setRole(r: string) {
    if (!form) return
    form.role = r
    form.perms = { ...defaults[r] }
  }
  let result = $state<null | { title: string; link?: string; key?: string; who: string }>(null)
  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!form) return
    busy = true
    const overrides: Record<string, boolean> = {}
    for (const p of perms) if (p !== 'admin' && !!form.perms[p] !== !!defaults[form.role]?.[p]) overrides[p] = !!form.perms[p]
    try {
      if (form.id) {
        await put('/admin/users/' + form.id, { username: form.username, display_name: form.display_name, role: form.role, perms: overrides, disabled: form.disabled })
        toast(t('users.updated'))
        form = null
      } else {
        const r = await post<{ link?: string; api_key?: string }>('/admin/users', { username: form.username, display_name: form.display_name, role: form.role, perms: overrides, disabled: false })
        result = { title: t('users.added'), link: r.link, key: r.api_key, who: form.display_name || form.username }
        form = null
      }
      await load()
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    } finally {
      busy = false
    }
  }
  async function link(u: User) {
    try {
      const r = await post<{ link?: string; api_key?: string }>(`/admin/users/${u.id}/link`)
      result = { title: r.api_key ? t('users.new_key_title', { name: u.display_name }) : t('users.link_title', { name: u.display_name }), link: r.link, key: r.api_key, who: u.display_name }
    } catch (e) {
      toast(errText(e), { kind: 'bad' })
    }
  }
  function remove(u: User) {
    ui.dialog = { kind: 'confirm', title: t('users.delete_title', { name: u.display_name }), text: t('users.delete_text', { name: u.display_name }) + (u.role === 'api' ? ' ' + t('users.delete_api') : ''), confirm: t('common.delete'), danger: true, run: async () => { await del('/admin/users/' + u.id); await load(); toast(t('users.deleted')) } }
  }
  const matrix = ['view', 'download', 'comment', 'incognito', 'api', 'adult', 'admin']
  const roles = ['admin', 'user', 'readonly', 'api']
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.users')}</h1><p class="sub">{t('users.intro', { count: users?.length ?? 0 })}</p></div><button class="btn btn-primary" onclick={openNew}><Icon name="plus" size={16} sw={2} />{t('users.add')}</button></div>
{#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{errText(err)}</span></div>
{:else if !users}<div class="skel" style="height:200px"></div>
{:else}
  <section class="card" style="overflow:auto"><table class="tbl tstack"><thead><tr><th>{t('users.name')}</th><th>{t('users.role')}</th><th>{t('users.last_active')}</th><th>{t('users.status')}</th><th></th></tr></thead><tbody>
    {#each users as u (u.id)}
      <tr><td><div class="row-flex" style="flex-wrap:nowrap"><span class="avatar" style="background:var(--tone-{u.id % 4})">{(u.display_name || u.username)[0].toUpperCase()}</span><div class="stack"><b style="color:var(--text);font-weight:600">{u.display_name}</b><span class="hint mono">{u.username}</span></div></div></td>
        <td><span class="pill {u.role === 'admin' ? 'pill-accent' : ''}">{t('roles.' + u.role)}</span></td>
        <td class="hint">{u.last_active ? whenText(u.last_active) : '—'}</td>
        <td>{#if u.disabled}<span class="row-flex" style="gap:6px"><span class="dot bad"></span>{t('users.disabled')}</span>{:else if !u.has_password && u.role !== 'api'}<span class="row-flex" style="gap:6px"><span class="dot warn"></span>{t('users.invited')}</span>{:else}<span class="row-flex" style="gap:6px"><span class="dot ok"></span>{t('users.active')}</span>{/if}</td>
        <td class="r"><div class="row-flex" style="justify-content:flex-end;gap:4px;flex-wrap:nowrap"><button class="btn btn-sm" onclick={() => openEdit(u)}>{t('common.edit')}</button>
          {#if u.id !== app.user?.id}<button class="btn btn-sm" onclick={() => link(u)}>{u.role === 'api' ? t('users.new_key') : u.has_password ? t('users.reset_link') : t('users.invite_link')}</button><button class="icon-btn" onclick={() => remove(u)} aria-label={t('common.delete')}><Icon name="trash" size={16} /></button>{/if}</div></td></tr>
    {/each}
  </tbody></table></section>
  <section class="card" style="margin-top:24px;overflow:auto"><div class="chead"><h2 class="h3">{t('users.roles_title')}</h2><span class="hint">{t('users.roles_hint')}</span></div><table class="tbl"><thead><tr><th>{t('users.perm')}</th>{#each roles as r (r)}<th style="text-align:center">{t('roles.' + r)}</th>{/each}</tr></thead><tbody>
    {#each matrix as p (p)}<tr><td>{t('perms.' + p)}</td>{#each roles as r (r)}<td style="text-align:center">{#if defaults[r]?.[p]}<span style="color:var(--success);display:inline-block"><Icon name="check" size={17} sw={2.2} /></span>{:else}<span class="muted">—</span>{/if}</td>{/each}</tr>{/each}
  </tbody></table></section>
{/if}

{#if form}
  <Modal onclose={() => (form = null)} label={t('users.add')}>
    <form class="stack g16" onsubmit={save}>
      <h2 class="h2">{form.id ? t('users.edit') : t('users.add')}</h2>
      <div class="grid2"><div class="field"><label for="un">{t('users.name')}</label><input class="input" id="un" bind:value={form.display_name} /></div>
        <div class="field"><label for="uu">{t('login.username')}</label><input class="input" id="uu" bind:value={form.username} readonly={!!form.id} autocomplete="off" /></div></div>
      <div class="field"><label for="ur">{t('users.role')}</label><select class="input" id="ur" value={form.role} onchange={(e) => setRole((e.target as HTMLSelectElement).value)} disabled={form.id === app.user?.id}>{#each roles as r (r)}<option value={r}>{t('roles.' + r)}</option>{/each}</select></div>
      <div class="stack g8"><span class="flabel">{t('users.perms')}</span>
        {#each perms.filter((p) => p !== 'admin') as p (p)}<label class="check"><input type="checkbox" bind:checked={form.perms[p]} />{t('perms.' + p)}</label>{/each}</div>
      {#if form.id && form.id !== app.user?.id}<label class="switch"><input type="checkbox" bind:checked={form.disabled} /><span class="tr"></span>{t('users.disable')}</label>{/if}
      {#if !form.id}<div class="callout"><Icon name="info" size={18} /><span style="font-size:13px">{form.role === 'api' ? t('users.api_note') : t('users.link_note')}</span></div>{/if}
      <div class="dfoot"><button type="button" class="btn" onclick={() => (form = null)}>{t('common.cancel')}</button><button class="btn btn-primary" disabled={busy}>{form.id ? t('common.save') : form.role === 'api' ? t('users.add_key') : t('users.add_link')}</button></div>
    </form>
  </Modal>
{/if}

{#if result}
  <Modal onclose={() => (result = null)} label={result.title}>
    <div class="stack g16"><h2 class="h2">{result.title}</h2>
      {#if result.link}
        <p class="sub">{t('users.link_text', { name: result.who })}</p>
        <div class="row-flex" style="flex-wrap:nowrap"><input class="input mono" readonly value={result.link} /><button class="btn" onclick={() => copy(result!.link!)}><Icon name="copy" size={16} />{t('common.copy')}</button></div>
      {:else if result.key}
        <p class="sub">{t('users.key_text')}</p>
        <div class="row-flex" style="flex-wrap:nowrap"><input class="input mono" readonly value={result.key} /><button class="btn" onclick={() => copy(result!.key!)}><Icon name="copy" size={16} />{t('common.copy')}</button></div>
      {/if}
      <div class="dfoot"><button class="btn btn-primary" onclick={() => (result = null)}>{t('common.done')}</button></div>
    </div>
  </Modal>
{/if}
