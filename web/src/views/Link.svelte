<script lang="ts">
  // One-time link: invitation or password reset.
  import Icon from '../components/Icon.svelte'
  import Logo from '../components/Logo.svelte'
  import { get, post } from '../lib/api'
  import { errText, t } from '../lib/i18n.svelte'
  import { afterLogin, app, setSession } from '../lib/state.svelte'
  import { navigate } from '../lib/router.svelte'
  import type { User } from '../lib/types'

  let { token }: { token: string } = $props()
  let info = $state<{ username: string; display_name: string; purpose: string } | null>(null)
  let invalid = $state(false)
  let p1 = $state(''), p2 = $state(''), err = $state(''), busy = $state(false)

  $effect(() => {
    get<typeof info>('/auth/link/' + token).then((r) => (info = r)).catch(() => (invalid = true))
  })

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    err = ''
    if (p1.length < 12) return (err = t('errors.weak_password', { min: 12 }))
    if (p1 !== p2) return (err = t('setup.admin.mismatch'))
    busy = true
    try {
      const r = await post<{ user: User; csrf: string }>('/auth/link/' + token, { password: p1 })
      setSession(r.user, r.csrf)
      if (app.boot) app.boot.has_users = true
      await afterLogin()
      navigate('/', true)
    } catch (e) {
      err = errText(e)
    } finally {
      busy = false
    }
  }
</script>

<div class="solo">
  <form class="logincard" onsubmit={submit}>
    <div class="row-flex" style="gap:12px"><Logo size={44} /><span style="font-size:22px;font-weight:600">Spot<b style="color:var(--accent);font-weight:600">++</b></span></div>
    {#if invalid}
      <div class="stack g8"><h1 class="h1">{t('link.invalid_title')}</h1><p class="sub">{t('link.invalid_text')}</p></div>
      <a class="btn" href="/login">{t('login.title')}</a>
    {:else if info}
      <div class="stack g8"><h1 class="h1">{info.purpose === 'invite' ? t('link.welcome', { name: info.display_name }) : t('link.reset_title')}</h1><p class="sub">{t('link.text', { username: info.username })}</p></div>
      <div class="field"><label for="n1">{t('password.new')}</label><input class="input" id="n1" type="password" autocomplete="new-password" bind:value={p1} style="height:44px" /><span class="hint">{t('password.hint_min')}</span></div>
      <div class="field"><label for="n2">{t('password.repeat')}</label><input class="input" id="n2" type="password" autocomplete="new-password" bind:value={p2} style="height:44px" /></div>
      {#if err}<div class="callout bad"><Icon name="alert" size={18} /><span>{err}</span></div>{/if}
      <button class="btn btn-primary btn-lg" disabled={busy}>{t('link.submit')}</button>
    {:else}
      <span class="dot run"></span>
    {/if}
  </form>
</div>
