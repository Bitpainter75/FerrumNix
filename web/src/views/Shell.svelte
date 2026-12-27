<script>
  // Verteilt auf die Seiten. Die Ablage ist die Startseite und bringt ihre eigene linke Leiste
  // mit, ebenso Übersicht, Lesezeichen und Beobachten; Verwaltungsseiten (Konten, System) bekommen eine schlichte
  // Leiste mit dem Weg zurück.
  import { onMount, untrack } from 'svelte'
  import { get } from '../lib/api.js'
  import { t, currentLanguage } from '../lib/i18n.js'
  import { route, navigate } from '../lib/router.svelte.js'
  import { modulePath, legacyPath } from '../lib/routes.js'
  import AppFrame from './AppFrame.svelte'
  import Icon from './Icon.svelte'
  import PageBar from './PageBar.svelte'
  import Files from './modules/Files.svelte'
  import System from './modules/System.svelte'
  import Accounts from './modules/Accounts.svelte'
  import Settings from './modules/Settings.svelte'
  import Backup from './modules/Backup.svelte'
  import Deploy from './modules/Deploy.svelte'
  import ConnectionsPage from './deploy/ConnectionsPage.svelte'
  import AreasPage from './AreasPage.svelte'
  import PluginsPage from './PluginsPage.svelte'
  import PluginPage from './PluginPage.svelte'
  import { pluginsAdminPath } from '../lib/plugins.js'
  import { connectionsPath } from '../lib/remote.js'
  import Bookmarks from './modules/Bookmarks.svelte'
  import Watch from './modules/Watch.svelte'
  import Vault from './modules/Vault.svelte'
  import Overview from './modules/Overview.svelte'
  import Books from './modules/Books.svelte'
  import Photos from './modules/Photos.svelte'
  import Contacts from './modules/Contacts.svelte'
  import Mail from './modules/Mail.svelte'
  import Calendar from './modules/Calendar.svelte'
  import Shopping from './modules/Shopping.svelte'
  import Music from './modules/Music.svelte'
  import Account from './modules/Account.svelte'
  import PlayerHost from './music/PlayerHost.svelte'
  import OfficeOverlay from './OfficeOverlay.svelte'
  import ProgressCard from './files/ProgressCard.svelte'
  import { uploads } from '../lib/uploads.svelte.js'
  import { resumeFileOps } from '../lib/progress.svelte.js'
  import WikiPage from './wiki/WikiPage.svelte'
  import { backupPages, backupPath, pageOf } from '../lib/backup.js'
  import SectionOff from './SectionOff.svelte'
  import { routeSection, startPath } from '../lib/sections.js'
  import { railEntries, visibleRail } from '../lib/appnav.js'
  import { nav, hasSection } from '../lib/navstate.svelte.js'
  import { wikiData } from '../lib/wikistore.svelte.js'

  let { me, onLogout } = $props()
  let modules = $state([])

  // Seiten der Verwaltung. Ein Modul ohne Eintrag zeigt einen Hinweis statt einer Seite.
  const pages = { system: System, accounts: Accounts, settings: Settings, backup: Backup, deploy: Deploy }
  // Seiten mit eigener Leiste (Neu, Werkzeuge); für die übrigen setzt Shell eine schlichte.
  const ownBar = new Set(['backup', 'accounts', 'deploy'])

  onMount(async () => {
    modules = await get('/modules').catch(() => [])
  })

  // Aktionen der Ablage, die noch im Hintergrund laufen (etwa nach dem Neuladen), wieder anzeigen.
  onMount(() => {
    if (hasSection('files')) resumeFileOps()
  })

  // Neuladen oder Schließen des Fensters bräche ein laufendes Hochladen ab: der Browser fragt nach.
  function onbeforeunload(e) {
    if (uploads.stats.active) e.preventDefault()
  }

  let current = $derived(route.current)
  let isFiles = $derived(current.view === 'home' || (current.view === 'module' && current.id === 'files'))
  let isBookmarks = $derived(current.view === 'module' && current.id === 'bookmarks')
  let isWatch = $derived(current.view === 'module' && current.id === 'watch')
  let isVault = $derived(current.view === 'module' && current.id === 'vault')
  let active = $derived(current.view === 'module' ? modules.find((m) => m.id === current.id) : null)
  // "Bereiche" (/m/areas) ist eine Seite unter Einstellungen ohne eigenes Modul, nur für
  // Administratoren; die frühere Adresse in der Ablage (/m/files/areas) zeigt sie ebenfalls
  // (parseRoute) und wird in der Adresszeile ersetzt.
  let isAreas = $derived(current.view === 'module' && current.id === 'areas')
  // "Plugins" (/m/plugins) ist wie "Bereiche" eine Seite unter Einstellungen ohne eigenes Modul,
  // nur für Administratoren (internal/plugins).
  let isPlugins = $derived(current.view === 'module' && current.id === 'plugins' && !!me.isAdmin)
  $effect(() => {
    current
    const next = legacyPath(location.pathname)
    if (next) history.replaceState(history.state, '', next + location.search)
  })
  // Backup hat einen eigenen Abschnitt mit Unterseiten statt eines Eintrags unter Verwaltung.
  let adminModules = $derived(modules.filter((m) => m.id !== 'files' && m.id !== 'backup' && m.id !== 'bookmarks' && m.id !== 'watch' && m.id !== 'contacts' && m.id !== 'calendar' && m.id !== 'mail' && m.id !== 'music' && m.id !== 'lyrion' && m.id !== 'widgets' && m.id !== 'vault' && m.id !== 'shopping'))
  let backupPage = $derived(active?.id === 'backup' ? pageOf(current.rest).page : null)
  // "Verbindungen" (SFTP für die Zwei-Fenster-Ansicht) ist eine Unterseite des Moduls deploy
  // mit eigenem Eintrag in der Leiste.
  let connectionsPage = $derived(active?.id === 'deploy' && (current.rest || '').split('?')[0] === 'connections')

  // Bereiche je Konto: eine Adresse eines abgeschalteten Bereichs zeigt einen ruhigen Hinweis.
  // Ist die Ablage aus, führt die Startseite (/) auf die Übersicht oder den ersten
  // freigeschalteten Bereich; ist gar nichts frei, steht dort der Hinweis ohne Bereich.
  let needed = $derived(routeSection(current))
  let start = $derived(startPath(visibleRail(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()), nav.layout), nav.sections))
  // Hat das Konto die Ablage in der Navigation ausgeblendet, beginnt die App beim nächsten
  // sichtbaren Eintrag. Nur beim Einstieg über / (die Ablage bleibt eingeschaltet und über / bzw.
  // Links weiter erreichbar); gewartet wird auf die Module, damit der Eintrag feststeht.
  let enteredHome = !!untrack(() => current.view === 'home')
  $effect(() => {
    if (!enteredHome) return
    if (current.view !== 'home') {
      enteredHome = false
      return
    }
    if (!hasSection('files') || nav.modules === null) return
    enteredHome = false
    if (start && start !== '/') {
      history.replaceState(history.state, '', start)
      navigate(start)
    }
  })
  let homeElsewhere = $derived(current.view === 'home' && !hasSection('files'))
  let blocked = $derived(!!needed && !hasSection(needed) && !homeElsewhere)
  $effect(() => {
    if (homeElsewhere && start && start !== '/') {
      history.replaceState(history.state, '', start)
      navigate(start)
    }
  })

  function label(m) {
    const key = 'module.' + m.id
    const text = t(key)
    return text === key ? m.name : text
  }

  function go(e, path) {
    e.preventDefault()
    navigate(path)
  }
