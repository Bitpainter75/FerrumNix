<script>
  // Seite "Anpassen" der Übersicht (/overview/customize): Kacheln ein- und ausschalten und die Reihenfolge ändern, mit der Maus
  // per Ziehen oder mit den Knöpfen hoch und runter (für Finger). Wahlweise eine feste Zahl von
  // Spalten; dann gehört jede Kachel zu einer Spalte, Reihenfolge je Spalte. Gespeichert am Konto.
  import { untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { layoutOf, moveItem, dashboardBody, keepHidden, saveDashboard, maxColumns, assignColumns, moveInColumn, toColumn } from '../../lib/overview.js'

  let { me, available, onclose, onsaved } = $props()

  // Die Seite arbeitet auf einer Kopie des Stands beim Öffnen; gespeichert wird erst mit Speichern.
  let cols = $state(untrack(() => me?.dashboardColumns || 0))
  let layout = $state(untrack(() => (cols ? assignColumns(layoutOf(me?.dashboard, available), cols) : layoutOf(me?.dashboard, available))))
  let busy = $state(false)
  let error = $state('')
  let dragFrom = $state(-1)
  let dragOver = $state(-1)
  let dragCol = $state(0)

  const byId = $derived(Object.fromEntries(available.map((tl) => [tl.id, tl])))

  function move(from, to) {
    layout = moveItem(layout, from, to)
  }

  // Hoch und runter: ohne feste Spalten in der ganzen Liste, sonst innerhalb der Spalte.
  function step(i, dir) {
    layout = cols ? moveInColumn(layout, i, dir) : moveItem(layout, i, i + dir)
  }

  function canStep(i, dir) {
    if (!cols) return i + dir >= 0 && i + dir < layout.length
    for (let j = i + dir; j >= 0 && j < layout.length; j += dir) if (layout[j].col === layout[i].col) return true
    return false
  }

  function setCols(n) {
    cols = n
    layout = n ? assignColumns(layout.map(({ col, ...e }) => (col && col <= n ? { ...e, col } : e)), n) : layout.map(({ col, ...e }) => e)
  }

  function reset() {
    cols = 0
    layout = layoutOf([], available)
  }

  // Einträge mit ihrer Stelle in der Liste, für die Darstellung nach Spalten.
  let sections = $derived(
    cols
      ? Array.from({ length: cols }, (_, c) => ({ col: c + 1, rows: layout.map((e, i) => ({ e, i })).filter((r) => r.e.col === c + 1) }))
      : [{ col: 0, rows: layout.map((e, i) => ({ e, i })) }],
  )

  function onDragStart(e, i) {
    dragFrom = i
    e.dataTransfer.effectAllowed = 'move'
    // Firefox braucht einen Inhalt, sonst beginnt kein Ziehen.
    e.dataTransfer.setData('text/plain', String(i))
  }

  function onDragOver(e, i) {
    if (dragFrom < 0) return
    e.preventDefault()
    e.stopPropagation()
    dragOver = i
    dragCol = layout[i].col || 0
  }

  function onDragOverColumn(e, col) {
    if (dragFrom < 0 || !cols) return
    e.preventDefault()
    dragOver = -1
    dragCol = col
  }

  function onDrop(e, i) {
    if (dragFrom < 0) return
    e.preventDefault()
    // In eine andere Spalte gezogen: die Kachel wechselt dorthin.
    if (cols && layout[dragFrom].col !== layout[i].col) layout[dragFrom] = { ...layout[dragFrom], col: layout[i].col }
    move(dragFrom, i)
    onDragEnd()
  }

  // Auf den leeren Teil einer Spalte gezogen: ans Ende dieser Spalte.
  function onDropColumn(e, col) {
    if (dragFrom < 0 || !cols) return
    e.preventDefault()
    layout = toColumn(layout, dragFrom, col)
    onDragEnd()
  }

  function onDragEnd() {
    dragFrom = -1
    dragOver = -1
    dragCol = 0
  }

  async function save() {
    busy = true
    error = ''
    try {
      // Kacheln abgeschalteter Bereiche behalten ihren Platz (keepHidden).
      const body = keepHidden(dashboardBody(layout, available, cols), me?.dashboard, available, layout, cols)
      const res = await saveDashboard(body, cols)
      const saved = res && 'dashboard' in res ? res.dashboard : body
      onsaved?.(saved && saved.length ? saved : null, res?.dashboardColumns ?? cols)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="page">
  <p class="dim small">{t('overview.customizeHint')}</p>
  {#if error}<p class="error">{error}</p>{/if}
  <div class="colsrow">
    <span>{t('overview.columns')}</span>
    <div class="seg" role="group" aria-label={t('overview.columns')}>
      <button class:on={cols === 0} aria-pressed={cols === 0} onclick={() => setCols(0)}>{t('overview.columnsAuto')}</button>
      {#each Array.from({ length: maxColumns }, (_, k) => k + 1) as n (n)}
        <button class:on={cols === n} aria-pressed={cols === n} onclick={() => setCols(n)}>{n}</button>
      {/each}
    </div>
  </div>
  <div class="sections" class:multi={cols > 1} style:--cols={cols || 1}>
    {#each sections as sec (sec.col)}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="section" class:target={cols > 1 && dragFrom >= 0 && dragCol === sec.col} class:dragzone={cols > 1} ondragover={(ev) => onDragOverColumn(ev, sec.col)} ondrop={(ev) => onDropColumn(ev, sec.col)}>
        {#if cols}<div class="sechead">{t('overview.column', { n: sec.col })}</div>{/if}
        <ul class="list">
          {#each sec.rows as { e, i } (e.id)}
            <li
              class="row"
              class:over={dragOver === i && dragFrom !== i}
              class:dragging={dragFrom === i}
              draggable="true"
              ondragstart={(ev) => onDragStart(ev, i)}
              ondragover={(ev) => onDragOver(ev, i)}
              ondrop={(ev) => { ev.stopPropagation(); onDrop(ev, i) }}
              ondragend={onDragEnd}
            >
              <span class="grip" title={t('overview.drag')}><Icon name="grip" size={18} /></span>
              <Icon name={byId[e.id]?.icon} size={18} />
              <label class="name">
                <input type="checkbox" bind:checked={layout[i].on} />
                <span>{byId[e.id]?.text || t('overview.' + e.id + '.title')}</span>
              </label>
              {#if cols > 1}
                <!-- Nur ohne Maus sichtbar: dort gibt es kein Ziehen zwischen Spalten. -->
                <select class="colsel" value={e.col} onchange={(ev) => (layout = toColumn(layout, i, Number(ev.currentTarget.value)))} aria-label={t('overview.columnOf')} title={t('overview.columnOf')}>
                  {#each Array.from({ length: cols }, (_, k) => k + 1) as n (n)}<option value={n}>{n}</option>{/each}
                </select>
              {/if}
              <button class="icon" disabled={!canStep(i, -1)} onclick={() => step(i, -1)} aria-label={t('overview.up')} title={t('overview.up')}><Icon name="chevron-up" size={18} /></button>
              <button class="icon" disabled={!canStep(i, 1)} onclick={() => step(i, 1)} aria-label={t('overview.down')} title={t('overview.down')}><Icon name="chevron-down" size={18} /></button>
            </li>
          {/each}
        </ul>
      </div>
    {/each}
  </div>
  <div class="page-actions">
    <button class="accent" onclick={save} disabled={busy}>{t('overview.save')}</button>
    <button onclick={() => onclose?.()} disabled={busy}>{t('overview.cancel')}</button>
    <button class="left" onclick={reset} disabled={busy}>{t('overview.reset')}</button>
  </div>
</div>

<style>
  .list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin: 8px 0 0;
    padding: 0;
    list-style: none;
  }

  .colsrow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin: 4px 0 12px;
  }

  .seg {
    display: inline-flex;
    gap: 2px;
    padding: 3px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .seg button {
    padding: 5px 12px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
  }

  .seg button.on {
    background: var(--surface);
    color: var(--text);
    font-weight: 600;
  }

  .sections.multi {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    gap: 12px;
    align-items: stretch;
  }

  .section {
    min-height: 60px;
  }

  /* Jede Spalte ist als Ganzes Ziel beim Ziehen, auch unter ihrer letzten Kachel. */
  .section.dragzone {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-height: 140px;
    padding: 8px;
    border: 1px dashed var(--border);
    border-radius: 12px;
  }

  .section.dragzone .list {
    flex: 1;
    margin: 0;
  }

  .section.target {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .sechead {
    color: var(--text-dim);
    font-size: 0.78rem;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }

  .colsel {
    display: none;
    width: auto;
    padding: 4px 6px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    padding: 2px 4px 2px 6px;
    border: 1px solid var(--border);
    border-radius: 10px;
    background: var(--surface);
  }

  .row.over {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .row.dragging {
    opacity: 0.5;
  }

  .grip {
    display: inline-flex;
    color: var(--text-dim);
    cursor: grab;
  }

  .name {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    cursor: pointer;
  }

  .name input {
    width: auto;
    margin: 0;
  }

  .icon {
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
  }

  .icon:disabled {
    opacity: 0.3;
  }

  /* Vorgabe steht abseits von Speichern und Abbrechen, am rechten Rand. */
  .left {
    margin-left: auto;
  }

  .small {
    font-size: 0.85rem;
    margin-top: 0;
  }

  @media (max-width: 760px) {
    .sections.multi {
      grid-template-columns: minmax(0, 1fr);
    }
  }

  /* Geräte ohne Maus: Ziehen gibt es nicht, nur die Knöpfe. */
  @media (pointer: coarse) {
    .grip {
      display: none;
    }

    .colsel {
      display: block;
    }
  }
</style>
