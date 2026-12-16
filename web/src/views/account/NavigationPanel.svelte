<script>
  // Seite Navigation im Bereich Konto: Reihenfolge und Sichtbarkeit der Einträge im Hauptmenü
  // (Symbolleiste links, Schublade auf dem Handy) und darunter die untere Leiste auf dem Handy, die
  // dem Hauptmenü folgt oder eine eigene Auswahl hat (Issue 42). Nur unter den Bereichen, die ein
  // Administrator für das Konto eingeschaltet hat; ausgeblendete Bereiche bleiben an.
  // Jede Änderung gilt sofort in der Leiste und wird gedrosselt gespeichert (lib/navstate).
  import { onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import NavOrderList from './NavOrderList.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { bottomChoice, bottomMax, bottomTabs, isFixedNav, isNavShown, moveBottomEntry, moveNavEntry, orderRail, pinnedNav, railEntries, showNavEntry, toggleBottomEntry, visibleRail } from '../../lib/appnav.js'
  import { nav, ensureNav, flushNavLayout, updateNavLayout } from '../../lib/navstate.svelte.js'
  import { wikiData } from '../../lib/wikistore.svelte.js'

  ensureNav()
  onDestroy(() => flushNavLayout())

  let all = $derived(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()))
  let ordered = $derived(orderRail(all, nav.layout))
  let entries = $derived(ordered.filter((e) => !isFixedNav(e.id)))
  let ids = $derived(entries.map((e) => e.id))
  let visibleCount = $derived(visibleRail(all, nav.layout).filter((e) => !isFixedNav(e.id)).length)
  let custom = $derived(nav.layout.order.length > 0 || nav.layout.hidden.length > 0 || nav.layout.inbox)
  // Was gerade in der unteren Leiste steht, aus dem Hauptmenü oder aus der eigenen Auswahl.
  let tabIds = $derived(bottomTabs(all, nav.layout).map((e) => e.id))

  let menuRows = $derived(
    ordered.map((e) => {
      if (isFixedNav(e.id)) return { entry: e, on: true, place: 'last', tags: [t('navlayout.alwaysLast')] }
      const on = isNavShown(e.id, nav.layout)
      const pinned = e.id === pinnedNav
      const tags = [pinned && t('navlayout.alwaysFirst'), tabIds.includes(e.id) && t('navlayout.bottomBar')].filter(Boolean)
      // Der letzte sichtbare Eintrag bleibt sichtbar.
      return { entry: e, on, locked: on && visibleCount <= 1, place: pinned ? 'first' : 'move', tags }
    }),
  )

  function move(id, to) {
    updateNavLayout({ order: moveNavEntry(ids, id, to) })
  }

  function toggle(id) {
    updateNavLayout(showNavEntry(id, !isNavShown(id, nav.layout), nav.layout, ids))
  }

  // Nur das Hauptmenü (auch "Eingang" ist danach wieder aus); die untere Leiste hat mit "Wie das Hauptmenü" ihren eigenen Weg zurück.
  function reset() {
    updateNavLayout({ order: [], hidden: [], inbox: false })
  }

  // Untere Leiste: die gewählten Einträge oben in ihrer Reihenfolge, darunter die übrigen wie im
  // Hauptmenü.
  let own = $derived(nav.layout.bottom.length > 0)
  let chosen = $derived(bottomChoice(all, nav.layout))
  let full = $derived(chosen.length >= bottomMax)
  let bottomRows = $derived([
    ...chosen.map((e) => ({ entry: e, on: true, locked: chosen.length <= 1, why: t('navlayout.bottomLast'), place: 'move' })),
    ...entries.filter((e) => !chosen.includes(e)).map((e) => ({ entry: e, on: false, locked: full, why: t('navlayout.bottomFull'), place: 'out' })),
  ])

  // Die eigene Auswahl beginnt mit dem, was gerade unten steht.
  function setOwn(on) {
    if (on !== own) updateNavLayout({ bottom: on ? tabIds : [] })
  }
</script>

<div class="panel">
  <p class="dim">{t('navlayout.intro')}</p>

  <h3>{t('navlayout.menu')}</h3>
  <NavOrderList rows={menuRows} label={t('navlayout.menu')} checkLabel={t('navlayout.show')} onmove={move} ontoggle={toggle} />

  <p class="dim hint">{t('navlayout.adminHint')}</p>

  <div class="page-actions">
    <button onclick={reset} disabled={!custom}><Icon name="restore" size={16} /> {t('navlayout.reset')}</button>
  </div>

  <h3 id="nav-bottom">{t('navlayout.bottomTitle')}</h3>
  <div class="modes" role="radiogroup" aria-labelledby="nav-bottom">
    <label class="mode">
      <input type="radio" name="nav-bottom" checked={!own} onchange={() => setOwn(false)} />
      <span>{t('navlayout.bottomMenu')}<small class="dim">{t('navlayout.bottomMenuHint')}</small></span>
    </label>
    <label class="mode">
      <input type="radio" name="nav-bottom" checked={own} disabled={!own && (!nav.modules || !tabIds.length)} onchange={() => setOwn(true)} />
      <span>{t('navlayout.bottomOwn')}<small class="dim">{t('navlayout.bottomOwnHint')}</small></span>
    </label>
  </div>

  {#if own}
    <p class="dim hint state" role="status">
      {#if full}{t('navlayout.bottomFull')}
      {:else if chosen.length === 1}{t('navlayout.bottomLast')}
      {:else if !chosen.length}{t('navlayout.bottomNone')}{/if}
    </p>
    <NavOrderList
      rows={bottomRows}
      label={t('navlayout.bottomTitle')}
      checkLabel={t('navlayout.bottomPick')}
      onmove={(id, to) => updateNavLayout({ bottom: moveBottomEntry(nav.layout.bottom, id, to, ids) })}
      ontoggle={(id) => updateNavLayout({ bottom: toggleBottomEntry(nav.layout.bottom, id, ids) })}
    />
  {/if}
</div>

<style>
  h3 {
    margin: 18px 0 8px;
    font-size: 0.95rem;
  }

  .page-actions + h3 {
    margin-top: 28px;
  }

  .hint {
    font-size: 0.9rem;
  }

  .state {
    margin: 14px 0 0;
  }

  .modes {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .mode {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    margin: 0;
    cursor: pointer;
  }

  .mode input {
    flex: none;
    width: 18px;
    height: 18px;
    margin: 2px 0 0;
  }

  .mode small {
    display: block;
    margin-top: 2px;
    font-size: 0.85rem;
  }
</style>
