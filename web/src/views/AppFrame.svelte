<script>
  // Rahmen jeder Seite: links die Leiste (auf dem Handy als ausklappbare Schublade), oben die
  // Kopfleiste mit dem Werkzeugteil der Seite, rechts Hinweise, Erscheinungsbild, Verwaltung und
  // Konto.
  import { forgetVault } from '../lib/vaultstore.svelte.js'
  import { headerbar, topbarContent } from '../lib/headerbar.svelte.js'
  import Resizer from './Resizer.svelte'
  import { panelWidth } from '../lib/panels.svelte.js'
  import Icon from './Icon.svelte'
  import Menu from './Menu.svelte'
  import NotificationBell from './NotificationBell.svelte'
  import RecoveryBanner from './RecoveryBanner.svelte'
  import { offline, forgetAll, pendingWrites, jobVisible } from '../lib/offlinestore.svelte.js'
  import { askConfirm } from '../lib/ask.svelte.js'
  import { t, languages, currentLanguage } from '../lib/i18n.js'
  import { post } from '../lib/api.js'
  import { clearAppBadge } from '../lib/appbadge.js'
  import { navigate, route } from '../lib/router.svelte.js'
  import { mayLeave } from '../lib/leaveguard.js'
  import { untrack } from 'svelte'
  import SearchField from './SearchField.svelte'
  import WorkbenchRail from './WorkbenchRail.svelte'
  import WorkbenchStatus from './WorkbenchStatus.svelte'
  import { activeNav, barActive, bottomTabs, railActive, railEntries, visibleRail } from '../lib/appnav.js'
  import { nav, enterSection } from '../lib/navstate.svelte.js'
  import { badgeCount, badgeOf, badgeText, moreCount } from '../lib/navseen.js'
  import { wikiData } from '../lib/wikistore.svelte.js'
  import { helpUrlForRoute, isHelpKey } from '../lib/help.js'
  import { uploads } from '../lib/uploads.svelte.js'
  import { accountPath, accountPagesFor } from '../lib/account.js'
  import { clearSections, openFromMenu } from '../lib/sectionmemory.svelte.js'
  import { saveAndClose } from '../lib/player.svelte.js'

  // navPanel: Name der Leistenbreite (panels.svelte.js); die Wiki-Ansicht hat eine eigene.
  // fitDesk: am Rechner füllt die Seite genau die Höhe des Fensters und rollt nur innen (Zwei-Fenster-
  // Ansicht der Ablage). fitPhone: auf dem Handy reicht die Seite ohne Rand bis zur unteren Leiste
  // bzw. zum Player (Listen mit eigenem Rollbereich wie Mail, Kontakte, Kalender).
  let { me, onLogout, sidebar, toolbar, children, drawer = $bindable(false), navPanel = 'nav', fitDesk = false, fitPhone = false } = $props()

  // Bei jedem Wechsel der Route schließt die Schublade auf dem Handy, auch wenn die Navigation
  // aus dem gemeinsamen Block (AppNav) kam, der von der Schublade nichts weiß.
  $effect(() => {
    route.current
    untrack(() => (drawer = false))
  })

  // Was der Werkzeugteil der Kopfleiste zeigt: Auswahl, Leiste der Seite (am Rechner ab 1100 px
  // über HeaderSlot) oder die eigenen Werkzeuge der Seite.
  let topMode = $derived(topbarContent({ selection: !!headerbar.snippet, bar: !!headerbar.bar, dragging: headerbar.dragging }))

  // Mit Auswahl am Rechner: hinter der Auswahlleiste bleiben die Werkzeuggruppen der Seite stehen
  // (Aktualisieren, Details, Ansicht, Sortieren), solange die Auswahlleiste mit allen
  // Beschriftungen und die Werkzeuge zusammen in die Reihe passen; sonst gehört der Platz der
  // Auswahl. Die volle Breite der Auswahlleiste meldet SelectionBar in data-full.
  let selRow = $state(null)
  let hideTools = $state(false)
  let toolsWidth = 0
  function fitTools() {
    if (!selRow) return
    const sel = selRow.querySelector('.selbar')
    const tools = selRow.querySelector('.tools-only')
    if (tools) toolsWidth = tools.scrollWidth
    const full = Number(sel?.dataset.full) || sel?.scrollWidth || 0
    const next = !toolsWidth || full + toolsWidth + 12 > selRow.clientWidth
    if (next !== hideTools) hideTools = next
  }
  $effect(() => {
    const row = selRow
    if (!row) return
    let frame = 0
    const schedule = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(fitTools)
    }
    schedule()
    const ro = new ResizeObserver(schedule)
    ro.observe(row)
    const mo = new MutationObserver(schedule)
    mo.observe(row, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-full'] })
    return () => {
      ro.disconnect()
      mo.disconnect()
      cancelAnimationFrame(frame)
    }
  })

  // Ziehen innerhalb der App (nicht Dateien aus dem System): solange zeigt die Kopfleiste wieder
  // die Leiste mit den Brotkrumen, auch wenn eine Auswahl läuft. Erst nach dem Ereignis setzen,
  // eine Änderung im DOM während dragstart bricht das Ziehen in manchen Browsern ab.
  function onDragStart(e) {
    if (e.dataTransfer?.types?.includes('Files')) return
    setTimeout(() => (headerbar.dragging = true), 0)
  }
  // Dateien aus dem System über der Kopfleiste: was dort niemand annimmt, öffnet der Browser sonst
  // als eigene Seite.
  function topDragover(e) {
    if (e.defaultPrevented || !e.dataTransfer?.types?.includes('Files')) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'none'
  }
  function topDrop(e) {
    if (!e.defaultPrevented && e.dataTransfer?.types?.includes('Files')) e.preventDefault()
  }
  function onDragDone() {
    if (headerbar.dragging) headerbar.dragging = false
  }

  async function logout() {
    // Offline gespeicherte Inhalte gehören nicht auf ein abgemeldetes Gerät. Noch nicht gesendete
    // Schreibvorgänge (etwa Lesestand) gingen dabei verloren: vorher fragen.
    const pending = pendingWrites()
    if (pending && !(await askConfirm(t('offline.logoutPending', { n: pending })))) return
    if (uploads.stats.active && !(await askConfirm(t('files.uploadLogout')))) return
    if (!(await mayLeave())) return
    clearSections()
    await saveAndClose()
    await forgetAll().catch(() => {})
    forgetVault()
    clearAppBadge()
    await post('/logout').catch(() => {})
    onLogout()
  }

  // Schreibknöpfe mit data-write sind ausgegraut, solange die Oberfläche offline liest.
  $effect(() => {
    document.body.classList.toggle('fnx-offline', offline.active)
  })

  function go(path) {
    drawer = false
    navigate(path)
  }

  // Sprache als Einstellung des Kontos: gilt auf jedem Gerät. "Wie der Browser" löscht die
  // eigene Wahl.
  let rail = $derived(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()))
  let railHere = $derived(railActive(activeNav(route.current)))
  // Das Konto hat keinen Eintrag in der Symbolleiste, aber einen Namen über seiner Leiste.
  const labelOf = (id) => rail.find((e) => e.id === id)?.label || (id === 'account' ? 'account.title' : '')
  let sectionLabel = $derived(labelOf(barActive(activeNav(route.current), shown)))
  // Untere Leiste auf dem Handy: die eigene Auswahl oder die ersten vier sichtbaren Abschnitte des
  // Hauptmenüs (Seite "Navigation"), dazu "Mehr" (Schublade mit allen sichtbaren).
  let shown = $derived(visibleRail(rail, nav.layout))
  let tabs = $derived(bottomTabs(rail, nav.layout))
  let tabHere = $derived(barActive(activeNav(route.current), tabs))
  // Name oben auf dem Handy: wie der hervorgehobene Eintrag unten, sonst wie in der Schublade.
  let phoneLabel = $derived(tabHere === railHere ? sectionLabel : labelOf(tabHere))
  // Zahl an "Mehr": was in sichtbaren Abschnitten neu ist, die nicht in der unteren Leiste stehen.
  let moreN = $derived(moreCount(shown, tabs, nav.fresh, railHere))

  // Öffnen und Verlassen eines Abschnitts mit Zahl gilt als Besuch (lib/navseen.js).
  $effect(() => {
    enterSection(railHere)
  })

  // Hilfe: das eingebaute Handbuch in der Sprache der Oberfläche, beim Kapitel der offenen Seite,
  // in einem neuen Tab. F1 öffnet es von überall (die Zwei-Fenster-Ansicht belegt F1 nicht).
  let helpHref = $derived(helpUrlForRoute(currentLanguage(), route.current, nav.sections))
  function openHelp() {
    window.open(helpHref, '_blank', 'noopener')
  }
  function onKey(e) {
    if (e.defaultPrevented || !isHelpKey(e)) return
    e.preventDefault()
    openHelp()
  }

  // Die Einträge des Kontos führen auf die Seiten unter /account (lib/account.js).
  let accountHere = $derived(route.current.view === 'account' ? route.current.page || 'appearance' : '')
  // Alle Seiten aus derselben Liste wie die Leiste des Kontos, damit im Menü keine fehlt.
  const userPage = (p) => ({
    icon: p.icon,
    // Sprache: die gewählte gleich dahinter (Patrick, 2026-12-11).
    label: t(p.label) + (p.id === 'language' ? ': ' + (languages.find((l) => l.code === me.language)?.name || t('frame.languageBrowser')) : ''),
    active: accountHere === p.id,
    action: () => go(accountPath(p.id)),
  })
  let userItems = $derived([
    ...accountPagesFor(me).filter((p) => p.id !== 'about').map(userPage),
    { icon: 'help', label: t('help.title'), action: openHelp },
    ...accountPagesFor(me).filter((p) => p.id === 'about').map(userPage),
    { divider: true },
    { icon: 'logout', label: t('nav.logout'), action: logout },
  ])
