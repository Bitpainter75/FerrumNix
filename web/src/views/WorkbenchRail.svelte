<script>
  // Symbolleiste ganz links der Gestaltung "Werkbank": je Abschnitt ein Symbol, der aktive mit
  // Akzentfläche, Zahlen (neu seit dem letzten Besuch) als kleines Abzeichen. grid: dieselben
  // Einträge als Raster mit Text (Schublade auf dem Handy, "Mehr"); helpHref hängt dort
  // zusätzlich die Hilfe an, account den Bereich Konto (dessen Seiten am Rechner im Kontomenü
  // oben rechts stehen). column: schmale Spalte nur aus Symbolen für die Schublade neben der
  // Leiste einer Seite (Issue 20), ohne Logo, mit Konto und Hilfe am Ende. Die Eingänge lädt sie
  // jede Minute für die Statusleiste nach.
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import Menu from './Menu.svelte'
  import { t, currentLanguage } from '../lib/i18n.js'
  import { navigate, route } from '../lib/router.svelte.js'
  import ContextMenu from './files/ContextMenu.svelte'
  import { activeNav, barActive, isFixedNav, logoPath, orderRail, railActive, railEntries, showNavEntry, visibleRail } from '../lib/appnav.js'
  import { nav, ensureNav, startNavRefresh, updateNavLayout } from '../lib/navstate.svelte.js'
  import { startPath } from '../lib/sections.js'
  import { accountPath } from '../lib/account.js'
  import { badgeCount, badgeDot, badgeOf, badgeText } from '../lib/navseen.js'
  import { wikiData } from '../lib/wikistore.svelte.js'
  import { ensureDocData, startInboxRefresh } from '../lib/docstore.svelte.js'
  import { logoUrl } from '../lib/instance.svelte.js'
  import { openFromMenu } from '../lib/sectionmemory.svelte.js'

  let { grid = false, column = false, onpick = null, helpHref = '', account = false } = $props()

  onMount(() => {
    ensureNav()
    startNavRefresh()
    ensureDocData()
    startInboxRefresh()
  })

  // Nur die sichtbaren Einträge in der eigenen Reihenfolge (Seite "Navigation" im Bereich Konto);
  // ausgeblendete zeigen auch keine Zahl.
  let entries = $derived(visibleRail(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()), nav.layout))
  let section = $derived(railActive(activeNav(route.current)))
  let active = $derived(barActive(activeNav(route.current), entries))
  let currentWiki = $derived(activeNav(route.current))
  // Das Logo führt zum ersten sichtbaren Eintrag nach der Übersicht (eigene Reihenfolge).
  let home = $derived(logoPath(entries, startPath(entries, nav.sections) || '/'))
  let homeLabel = $derived(entries.find((e) => e.path === home)?.label || 'files.myFiles')

  // Kontextmenü an einem Eintrag der Symbolleiste: ausblenden oder die Seite "Navigation" öffnen.
  let ctx = $state(null)
  function openCtx(ev, e) {
    ev.preventDefault()
    const items = []
    if (!isFixedNav(e.id) && entries.filter((x) => !isFixedNav(x.id)).length > 1) {
      items.push({ icon: 'eye-slash', label: t('navlayout.hide'), action: () => hideEntry(e.id) })
    }
    items.push({ icon: 'sliders', label: t('navlayout.customize'), action: () => go(accountPath('navigation')) })
    ctx = { x: ev.clientX, y: ev.clientY, title: t(e.label), items }
  }
  function hideEntry(id) {
    const ids = orderRail(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()), nav.layout).map((x) => x.id)
    updateNavLayout(showNavEntry(id, false, nav.layout, ids.filter((x) => !isFixedNav(x))))
  }

  // Zahl am Symbol: nur was seit dem letzten Besuch des Abschnitts neu ist (lib/navseen.js); im
  // offenen Abschnitt keine.
  function countOf(e) {
    return badgeCount(badgeOf(e, entries), nav.fresh, section)
  }

  function go(path) {
    onpick?.()
    navigate(path)
  }

  // Ein Bereich öffnet, wie man ihn verlassen hat; der Eintrag des offenen setzt ihn zurück.
  function pick(e) {
    onpick?.()
    openFromMenu(e, active === e.id, entries)
  }

  function goHome() {
    const e = entries.find((x) => x.path === home)
    if (e) pick(e)
    else go(home)
  }

  function wikiItems(e) {
    return e.menu.map((w) => ({ icon: w.published ? 'globe' : 'book-open', label: w.text, active: currentWiki === 'wiki:' + w.id, action: () => go(w.path) }))
  }
</script>

