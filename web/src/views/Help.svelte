<script lang="ts">
  import { t } from '../lib/i18n.svelte'
  import { navigate } from '../lib/router.svelte'
  let { topic }: { topic: string } = $props()
  const topics = ['start', 'retrieve', 'searching', 'prowlarr', 'arr', 'apikey', 'client', 'incognito', 'users', 'backup', 'security', 'devserver', 'problems']
  const cur = $derived(topics.includes(topic) ? topic : 'start')
  let q = $state('')
  const shown = $derived(q.trim() ? topics.filter((k) => (t('help.' + k + '.title') + ' ' + t('help.' + k + '.body')).toLowerCase().includes(q.trim().toLowerCase())) : topics)
</script>

<div class="phead"><div class="stack"><h1 class="h1">{t('nav.help')}</h1><p class="sub">{t('help.intro')}</p></div><div class="gsearch hsearch"><input type="search" bind:value={q} placeholder={t('help.search')} aria-label={t('help.search')} style="padding-left:12px" /></div></div>
<div class="twocol">
  <nav class="subnav" aria-label={t('help.topics')}>{#each shown as k (k)}<button class={k === cur ? 'on' : ''} onclick={() => navigate('/help/' + k)}>{t('help.' + k + '.title')}</button>{:else}<p class="hint" style="padding:8px">{t('help.no_match')}</p>{/each}</nav>
  <article class="card pad stack g16" style="padding:28px 32px"><h2 style="font-size:22px;font-weight:600;letter-spacing:-.02em">{t('help.' + cur + '.title')}</h2><div class="prose">{@html t('help.' + cur + '.body')}</div></article>
</div>
