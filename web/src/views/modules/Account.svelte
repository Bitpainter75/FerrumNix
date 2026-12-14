<script>
  // Bereich "Konto" (/account/<seite>): Erscheinungsbild, Benachrichtigungen, Offline verfügbar,
  // Geräte und App-Kennwörter, Wiederherstellungscodes und Über FerrumNix als eigene Seiten
  // statt Dialogen. Erreichbar über das Kontomenü oben rechts und auf dem Handy über "Mehr"; die
  // Leiste links nennt alle Seiten, die gerade offene ist hervorgehoben.
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import AppearancePanel from '../account/AppearancePanel.svelte'
  import PushPanel from '../account/PushPanel.svelte'
  import AlertsPanel from '../account/AlertsPanel.svelte'
  import OfflinePanel from '../account/OfflinePanel.svelte'
  import AppPasswordsPanel from '../account/AppPasswordsPanel.svelte'
  import RecoveryPanel from '../account/RecoveryPanel.svelte'
  import AboutPanel from '../account/AboutPanel.svelte'
  import PasswordPanel from '../account/PasswordPanel.svelte'
  import PasskeysPanel from '../account/PasskeysPanel.svelte'
  import NavigationPanel from '../account/NavigationPanel.svelte'
  import LanguagePanel from '../account/LanguagePanel.svelte'
  import { t } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { accountPagesFor, accountPage, accountPath } from '../../lib/account.js'

  let { me, onLogout, page = '' } = $props()

  let drawer = $state(false)
  let pages = $derived(accountPagesFor(me))
  let current = $derived(accountPage(page, me))
  let info = $derived(pages.find((p) => p.id === current))

  // Eine unbekannte oder nicht sichtbare Seite in der Adresszeile durch die gezeigte ersetzen.
  $effect(() => {
    const want = accountPath(current)
    if (page !== current && location.pathname !== want) history.replaceState(history.state, '', want)
  })

  function go(e, id) {
    e.preventDefault()
    drawer = false
    navigate(accountPath(id))
  }
</script>

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <nav class="side">
      <div class="who">
        <span class="avatar">{me.username.slice(0, 1).toUpperCase()}</span>
        <strong>{me.username}</strong>
      </div>
      {#each pages as p (p.id)}
        <a class="item" class:here={current === p.id} href={accountPath(p.id)} onclick={(e) => go(e, p.id)} aria-current={current === p.id ? 'page' : undefined}>
          <Icon name={p.icon} size={18} /><span>{t(p.label)}</span>
        </a>
      {/each}
    </nav>
  {/snippet}

  <PageBar icon={info.icon} title={t(info.label)} />

  <div class="card body" class:narrow={current !== 'notifications' && current !== 'about' && current !== 'devices' && current !== 'offline'}>
    {#key current}
      {#if current === 'appearance'}
        <AppearancePanel {me} />
      {:else if current === 'language'}
        <LanguagePanel {me} />
      {:else if current === 'navigation'}
        <NavigationPanel />
      {:else if current === 'password'}
        <PasswordPanel {me} />
      {:else if current === 'passkeys'}
        <PasskeysPanel {me} />
      {:else if current === 'notifications'}
        <PushPanel {me} />
        <AlertsPanel />
      {:else if current === 'offline'}
        <OfflinePanel />
      {:else if current === 'devices'}
        <AppPasswordsPanel {me} />
      {:else if current === 'recovery'}
        <RecoveryPanel {me} />
      {:else if current === 'about'}
        <AboutPanel />
      {/if}
    {/key}
  </div>
</AppFrame>

<style>
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .who {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 6px 12px 10px;
    min-width: 0;
  }

  .who strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .avatar {
    display: inline-grid;
    flex: none;
    place-items: center;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 700;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border-radius: 999px;
    color: var(--text);
    text-decoration: none;
  }

  .item span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .body {
    padding: 16px 18px 18px;
    max-width: 1100px;
  }

  /* Seiten mit kurzen Formularen nicht über die ganze Breite ziehen. */
  .body.narrow {
    max-width: 760px;
  }

  @media (max-width: 900px) {
    .body {
      padding: 12px;
    }
  }
</style>