</script>

<svelte:window onkeydown={onKey} ondragstart={onDragStart} ondragend={onDragDone} ondrop={onDragDone} onmousemove={onDragDone} />

<div class="frame" class:merged={!!headerbar.bar} class:fit-desk={fitDesk} class:fit-phone={fitPhone} style="--nav-width: {panelWidth(navPanel)}px">
  <aside class="rail-col"><WorkbenchRail /></aside>
  <aside class="side" class:open={drawer} class:empty={!sidebar}>
    <Resizer name={navPanel} side="left" label={t('panel.resize')} />
    <div class="side-head"><SearchField onsubmit={() => (drawer = false)} /></div>
    <div class="drawer-grid"><WorkbenchRail grid={!sidebar} column={!!sidebar} {helpHref} account onpick={() => (drawer = false)} /></div>
    {#if sectionLabel}<div class="section-label">{t(sectionLabel)}</div>{/if}
    <div class="side-body">{@render sidebar?.()}</div>
  </aside>
  {#if drawer}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div class="scrim" role="presentation" onclick={() => (drawer = false)}></div>
  {/if}

  <div class="main">
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <header class="top" ondragover={topDragover} ondrop={topDrop}>
      <button class="icon-btn burger" onclick={() => (drawer = !drawer)} aria-label="menu"><Icon name="menu" /></button>
      {#if phoneLabel}<span class="mtitle">{t(phoneLabel)}</span>{/if}
      <div class="tools">
        {#if topMode === 'bar'}
          <!-- Absicherung: beim Wechsel der Seite kann die Leiste der alten Seite noch einmal
               gezeichnet werden, während deren Daten schon fehlen. Ein Fehler darin darf nie die
               ganze Seite anhalten (so blieb etwa der Weg von den Einstellungen zur Übersicht
               hängen); dann bleibt die Leiste einen Augenblick leer. -->
          <div class="hbar"><svelte:boundary>{@render headerbar.bar?.()}{#snippet failed()}{/snippet}</svelte:boundary></div>
        {:else if headerbar.bar && headerbar.snippet}
          <div class="selrow" bind:this={selRow}>
            <svelte:boundary>{@render headerbar.snippet?.()}{#snippet failed()}{/snippet}</svelte:boundary>
            {#if !hideTools}
              <div class="tools-only"><svelte:boundary>{@render headerbar.bar?.()}{#snippet failed()}{/snippet}</svelte:boundary></div>
            {/if}
          </div>
        {:else}
          {#if !headerbar.bar}{@render toolbar?.()}{/if}
          {#if headerbar.snippet}<svelte:boundary>{@render headerbar.snippet?.()}{#snippet failed()}{/snippet}</svelte:boundary>{/if}
        {/if}
      </div>
      <div class="right">
        {#if offline.active}
          <button class="offline-chip" title={t(railHere === 'shopping' ? 'shopping.offlineHint' : 'offline.readOnlyHint')} onclick={() => go(accountPath('offline'))}>{t(railHere === 'shopping' ? 'shopping.offline' : 'offline.readOnly')}</button>
        {/if}
        {#if jobVisible(offline.job)}
          <button class="offline-job" title={t('offline.downloading')} onclick={() => go(accountPath('offline'))}>
            <Icon name="download" size={16} />{offline.job.total ? Math.round((100 * offline.job.done) / offline.job.total) + ' %' : '...'}
          </button>
        {/if}
        <NotificationBell />
        <Menu items={userItems} align="right" header={me.username}>
          {#snippet trigger()}<span class="avatar" title={me.username}>{me.username.slice(0, 1).toUpperCase()}</span>{/snippet}
        </Menu>
      </div>
    </header>
    <RecoveryBanner {me} onopen={() => go(accountPath('recovery'))} />
    <main class="content">{@render children?.()}</main>
  </div>
</div>

<div class="wb-status"><WorkbenchStatus /></div>
  <nav class="tabbar" aria-label={t('nav.all')}>
    {#each tabs as e (e.id)}
      {@const n = badgeCount(badgeOf(e, tabs), nav.fresh, railHere)}
      <button class:here={tabHere === e.id} onclick={() => { drawer = false; openFromMenu(e, tabHere === e.id, tabs) }}>
        <span class="tab-ico"><Icon name={e.icon} size={22} />{#if n > 0}<span class="tab-badge">{badgeText(n)}</span>{/if}</span><span>{t(e.label)}</span>
      </button>
    {/each}
    <button class:here={drawer} onclick={() => (drawer = !drawer)}>
      <span class="tab-ico"><Icon name="more" size={22} />{#if moreN > 0}<span class="tab-badge">{badgeText(moreN)}</span>{/if}</span><span>{t('nav.more')}</span>
    </button>
  </nav>


<style>
  .offline-chip {
    padding: 4px 10px;
    border: 1px solid var(--warning, #d97706);
    border-radius: 999px;
    background: transparent;
    color: var(--warning, #d97706);
    font-size: 0.82rem;
    font-weight: 600;
    white-space: nowrap;
  }

  .offline-job {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
    border: none;
    background: none;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .frame {
    /* Höhe, die eine Seite mit eigenem Rollbereich am Rechner füllt (Mail, Kontakte, Kalender):
       Fenster ohne Kopfleiste, Statusleiste, Player, Abstand oben und unten und ohne die Leiste
       über dem Inhalt, solange sie nicht in der Kopfleiste steht. */
    --page-fill: calc(100dvh - var(--topbar) - var(--statusbar, 0px) - var(--player-space, 0px) - 12px - var(--gap-edge) - var(--pagebar-space));
    /* Detailleisten rechts (Ablage, Dokumente, Beobachten): Oberkante wie der Inhalt unter der
       Kopfleiste (12 px Abstand, auch beim Rollen), Unterkante wie die Inhaltsfläche links über
       Statusleiste und Player. */
    --panel-top: calc(var(--topbar) + 12px);
    --panel-fill: calc(100dvh - var(--topbar) - 12px - var(--statusbar, 0px) - var(--player-space, 0px) - var(--gap-edge));
    display: flex;
    min-height: 100vh;
    min-height: 100dvh;
    /* Platz für Player-Leiste (--player-space setzt PlayerHost, sonst 0) und Statusleiste. */
    padding-bottom: calc(var(--player-space, 0px) + var(--statusbar, 0px));
  }

  .side {
    position: sticky;
    top: 0;
    height: calc(100vh - var(--player-space, 0px));
    height: calc(100dvh - var(--player-space, 0px));
    /* Breite verstellbar (Griff an der Kante); höchstens 30 % des Fensters, damit die Mitte
       auch bei schmalem Fenster breit genug bleibt. */
    width: min(var(--nav-width), 30vw);
    flex: none;
    display: flex;
    flex-direction: column;
    padding: 14px 12px var(--gap-edge);
    overflow: hidden;
  }

  .side-body {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    margin-top: 6px;
  }

  .main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .top {
    position: sticky;
    top: 0;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: 10px;
    height: var(--topbar);
    padding: 0 16px 0 4px;
    background: var(--bg);
  }

  .tools {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .right {
    flex: none;
    display: flex;
    align-items: center;
    gap: 4px;
  }

  /* Leiste der Seite in der Kopfleiste (am Rechner ab 1100 px, views/HeaderSlot.svelte): nimmt
     die ganze Breite links von Glocke und Konto; ihr eigener Abstand nach unten entfällt. */
  .hbar {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
  }

  .top .hbar > :global(*) {
    flex: 1;
    min-width: 0;
    margin: 0;
  }

  /* Auswahl mit den Werkzeugen der Seite dahinter: die Auswahlleiste links, die Werkzeuggruppen
     rechts daneben. Von der Leiste der Seite bleiben nur die Werkzeuggruppen (.tool-group) und
     was sie enthält; Neu, Titel und Brotkrumen sind ausgeblendet. */
  .selrow {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
  }

  .selrow > :global(.selbar) {
    flex: 0 1 auto;
  }

  .tools-only {
    flex: none;
    display: flex;
    align-items: center;
    margin-left: auto;
  }

  .tools-only :global(*:not(.tool-group):not(:has(.tool-group)):not(.tool-group *)) {
    display: none !important;
  }

  .tools-only :global(:has(.tool-group):not(.tool-group *)) {
    display: flex !important;
    flex: none !important;
    gap: 8px;
    min-width: 0;
    margin: 0 !important;
    padding: 0 !important;
    border: none !important;
    background: none !important;
    width: auto !important;
  }

  /* Ohne zweite Leiste rechnen Seiten mit fester Höhe (Mail, Kontakte, Kalender) ohne sie. */
  .frame.merged {
    --pagebar-space: 0px;
  }

  .icon-btn {
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .icon-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .avatar {
    display: inline-grid;
    place-items: center;
    width: 34px;
    height: 34px;
    margin-left: 4px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 700;
    cursor: pointer;
  }

  .burger {
    display: none;
  }

  /* Die Seite füllt die Höhe bis zum unteren Rand; so endet ihre Fläche auf derselben Linie
     wie die linke Leiste. */
  .content {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    padding: 0 16px var(--gap-edge) 4px;
  }

  .scrim {
    display: none;
  }

  /* Seite füllt genau die Höhe (fitDesk): der Rahmen ist so hoch wie das Fenster (Player und
     Statusleiste stecken in seinem unteren Innenabstand), Kopfleiste und Hinweise nehmen ihren
     Platz, der Inhalt den Rest; min-height 0 erlaubt das Schrumpfen, gerollt wird innen. */
  @media (min-width: 901px) {
    .frame.fit-desk {
      height: 100vh;
      height: 100dvh;
    }

    .fit-desk .main,
    .fit-desk .content {
      min-height: 0;
    }
  }

  /* Gestaltung "Werkbank": Symbolleiste links, Bereichsleiste mit Kopf, Statusleiste unten. */
  .rail-col {
    position: sticky;
    top: 0;
    z-index: 25;
    width: var(--rail, 64px);
    height: calc(100dvh - var(--player-space, 0px) - var(--statusbar, 0px));
    flex: none;
    border-right: 1px solid var(--border);
    background: var(--bg);
  }

  .side {
    height: calc(100dvh - var(--player-space, 0px) - var(--statusbar, 0px));
    padding-top: 0;
    border-right: 1px solid var(--border);
    background: var(--input);
  }

  /* Suchfeld ganz oben, auf Höhe der Kopfleiste; darunter der Name des Abschnitts. */
  .side-head {
    display: flex;
    align-items: center;
    height: var(--topbar);
    flex: none;
  }

  .section-label {
    margin: 10px 10px 2px;
    color: var(--text-dim);
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.12em;
    text-transform: uppercase;
  }

  /* Seiten ohne eigene Leiste (Übersicht): auf dem Rechner keine leere Spalte. */
  .side.empty {
    display: none;
  }

  .mtitle {
    display: none;
  }

  .drawer-grid,
  .tabbar {
    display: none;
  }

  .top {
    padding-left: 16px;
    border-bottom: 1px solid var(--border);
  }

  .content {
    padding-top: 12px;
    padding-left: 16px;
  }

  .wb-status {
    position: fixed;
    left: 0;
    right: 0;
    bottom: var(--player-space, 0px);
    z-index: 30;
  }

  @media (max-width: 900px) {
    .rail-col,
    .wb-status,
    .section-label {
      display: none;
    }

    /* Die Suche über alles steht auf dem Handy oben in der Schublade hinter dem Menü. */
    .side-head {
      height: auto;
      padding: calc(env(safe-area-inset-top) + 10px) 12px 8px;
    }

    .side.empty {
      display: flex;
    }


    .frame {
      padding-bottom: calc(var(--player-space, 0px) + var(--bottom-nav, 0px));
      /* Ragt doch einmal etwas über den Rand, wird sonst die ganze Seite breiter als der Schirm, und
         Player-Leiste und untere Leiste mit ihr. clip statt hidden: position: sticky bleibt. */
      overflow-x: clip;
    }

    .drawer-grid {
      display: block;
    }

    /* Seiten mit eigener Leiste: die Abschnitte als schmale Spalte links, die Leiste der Seite
       daneben über die ganze Höhe (Issue 20; als Raster darüber blieben dem Ordnerbaum nur
       wenige Zeilen). Seiten ohne eigene Leiste behalten das große Raster. */
    .side:not(.empty) {
      display: grid;
      grid-template-columns: 52px minmax(0, 1fr);
      grid-template-rows: auto minmax(0, 1fr);
      padding: 0;
    }

    .side:not(.empty) .side-head {
      grid-column: 1 / -1;
      border-bottom: 1px solid var(--border);
    }

    .side:not(.empty) .drawer-grid {
      min-height: 0;
      border-right: 1px solid var(--border);
    }

    .side:not(.empty) .side-body {
      margin-top: 0;
      padding: 8px 8px 12px;
      overscroll-behavior: contain;
    }

    .side {
      height: auto;
      padding-top: 12px;
    }

    .tabbar {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      z-index: 40;
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(0, 1fr));
      height: var(--bottom-nav, 60px);
      padding-bottom: env(safe-area-inset-bottom);
      box-sizing: border-box;
      border-top: 1px solid var(--border);
      background: var(--bg);
    }

    .tabbar button {
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      gap: 3px;
      min-height: 48px;
      border: none;
      background: none;
      color: var(--text-dim);
      font-size: 0.7rem;
    }

    .tabbar button.here {
      color: var(--accent);
    }

    .tab-ico {
      position: relative;
      display: inline-flex;
    }

    .tab-badge {
      position: absolute;
      top: -5px;
      left: 14px;
      min-width: 16px;
      padding: 0 4px;
      box-sizing: border-box;
      border-radius: 999px;
      background: var(--accent);
      color: var(--accent-text);
      font-family: var(--font-mono);
      font-size: 10px;
      font-weight: 600;
      line-height: 16px;
      text-align: center;
      box-shadow: 0 0 0 2px var(--bg);
    }

    .side {
      position: fixed;
      inset: 0 auto calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      height: auto;
      z-index: 45;
      width: min(330px, 88vw);
      background: var(--surface);
      box-shadow: var(--shadow);
      transform: translateX(-105%);
      transition: transform 0.18s ease;
    }

    .side.open {
      transform: none;
    }

    .scrim {
      display: block;
      position: fixed;
      inset: 0;
      z-index: 44;
      background: rgb(0 0 0 / 0.45);
    }

    .burger {
      display: inline-flex;
    }

    /* Kopfleiste auf dem Handy entlastet: oben Menü, Suche und die wichtigsten Symbole; der
       Werkzeugteil der Seite (Filter, Sortierung, Aktionsleisten) bekommt eine eigene Reihe
       darunter, seitlich rollbar. Seitentitel entfallen (der Abschnitt steht in der unteren
       Leiste). Ohne sichtbaren Werkzeugteil keine zweite Reihe. */
    .top {
      flex-wrap: wrap;
      row-gap: 0;
      height: auto;
      padding: env(safe-area-inset-top) 8px 0;
    }

    .burger,
    .right {
      min-height: var(--topbar);
      align-items: center;
    }

    .right {
      margin-left: auto;
    }

    /* Oben: Menü, Name des Abschnitts, rechts Glocke und Konto. */
    .mtitle {
      display: block;
      flex: 1;
      min-width: 0;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      font-weight: 600;
    }

    .tools {
      order: 10;
      flex: 1 0 100%;
      display: none;
      overflow-x: auto;
      scrollbar-width: thin;
      padding: 0 0 8px;
    }

    .tools:has(> :not(.title):not(.desk-only)) {
      display: flex;
    }

    /* Die Auswahlleiste (SelectionBar über lib/headerbar.svelte.js) kommt aus einem anderen
       Baustein: die Regel darüber sieht nur Kinder mit der Klasse dieses Bausteins (Svelte setzt
       sie in :has ein), die Reihe blieb mit Auswahl auf dem Handy also unsichtbar. */
    .tools:has(> :global(.selbar)) {
      display: flex;
    }

    /* Ebenso Werkzeuggruppen (.tool-group) und das Suchfeld der Übersicht aus den Seiten. */
    .tools:has(> :global(.tool-group)),
    .tools:has(> :global(.topsearch)) {
      display: flex;
    }

    .tools > :global(.title) {
      display: none;
    }

    /* Inhalt der Werkzeugreihe nicht umbrechen, sondern rollen. */
    .tools > :global(*) {
      flex-shrink: 0;
    }


    .content {
      padding: 0 10px calc(16px + var(--safe-foot));
    }

    /* Listen mit eigenem Rollbereich enden genau an der Oberkante von Player bzw. unterer Leiste.
       Der Rand oben (16 px und der sichere Bereich, den --bottom-nav schon enthält) ließ dort
       einen leeren Streifen, auf dem iPhone rund 50 px. */
    .fit-phone .content {
      padding-bottom: 0;
    }
  }
</style>
