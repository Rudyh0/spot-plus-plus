<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import Logo from '../components/Logo.svelte'
  import { post } from '../lib/api'
  import { errText, i18n, t } from '../lib/i18n.svelte'
  import { afterLogin, setSession } from '../lib/state.svelte'
  import { navigate } from '../lib/router.svelte'
  import type { User } from '../lib/types'

  let username = $state('')
  let password = $state('')
  let remember = $state(true)
  let err = $state('')
  let blocked = $state(false)
  let busy = $state(false)
  let pw: HTMLInputElement

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    err = ''
    blocked = false
    if (!password) {
      err = t('login.fill_password')
      pw.focus()
      return
    }
    busy = true
    try {
      const r = await post<{ user: User; csrf: string }>('/auth/login', { username, password, remember })
      setSession(r.user, r.csrf)
      await afterLogin()
      navigate('/', true)
    } catch (e) {
      const ex = e as { code?: string; params?: Record<string, unknown> }
      blocked = ex.code === 'login_blocked'
      err = ex.code === 'invalid_login' ? t('login.invalid', { count: Number(ex.params?.left ?? 0) }) : errText(e)
      password = ''
    } finally {
      busy = false
    }
  }
</script>

<div class="solo">
  <form class="logincard" onsubmit={submit} novalidate>
    <div class="row-flex" style="gap:12px"><Logo size={34} /><span style="font-size:20px;font-weight:600;letter-spacing:-.01em">Spot<b style="color:var(--accent);font-weight:600">++</b></span></div>
    <div class="stack g8"><h1 class="h1">{t('login.title')}</h1><p class="sub">{t('login.welcome')}</p></div>
    <div class="stack g16">
      <div class="field"><label for="lu">{t('login.username')}</label><input class="input" id="lu" autocomplete="username" bind:value={username} style="height:44px" /></div>
      <div class="field"><label for="lp" class="flabel">{t('login.password')}</label><input class="input" id="lp" type="password" autocomplete="current-password" bind:value={password} bind:this={pw} style="height:44px" /></div>
      <label class="check"><input type="checkbox" bind:checked={remember} /> {t('login.remember')}</label>
      {#if err}<div class="callout bad" role="alert"><Icon name={blocked ? 'lock' : 'alert'} size={18} /><span>{err}</span></div>{/if}
      <button class="btn btn-primary btn-lg" style="width:100%" disabled={busy}>{t('login.submit')}</button>
    </div>
    <div class="callout"><Icon name="info" size={18} /><span style="font-size:13px">{t('login.forgot')}</span></div>
    <div class="spread"><span></span><div class="seg" role="group" aria-label={t('settings.language')}>
      <button type="button" aria-pressed={i18n.lang === 'nl'} onclick={() => (i18n.lang = 'nl')}>NL</button>
      <button type="button" aria-pressed={i18n.lang === 'en'} onclick={() => (i18n.lang = 'en')}>EN</button>
    </div></div>
  </form>
</div>
