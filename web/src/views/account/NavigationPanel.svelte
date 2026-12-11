<script>
  // Seite Navigation im Bereich Konto: Reihenfolge und Sichtbarkeit der Einträge im Hauptmenü
  // (Symbolleiste links, untere Leiste und Schublade auf dem Handy). Nur unter den Bereichen, die
  // ein Administrator für das Konto eingeschaltet hat; ausgeblendete Bereiche bleiben an.
  // Jede Änderung gilt sofort in der Leiste und wird gedrosselt gespeichert (lib/navstate).
  import { onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { isFixedNav, moveNavEntry, orderRail, pinnedNav, railEntries, visibleRail } from '../../lib/appnav.js'
  import { nav, ensureNav, flushNavLayout, updateNavLayout } from '../../lib/navstate.svelte.js'
  import { wikiData } from '../../lib/wikistore.svelte.js'

  ensureNav()
  onDestroy(() => flushNavLayout())

  let all = $derived(railEntries(nav.modules, wikiData.list, nav.sections, nav.plugins, currentLanguage()))
  let ordered = $derived(orderRail(all, nav.layout))
  let entries = $derived(ordered.filter((e) => !isFixedNav(e.id)))
  let fixed = $derived(ordered.filter((e) => isFixedNav(e.id)))
  let hidden = $derived(nav.layout.hidden)
  let visibleCount = $derived(visibleRail(all, nav.layout).filter((e) => !isFixedNav(e.id)).length)
  let custom = $derived(nav.layout.order.length > 0 || nav.layout.hidden.length > 0)
  // Die ersten vier sichtbaren stehen auf dem Handy in der unteren Leiste.
  let tabIds = $derived(entries.filter((e) => !hidden.includes(e.id)).slice(0, 4).map((e) => e.id))

  function ids() {
    return entries.map((e) => e.id)
  }

  function setOrder(order) {
    updateNavLayout({ order, hidden: nav.layout.hidden })
  }

  function move(id, delta) {
    const list = ids()
    setOrder(moveNavEntry(list, id, list.indexOf(id) + delta))
  }

  function toggle(id) {
    const isHidden = hidden.includes(id)
    // Der letzte sichtbare Eintrag bleibt sichtbar.
    if (!isHidden && visibleCount <= 1) return
    updateNavLayout({ order: ids(), hidden: isHidden ? hidden.filter((x) => x !== id) : [...hidden, id] })
  }

  function reset() {
    updateNavLayout({ order: [], hidden: [] })
  }

  // Ziehen über den Griff mit Maus und Finger (Pointer-Ereignisse): die Zeile wandert, sobald der
  // Zeiger über der Mitte einer anderen Zeile steht.
  let listEl = $state()
  let dragId = $state(null)

  function startDrag(ev, id) {
    if (ev.button !== undefined && ev.button !== 0) return
    ev.preventDefault()
    dragId = id
    ev.currentTarget.setPointerCapture?.(ev.pointerId)
  }

  function onDrag(ev) {
    if (!dragId || !listEl) return
    // Neue Stelle: so viele andere Zeilen, wie ihre Mitte über dem Zeiger liegt.
    // Die Übersicht steht fest oben und zählt mit (moveNavEntry setzt nichts vor sie).
    const rows = [...listEl.querySelectorAll('li[data-id]')].filter((r) => r.dataset.id !== dragId)
    const to = rows.filter((r) => {
      const b = r.getBoundingClientRect()
      return b.top + b.height / 2 < ev.clientY
    }).length
    const list = ids()
    if (to !== list.indexOf(dragId)) setOrder(moveNavEntry(list, dragId, to))
  }

  function endDrag() {
    dragId = null
  }
</script>

<div class="panel">
  <p class="dim">{t('navlayout.intro')}</p>

  <ul class="list" bind:this={listEl}>
    {#each entries as e, i (e.id)}
      {@const off = hidden.includes(e.id)}
      {@const pinned = e.id === pinnedNav}
      <li data-id={e.id} class="card row" class:off class:dragging={dragId === e.id}>
        {#if pinned}
          <span class="grip"></span>
        {:else}
        <button
          class="grip"
          aria-label={t('navlayout.drag')}
          title={t('navlayout.drag')}
          onpointerdown={(ev) => startDrag(ev, e.id)}
          onpointermove={onDrag}
          onpointerup={endDrag}
          onpointercancel={endDrag}
          tabindex="-1"
        >
          <Icon name="grip" size={18} />
        </button>
        {/if}
        <span class="ico"><Icon name={e.icon} size={20} /></span>
        <span class="name">
          {t(e.label)}
          {#if pinned}<span class="tag dim">{t('navlayout.alwaysFirst')}</span>{/if}
          {#if !off && tabIds.includes(e.id)}<span class="tag dim">{t('navlayout.bottomBar')}</span>{/if}
        </span>
        <label class="show">
          <input type="checkbox" checked={!off} disabled={!off && visibleCount <= 1} onchange={() => toggle(e.id)} aria-label={t('navlayout.show') + ': ' + t(e.label)} />
          <span>{t('navlayout.show')}</span>
        </label>
        {#if pinned}
          <!-- Platzhalter, damit "Anzeigen" mit den anderen Zeilen fluchtet. -->
          <button class="icon-btn spacer" tabindex="-1" aria-hidden="true" disabled><Icon name="chevron-up" size={18} /></button>
          <button class="icon-btn spacer" tabindex="-1" aria-hidden="true" disabled><Icon name="chevron-down" size={18} /></button>
        {:else}
        <button class="icon-btn" disabled={i === 0 || (i === 1 && entries[0].id === pinnedNav)} onclick={() => move(e.id, -1)} aria-label={t('navlayout.up') + ': ' + t(e.label)} title={t('navlayout.up')}><Icon name="chevron-up" size={18} /></button>
        <button class="icon-btn" disabled={i === entries.length - 1} onclick={() => move(e.id, 1)} aria-label={t('navlayout.down') + ': ' + t(e.label)} title={t('navlayout.down')}><Icon name="chevron-down" size={18} /></button>
        {/if}
      </li>
    {/each}
    {#each fixed as admin (admin.id)}
      <li class="card row fixed">
        <span class="grip"></span>
        <span class="ico"><Icon name={admin.icon} size={20} /></span>
        <span class="name">{t(admin.label)} <span class="tag dim">{t('navlayout.alwaysLast')}</span></span>
      </li>
    {/each}
  </ul>

  <p class="dim hint">{t('navlayout.adminHint')}</p>

  <div class="page-actions">
    <button onclick={reset} disabled={!custom}><Icon name="restore" size={16} /> {t('navlayout.reset')}</button>
  </div>
</div>

<style>
  .list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 12px 0;
    padding: 0;
    list-style: none;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    padding: 4px 8px;
  }

  .row.off .ico,
  .row.off .name {
    opacity: 0.5;
  }

  .row.dragging {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .grip {
    display: grid;
    flex: none;
    place-items: center;
    width: 28px;
    height: 36px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
    cursor: grab;
    touch-action: none;
  }

  .row.dragging .grip {
    cursor: grabbing;
  }

  .ico {
    display: inline-flex;
    flex: none;
    color: var(--text-dim);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag {
    margin-left: 6px;
    font-size: 0.8rem;
  }

  .show {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 6px;
    cursor: pointer;
  }

  .show input {
    margin: 0;
    width: 18px;
    height: 18px;
  }

  .spacer {
    visibility: hidden;
  }

  .fixed {
    opacity: 0.8;
  }

  .hint {
    font-size: 0.9rem;
  }

  @media (max-width: 600px) {
    .show span {
      display: none;
    }
    .tag {
      display: none;
    }
  }
</style>
