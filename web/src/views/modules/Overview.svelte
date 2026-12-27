<script>
  // Übersicht: die wichtigsten Angaben aus allen Teilen der App auf einen Blick, als Kacheln.
  // Welche Kacheln erscheinen und in welcher Reihenfolge, legt jedes Konto selbst fest
  // (users.dashboard); Kacheln für Administratoren und zu fehlenden Modulen fallen weg. Jede
  // Kachel lädt für sich; neu geladen wird beim Zurückkehren auf die Seite und alle 60 Sekunden,
  // solange sie sichtbar ist. Vertrag in docs/uebersicht-api.md.
  import GlobalSearch from '../overview/GlobalSearch.svelte'
  import { useSectionSearch, globalSearch, focusSearch } from '../../lib/searchstore.svelte.js'
  import SearchField from '../SearchField.svelte'
  import '../overview/tile.css'
  import { onMount } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import InboxTile from '../overview/InboxTile.svelte'
  import WatchTile from '../overview/WatchTile.svelte'
  import BackupTile from '../overview/BackupTile.svelte'
  import RecentTile from '../overview/RecentTile.svelte'
  import SystemTile from '../overview/SystemTile.svelte'
  import CustomizePage from '../overview/CustomizePage.svelte'
  import PageBar from '../PageBar.svelte'
  import { navigate } from '../../lib/router.svelte.js'
  import { nav, refreshPlugins } from '../../lib/navstate.svelte.js'
  import { get } from '../../lib/api.js'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { availableTiles, visibleTiles, arrangeColumns } from '../../lib/overview.js'
  import BooksTile from '../overview/BooksTile.svelte'
  import CalendarTile from '../overview/CalendarTile.svelte'
  import ShoppingTile from '../overview/ShoppingTile.svelte'
  import MailTile from '../overview/MailTile.svelte'
  import ClockTile from '../overview/ClockTile.svelte'
  import WeatherTile from '../overview/WeatherTile.svelte'
  import NoteTile from '../overview/NoteTile.svelte'
  import CalcTile from '../overview/CalcTile.svelte'
  import PluginTile from '../overview/PluginTile.svelte'

  // sub: "customize" zeigt die Seite Anpassen (/overview/customize) statt der Kacheln.
  let { me, onLogout, sub = '' } = $props()

  const components = { inbox: InboxTile, mail: MailTile, watch: WatchTile, backup: BackupTile, recent: RecentTile, books: BooksTile, calendar: CalendarTile, shopping: ShoppingTile, system: SystemTile, clock: ClockTile, weather: WeatherTile, note: NoteTile, calc: CalcTile }

  let modules = $state(null)
  // Globale Suche: in der Übersicht sucht das Suchfeld über alle Bereiche. Es steht in der
  // Kopfleiste (auf dem Handy in der Reihe darunter); das Suchwort in globalSearch.query teilt es
  // mit dem Feld der Schublade. Die Treffer erscheinen über den Kacheln.
  let gquery = $derived(globalSearch.query)
  $effect(() => useSectionSearch('overview', () => t('search.everywhere'), () => {}))
  let version = $state(0)
  let drawer = $state(false)
  let customizing = $derived(sub === 'customize')

  // Kacheln abgeschalteter Bereiche (Bereiche je Konto) fallen weg.
  let available = $derived(availableTiles(!!me?.isAdmin, modules, nav.sections, nav.plugins, currentLanguage()))
  let shown = $derived(visibleTiles(me?.dashboard, available))
  // Plugin-Kacheln: solange die Übersicht sichtbar ist, alle 30 Sekunden mit live anstoßen (die
  // Plugins messen dann öfter) und kurz darauf die frischen Werte holen; ebenso beim Öffnen, beim
  // Zurückkehren und über Neu laden.
  let pluginTiles = $derived(shown.some((tl) => tl.plugin))
  let lag = null
  function livePlugins() {
    if (document.visibilityState !== 'visible') return
    refreshPlugins(true)
    clearTimeout(lag)
    lag = setTimeout(() => refreshPlugins(), 5000)
  }
  $effect(() => {
    version
    if (!pluginTiles || customizing) return
    livePlugins()
    const timer = setInterval(livePlugins, 30000)
    return () => {
      clearInterval(timer)
      clearTimeout(lag)
    }
  })

  // Spalten wie eine Pinnwand: Breite messen, Zahl der Spalten daraus, Kacheln der Reihe nach
  // von links nach rechts verteilen; in jeder Spalte folgt die nächste direkt darunter. Ein
  // starres Raster machte jede Reihe so hoch wie ihre höchste Kachel.
  let gridWidth = $state(0)
  // Mit fester Spaltenzahl (dashboardColumns) bestimmt das Konto die Spalte jeder Kachel.
  let columns = $derived(arrangeColumns(shown, me?.dashboardColumns || 0, gridWidth))

  // Taste "/" setzt den Fokus in das Suchfeld der Kopfleiste (data-search-primary).
  function onkey(e) {
    const tag = e.target?.tagName
    if (customizing || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.target?.isContentEditable) return
    if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault()
      focusSearch()
    }
  }

  onMount(() => {
    get('/modules')
      .then((list) => (modules = list || []))
      .catch(() => (modules = []))

    const tick = setInterval(() => {
      if (document.visibilityState === 'visible') version++
    }, 60000)
    const onvis = () => {
      if (document.visibilityState === 'visible') version++
    }
    document.addEventListener('visibilitychange', onvis)
    return () => {
      clearInterval(tick)
      document.removeEventListener('visibilitychange', onvis)
    }
  })

  function saved(dashboard, cols) {
    me.dashboard = dashboard
    me.dashboardColumns = cols
    navigate('/overview')
  }

  function customize() {
    navigate('/overview/customize')
  }

