<script lang="ts">
  // Placeholder shown until the real interface is built in the development phase.
  let version = $state('')

  $effect(() => {
    fetch('/api/version')
      .then((r) => (r.ok ? r.json() : null))
      .then((v) => (version = v?.version ?? ''))
      .catch(() => {})
  })
</script>

<main>
  <svg width="40" height="40" viewBox="0 0 28 28" aria-hidden="true">
    <circle cx="10.5" cy="14" r="7.5" fill="var(--accent)" />
    <path d="M20.5 5.5v6M17.5 8.5h6M20.5 16.5v6M17.5 19.5h6" stroke="var(--text)" stroke-width="2.2" stroke-linecap="round" />
  </svg>
  <h1>Spot<span>++</span></h1>
  <p>In ontwikkeling. De container en de pijplijn werken; de applicatie volgt.</p>
  {#if version}<p class="version">Versie {version}</p>{/if}
</main>

<style>
  main {
    min-height: 100vh;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    padding: 24px;
    text-align: center;
  }

  h1 {
    margin: 0;
    font-size: 32px;
    font-weight: 600;
    letter-spacing: -0.025em;
  }

  h1 span {
    color: var(--accent);
  }

  p {
    margin: 0;
    max-width: 40ch;
    color: var(--text-3);
  }

  .version {
    color: var(--muted);
    font-size: 13px;
    font-family: var(--mono);
  }
</style>