</script>

<svelte:window {onbeforeunload} />

{#if homeElsewhere}
  {#if !start}<SectionOff {me} {onLogout} />{/if}
{:else if blocked}
  <SectionOff {me} {onLogout} section={needed} start={start === location.pathname ? '' : start} />
{:else if current.view === 'plugin'}
  {#key current.id}<PluginPage {me} {onLogout} id={current.id} rest={current.rest} />{/key}
{:else if current.view === 'overview'}
  <Overview {me} {onLogout} sub={current.sub || ''} />
{:else if current.view === 'account'}
  <Account {me} {onLogout} page={current.page} />
{:else if current.view === 'books'}
  <Books {me} {onLogout} query={current.query} />
{:else if current.view === 'photos'}
  <Photos {me} {onLogout} query={current.query} />
{:else if current.view === 'contacts'}
  <Contacts {me} {onLogout} sub={current.sub || ''} />
{:else if current.view === 'mail'}
  <Mail {me} {onLogout} query={current.query} sub={current.sub || ''} />
{:else if current.view === 'music'}
  <Music {me} {onLogout} query={current.query} />
{:else if current.view === 'calendar'}
  <Calendar {me} {onLogout} query={current.query} sub={current.sub || ''} />
{:else if current.view === 'shopping'}
  <Shopping {me} {onLogout} query={current.query} sub={current.sub || ''} />
{:else if current.view === 'wiki'}
  {#key current.id}<WikiPage {me} {onLogout} id={current.id} page={current.page} subpage={current.tab || ''} />{/key}
{:else if isFiles}
  <Files {me} {onLogout} rest={current.view === 'home' ? '' : current.rest} />
{:else if isBookmarks}
  <Bookmarks {me} {onLogout} rest={current.rest} />
{:else if isWatch}
  <Watch {me} {onLogout} rest={current.rest} />
{:else if isVault}
  <Vault {me} {onLogout} rest={current.rest} />
{:else}
  <AppFrame {me} {onLogout}>
    {#snippet sidebar()}
      <nav class="nav">
        {#if active?.id === 'backup'}
          <!-- Backup hat einen eigenen Eintrag in der Symbolleiste (Patrick, 2026-12-11). -->
          <div class="section">{t('module.backup')}</div>
          {#each backupPages as p (p.id)}
            <a href={backupPath(p.id)} class:active={backupPage === p.id} onclick={(e) => go(e, backupPath(p.id))}>
              <Icon name={p.icon} />{t(p.label)}
            </a>
          {/each}
        {:else}
        <div class="section">{t('frame.admin')}</div>
        {#each adminModules as m (m.id)}
          <a href={modulePath(m.id)} class:active={active?.id === m.id && !(m.id === 'deploy' && connectionsPage)} onclick={(e) => go(e, modulePath(m.id))}>
            <Icon name={m.icon} />{label(m)}
          </a>
          {#if m.id === 'accounts' && me.isAdmin}
            <a href="/m/areas" class:active={isAreas} onclick={(e) => go(e, '/m/areas')}>
              <Icon name="layers" />{t('files.areas')}
            </a>
          {/if}
          {#if m.id === 'deploy'}
            <a href={connectionsPath} class:active={connectionsPage} onclick={(e) => go(e, connectionsPath)}>
              <Icon name="cloud" />{t('connections.title')}
            </a>
          {/if}
        {/each}
        {#if me.isAdmin}
          <a href={pluginsAdminPath} class:active={isPlugins} onclick={(e) => go(e, pluginsAdminPath)}>
            <Icon name="puzzle" />{t('plugins.title')}
          </a>
        {/if}
        {/if}
      </nav>
    {/snippet}
    <!-- Leiste über dem Inhalt wie in den übrigen Bereichen (PageBar, am Rechner ab 1100 px in
         der Kopfleiste). Seiten mit "Neu" oder Werkzeugen bringen eine eigene mit (ownBar). -->
    {#if current.view === 'module' && active && !ownBar.has(active.id)}
      <PageBar icon={active?.icon} title={active ? label(active) : ""} />
    {/if}
    <div class="page" class:wide={backupPage !== null}>
      {#if isAreas}
        <AreasPage {me} />
      {:else if isPlugins}
        <PluginsPage />
      {:else if current.view === 'module' && active}
        {@const Page = connectionsPage ? ConnectionsPage : pages[active.id]}
        {#if Page}<Page {me} rest={current.rest} icon={active?.icon} title={active ? label(active) : ""} />{:else}<p class="dim">{t('module.missing')}</p>{/if}
      {:else if modules.length === 0}
        <p class="dim">{t('app.loading')}</p>
      {:else}
        <p class="dim">{t('notfound')}</p>
      {/if}
    </div>
  </AppFrame>
{/if}

<!-- Der Player lebt über allen Seiten und läuft beim Blättern weiter (nur mit Musik). -->
{#if hasSection('music')}<PlayerHost />{/if}
<!-- Office-Editor als Ebene über der App, damit der Player weiterläuft. -->
<OfficeOverlay />
<!-- Hochladen und lange Aktionen der Ablage: in jedem Bereich sichtbar. -->
<ProgressCard />

<style>
  .nav {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .nav a {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 9px 12px;
    border-radius: 999px;
    color: var(--text);
    text-decoration: none;
  }

  .nav a:hover {
    background: var(--surface-2);
  }

  .nav a.active {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .section {
    margin: 16px 12px 6px;
    color: var(--text-dim);
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  /* Ohne Abstand oben: so beginnt der Inhalt auf derselben Linie wie die Detailleisten
     (--panel-top) und die Leiste über dem Inhalt. */
  .page {
    padding: 0 4px 8px;
    max-width: 1100px;
  }

  /* Backup nutzt die ganze Breite: Übersicht und Pläne haben die Detailleiste am rechten
     Fensterrand, sonst stünde sie mitten im Fenster. */
  .page.wide {
    flex: 1;
    display: flex;
    flex-direction: column;
    max-width: none;
    padding: 0;
  }
</style>