{#if grid}
  <div class="grid">
    {#each entries as e (e.id)}
      {@const n = countOf(e)}
      <button class="cell" class:here={active === e.id} onclick={() => pick(e)}>
        <span class="ico"><Icon name={e.icon} size={22} />{#if n > 0}<span class="badge">{badgeText(n)}</span>{/if}</span>
        <span class="lbl">{t(e.label)}</span>
      </button>
    {/each}
    {#if account}
      <button class="cell" class:here={active === 'account'} onclick={() => go('/account')}>
        <span class="ico"><Icon name="user" size={22} /></span>
        <span class="lbl">{t('account.title')}</span>
      </button>
    {/if}
    {#if helpHref}
      <a class="cell" href={helpHref} target="_blank" rel="noopener" onclick={() => onpick?.()}>
        <span class="ico"><Icon name="help" size={22} /></span>
        <span class="lbl">{t('help.title')}</span>
      </a>
    {/if}
  </div>
{:else}
  <nav class="rail" class:column aria-label={t('nav.all')}>
    {#if !column}<a class="logo" href={home} onclick={(e) => { e.preventDefault(); goHome() }} aria-label={t(homeLabel)}>
      <img src={logoUrl()} alt="" />
    </a>{/if}
    {#each entries as e (e.id)}
      {@const n = countOf(e)}
      {#if e.menu && e.menu.length > 1}
        <div class="slot" class:here={active === e.id} title={t(e.label)} role="presentation" oncontextmenu={(ev) => openCtx(ev, e)}>
          <Menu items={wikiItems(e)} label={t(e.label)} header={t(e.label)}>
            {#snippet trigger()}<span class="btn"><Icon name={e.icon} size={20} /></span>{/snippet}
          </Menu>
        </div>
      {:else}
        <div class="slot" class:here={active === e.id} role="presentation" oncontextmenu={(ev) => openCtx(ev, e)}>
          <button class="btn" title={t(e.label) + (e.hint ? ': ' + t(e.hint) : '')} aria-label={t(e.label)} onclick={() => pick(e)}>
            <Icon name={e.icon} size={20} />
            {#if n > 0}<span class="badge">{badgeText(n)}</span>{/if}
            {#if badgeDot(e.badge, nav.fresh, section)}<span class="dot"></span>{/if}
          </button>
        </div>
      {/if}
    {/each}
    {#if account}
      <div class="slot" class:here={active === 'account'}>
        <button class="btn" title={t('account.title')} aria-label={t('account.title')} onclick={() => go('/account')}><Icon name="user" size={20} /></button>
      </div>
    {/if}
    {#if helpHref}
      <div class="slot">
        <a class="btn" href={helpHref} target="_blank" rel="noopener" title={t('help.title')} aria-label={t('help.title')} onclick={() => onpick?.()}><Icon name="help" size={20} /></a>
      </div>
    {/if}
  </nav>
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
{/if}

<style>
  .rail {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    height: 100%;
    padding: 12px 0;
    box-sizing: border-box;
    overflow-y: auto;
    overflow-x: visible;
  }

  /* In der Schublade: rollt für sich, ohne die Seite dahinter mitzunehmen. */
  .rail.column {
    gap: 2px;
    padding: 4px 0 8px;
    overscroll-behavior: contain;
    scrollbar-width: none;
  }

  .rail.column .slot {
    flex: none;
  }

  .logo {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    margin-bottom: 10px;
  }

  .logo img {
    width: 34px;
    height: 34px;
    object-fit: contain;
  }

  .slot {
    position: relative;
    border-radius: 10px;
  }

  .btn {
    position: relative;
    display: grid;
    place-items: center;
    width: 42px;
    height: 42px;
    padding: 0;
    border: none;
    border-radius: 10px;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .here .btn,
  .here :global(.btn) {
    background: var(--accent);
    color: var(--accent-text);
  }

  .badge {
    position: absolute;
    top: 1px;
    right: 0;
    min-width: 16px;
    padding: 0 4px;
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

  .here .badge {
    background: var(--text);
    color: var(--bg);
  }

  .dot {
    position: absolute;
    bottom: 6px;
    right: 6px;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--danger);
  }

  .grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 6px;
    padding: 4px 4px 12px;
  }

  .cell {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    min-height: 64px;
    padding: 8px 4px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    color: var(--text);
    font-size: 0.78rem;
    text-decoration: none;
  }

  .cell.here {
    border-color: var(--accent);
    background: var(--accent-soft);
    color: var(--accent);
  }

  .cell .ico {
    position: relative;
    display: inline-flex;
  }

  .cell .badge {
    top: -6px;
    right: -12px;
  }

  .lbl {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