</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet toolbar()}
    {#if !customizing}
    <h1 class="title">{t('overview.title')}</h1>
    <!-- Die Suche über alles: am Rechner füllt sie den freien Platz der Kopfleiste, auf dem
         Handy steht sie in der Werkzeugreihe unter der Kopfleiste. -->
    <div class="topsearch"><SearchField primary /></div>
    <div class="tool-group card">
      <button onclick={() => version++} title={t('overview.reload')} aria-label={t('overview.reload')}><Icon name="refresh" size={18} /></button>
      <button onclick={customize} disabled={!modules} title={t('overview.customize')}><Icon name="settings" size={18} /><span class="lbl">{t('overview.customize')}</span></button>
    </div>
    {/if}
  {/snippet}

  {#if customizing}
    <PageBar icon="settings" title={t('overview.customize')} onback={() => navigate('/overview')} backLabel={t('overview.title')} />
    {#if modules === null}
      <p class="dim">{t('app.loading')}</p>
    {:else}
      <div class="card customize">
        <CustomizePage {me} {available} onclose={() => navigate('/overview')} onsaved={saved} />
      </div>
    {/if}
  {:else if gquery.trim().length >= 2}
    <GlobalSearch query={gquery} {modules} />
  {/if}

  {#if customizing}
    <!-- Seite Anpassen: keine Kacheln darunter. -->
  {:else if modules === null}
    <p class="dim">{t('app.loading')}</p>
  {:else if shown.length === 0}
    <div class="empty card">
      <Icon name="dashboard" size={44} />
      <p>{t('overview.empty')}</p>
      <button class="accent" onclick={customize}>{t('overview.customize')}</button>
    </div>
  {:else}
    <div class="grid" bind:clientWidth={gridWidth}>
      {#each columns as col, ci (ci)}
        <div class="col">
          {#each col as tl (tl.id)}
            {#if tl.plugin}
              <PluginTile {tl} />
            {:else}
              {@const Tile = components[tl.id]}
              <Tile {me} {version} {modules} />
            {/if}
          {/each}
        </div>
      {/each}
    </div>
  {/if}
</AppFrame>


<style>

  .title {
    margin: 0;
    font-size: 1.2rem;
  }

  .topsearch {
    flex: 1 1 auto;
    min-width: 160px;
    margin-left: 12px;
  }

  /* So hoch wie die Werkzeuggruppe daneben. */
  .topsearch :global(.gsearch) {
    height: var(--bar-h, 44px);
  }

  .customize {
    max-width: 900px;
    padding: 14px 16px;
    margin-bottom: 16px;
  }

  .grid {
    display: flex;
    align-items: flex-start;
    gap: var(--gap-edge, 14px);
  }

  .col {
    display: flex;
    flex: 1 1 0;
    flex-direction: column;
    gap: var(--gap-edge, 14px);
    min-width: 0;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    margin: 0;
    padding: 60px 16px;
    color: var(--text-dim);
    text-align: center;
  }

  .empty p {
    margin: 0;
  }

  /* Auf dem Handy ist die Werkzeugreihe seitlich rollbar und ihre Kinder schrumpfen nicht: das
     Feld bekommt eine feste Grundbreite und wächst in den Rest der Reihe. */
  @media (max-width: 900px) {
    .topsearch {
      flex: 1 0 190px;
      margin-left: 0;
    }
  }
</style>
