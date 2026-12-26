<script>
  // Eine Hälfte der Zwei-Fenster-Ansicht (wie im Norton Commander): eigener Ort mit Brotkrumen,
  // kompakte Liste oder Raster, Sortierung, Zeiger und Markierungen. Den Ort hält die Seite
  // (Files.svelte), damit er gemerkt werden kann; diese Hälfte lädt ihn und meldet Wünsche
  // (anderer Ort, Datei öffnen, Kontextmenü, Ablegen) über Rückrufe zurück. Aktionen der
  // Funktionstasten ruft die Seite über die exportierten Funktionen auf.
  import { navIndex } from '../../lib/gridnav.js'
  import { tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import ItemGrid from './ItemGrid.svelte'
  import FileBadge from './FileBadge.svelte'
  import { get } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { parentPath, crumbs, entryPointFor, sortEntries, canDropInto, Level } from '../../lib/files.js'
  import { resolveViewPref, cachedPrefs, loadPrefs, rememberPref } from '../../lib/viewprefs.js'
  import { marksAfterLoad, moveCursor, placedItems, targetsOf, toggleMark, uploadTarget } from '../../lib/dualpane.js'
  import { startDrag, currentDrag, endDrag, finePointer } from './dnd.js'
  import { longpress, onEmpty } from './press.js'
  import { dragSelection } from '../../lib/dragselect.js'

  let {
    area,
    path,
    areas,
    active = false,
    token = 0,
    want = null, // Datei, die nach dem Laden ausgewählt wird {area, path, name} (Im Ordner zeigen)
    areaLabel,
    onactivate,
    onlocate,
    onopenfile,
    oncontext,
    onbackground, // Rechtsklick auf die freie Fläche der Liste; ohne Ereignis beim langen Drücken
    ondropitems,
    onuploadfiles,
    oncursor,
    head,
  } = $props()

  // Vorgabe in dieser Ansicht ist die kompakte Liste; ein Eintrag je Ordner (lib/viewprefs.js)
  // geht vor, gilt also wie in der einfachen Ansicht.
  const fallback = { view: 'list', sort: 'name', desc: false }

  let entries = $state([])
  // Ort, von dem die gezeigte Liste stammt; bis der nächste geladen ist, nicht der gewählte.
  let listed = $state.raw({ area: 0, path: '' })
  let level = $state(0)
  let loading = $state(false)
  let error = $state('')
  let marks = $state(new Set())
  let cursor = $state(null)
  let view = $state(fallback.view)
  let sortBy = $state(fallback.sort)
  let sortDesc = $state(fallback.desc)
  let dropHere = $state(false)
  let dropKey = $state(null)
  let listEl = $state()
  // Nach "hoch" soll der Zeiger auf dem Ordner stehen, aus dem man kam; gesetzt wird er, sobald
  // die Liste geladen ist (kein Zustand, nur ein Merker zwischen Ereignis und Laden).
  let pendingCursor = null
  let wantDone = null

  let areaObj = $derived(areas.find((a) => a.id === area))
  let entry = $derived(entryPointFor(areaObj, path))

  let items = $derived(placedItems(sortEntries(entries, sortBy, sortDesc), listed))
  let cursorItem = $derived(items.find((i) => i.key === cursor) ?? null)
  // Im Raster zeigt die Auswahl die Markierungen, ohne sie den Zeiger.
  let shown = $derived(marks.size ? marks : cursor ? new Set([cursor]) : new Set())

  // Ort laden, wenn er sich ändert oder die Seite neu laden lässt (token).
  $effect(() => {
    const a = area
    const p = path
    void token
    if (!a) return
    // Nur Ort und token lösen aus: load liest und setzt selbst Zustand (listed), sonst lädt es endlos.
    untrack(() => load(a, p))
  })

  // Ansicht des Ordners anwenden; die Einträge des Bereichs kommen einmal vom Server.
  $effect(() => {
    const a = area
    const p = path
    if (!a) return
    applyPref(a, p)
    if (!cachedPrefs(a)) loadPrefs(a).then(() => applyPref(a, p))
  })

  // Den Eintrag unter dem Zeiger melden (Detailleiste der Seite).
  $effect(() => {
    oncursor?.(cursorItem)
  })

  function applyPref(a, p) {
    if (a !== area || p !== path) return
    const pref = resolveViewPref(cachedPrefs(a), a, p, fallback)
    view = pref.view
    sortBy = pref.sort
    sortDesc = pref.desc
  }

  function storePref() {
    rememberPref(area, path, { view, sort: sortBy, desc: sortDesc })
  }

  async function load(a, p) {
    // Anderer Bereich: nichts vom vorigen stehen lassen, dessen Rechte und Pfade gelten dort nicht.
    if (listed.area !== a) {
      listed = { area: a, path: p }
      entries = []
      level = 0
      marks = new Set()
      cursor = null
    }
    loading = true
    try {
      const q = new URLSearchParams({ area: String(a), path: p })
      const res = await get(`/m/files/list?${q}`)
      if (a !== area || p !== path) return
      const same = listed.path === p
      listed = { area: a, path: p }
      entries = res.entries
      level = res.level
      error = ''
      const names = new Set(res.entries.map((e) => e.name))
      marks = marksAfterLoad(marks, names, same)
      if (pendingCursor && names.has(pendingCursor)) {
        cursor = pendingCursor
        scrollToCursor()
      } else if (!cursor || !names.has(cursor)) cursor = items[0]?.key ?? null
      pendingCursor = null
    } catch (err) {
      if (a !== area || p !== path) return
      listed = { area: a, path: p }
      entries = []
      level = 0
      error = errorText(err)
    } finally {
      if (a === area && p === path) loading = false
    }
    if (want && want !== wantDone && want.area === a && want.path === p) {
      const name = want.name
      wantDone = want
      // Erst die Ansicht des Ordners, sonst stimmt die Lage nicht.
      if (!cachedPrefs(a)) await loadPrefs(a)
      if (a !== area || p !== path || !entries.some((e) => e.name === name)) return
      applyPref(a, p)
      marks = new Set()
      cursor = name
      scrollToCursor('center')
    }
  }

  function setSort(by) {
    if (sortBy === by) sortDesc = !sortDesc
    else {
      sortBy = by
      sortDesc = by !== 'name'
    }
    storePref()
  }

  function toggleView() {
    view = view === 'grid' ? 'list' : 'grid'
    storePref()
  }

  function locate(a, p) {
    marks = new Set()
    cursor = null
    onlocate?.(a, p)
  }

  async function scrollToCursor(block = 'nearest') {
    await tick()
    listEl?.querySelector(`[data-key="${CSS.escape(cursor ?? '')}"], [data-nav-key="${CSS.escape(cursor ?? '')}"]`)?.scrollIntoView({ block })
  }

  function openItem(it) {
    if (!it) return
    if (it.isDir) locate(it.area, it.path)
    else onopenfile?.(it, items.filter((i) => !i.isDir))
  }

  // Maus: Klick setzt den Zeiger, STRG markiert einzeln, Umschalt markiert einen Bereich.
  function clickRow(e, it) {
    onactivate?.()
    if (e.shiftKey && cursor) {
      const keys = items.map((i) => i.key)
      const a = keys.indexOf(cursor)
      const b = keys.indexOf(it.key)
      const s = new Set(marks)
      if (a >= 0 && b >= 0) for (const k of keys.slice(Math.min(a, b), Math.max(a, b) + 1)) s.add(k)
      marks = s
    } else if (e.ctrlKey || e.metaKey) {
      marks = toggleMark(marks, it.key)
    } else {
      marks = new Set()
    }
    cursor = it.key
    if (!e.shiftKey) selAnchor = null
  }

  function contextRow(e, it) {
    e.preventDefault()
    onactivate?.()
    if (!marks.has(it.key)) {
      marks = new Set()
      cursor = it.key
    }
    oncontext?.(e, it)
  }

  // --- Ziehen und Ablegen ---

  let dnd = $derived({
    draggable: finePointer(),
    start: (e, it) => {
      const next = dragSelection(e, marks, it.key)
      if (next) marks = next
      const list = next ? items.filter((i) => next.has(i.key)) : [it]
      // items: Angaben für die Konfliktprüfung, wenn auf eine Verbindung gezogen wird.
      startDrag(e, { area: it.area, paths: list.map((i) => i.path), items: list.map(({ name, isDir, size, mtime, path }) => ({ name, isDir, size, mtime, path })) })
    },
    accepts: (e, it) => canDropInto(currentDrag(e), it.area, it.path),
    drop: (e, it) => dropOn(e, it.area, it.path),
    end: endDrag,
  })

  function dropOn(e, toArea, toPath) {
    const drag = currentDrag(e)
    endDrag()
    if (!drag) return
    ondropitems?.(drag, toArea, toPath, e.ctrlKey || e.metaKey)
  }

  // Dateien aus dem System (Typ Files) hochladen: über einer Ordnerzeile in diesen Ordner, sonst
  // an den Ort dieser Hälfte. Die Seite lädt hoch (Konfliktdialog, Fortschritt).
  const isFiles = (e) => !!e.dataTransfer?.types?.includes('Files')

  function paneDragover(e) {
    if (isFiles(e)) {
      if (level < Level.write) return
      e.preventDefault()
      e.stopPropagation()
      e.dataTransfer.dropEffect = 'copy'
      dropHere = true
      return
    }
    if (level < Level.write || !canDropInto(currentDrag(e), area, path)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    dropHere = true
  }

  function paneDrop(e) {
    if (!dropHere) return
    e.preventDefault()
    e.stopPropagation()
    dropHere = false
    if (isFiles(e)) {
      onuploadfiles?.(e.dataTransfer, uploadTarget(null, { area, path }))
      return
    }
    dropOn(e, area, path)
  }

  function rowDragover(e, it) {
    if (isFiles(e)) {
      if (!it.isDir || level < Level.write) return
      e.preventDefault()
      e.stopPropagation()
      e.dataTransfer.dropEffect = 'copy'
      dropKey = it.key
      dropHere = false
      return
    }
    if (!it.isDir || !canDropInto(currentDrag(e), it.area, it.path)) return
    e.preventDefault()
    e.stopPropagation()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    dropKey = it.key
  }

  function rowDrop(e, it) {
    if (dropKey !== it.key) return
    e.preventDefault()
    e.stopPropagation()
    dropKey = null
    if (isFiles(e)) {
      onuploadfiles?.(e.dataTransfer, uploadTarget(it, { area, path }))
      return
    }
    dropOn(e, it.area, it.path)
  }

  // --- Für die Seite (Funktionstasten) ---

  export function getTargets() {
    return targetsOf(items, marks, cursor)
  }

  export function getCursorItem() {
    return cursorItem
  }

  export function getFileItems() {
    return items.filter((i) => !i.isDir)
  }

  export function canWrite() {
    return level >= Level.write
  }

  export function canManage() {
    return level >= Level.manage
  }

  // Ort dieser Hälfte, für Aktionen der Seite (Hochladen, neuer Ordner, Dialoge).
  export function place() {
    return { area, path }
  }

  // Liste neu laden (etwa nach dem Hochladen in diese Hälfte).
  export function reload() {
    if (area) load(area, path)
  }

  // Umschalt mit Pfeilen, Bild auf/ab, Pos1, Ende: markiert den Bereich vom Ausgangspunkt bis zum
  // Zeiger (wie Umschalt+Klick). Ohne Umschalt endet der Bereich, die Markierungen bleiben.
  let selAnchor = null
  // moveKey: Pfeiltaste nach der Lage der Einträge (lib/gridnav.js), damit im Raster Hoch und
  // Runter die Reihe wechseln und Links und Rechts zum Nachbarn gehen.
  export function moveKey(key, extend = false) {
    const els = [...(listEl?.querySelectorAll('[data-key], [data-nav-key]') ?? [])]
    const keys = els.map((el) => el.dataset.key ?? el.dataset.navKey)
    if (!keys.length) return
    const j = navIndex(els, keys.indexOf(cursor), key)
    if (j < 0) return
    const order = items.map((i) => i.key)
    const delta = order.indexOf(keys[j]) - (cursor === null ? -1 : order.indexOf(cursor))
    if (cursor === null) {
      cursor = keys[j]
      if (!extend) selAnchor = null
      scrollToCursor()
      return
    }
    if (delta) move(delta, extend)
  }

  export function move(delta, extend = false) {
    const keys = items.map((i) => i.key)
    const from = cursor
    cursor = moveCursor(keys, cursor, delta)
    if (extend) {
      if (selAnchor === null || !keys.includes(selAnchor)) selAnchor = from ?? cursor
      const a = keys.indexOf(selAnchor)
      const b = keys.indexOf(cursor)
      if (a >= 0 && b >= 0) marks = new Set(keys.slice(Math.min(a, b), Math.max(a, b) + 1))
    } else selAnchor = null
    scrollToCursor()
  }

  // Einfügen: Eintrag unter dem Zeiger markieren und eine Zeile weiter.
  export function markCursor() {
    if (!cursor) return
    marks = toggleMark(marks, cursor)
    move(1)
  }

  export function clearMarks() {
    marks = new Set()
  }

  export function openCursor() {
    openItem(cursorItem)
  }

  // Rücktaste: eine Ebene höher, aber nicht über den Einstiegspunkt des Bereichs hinaus.
  export function goParent() {
    if (path === '' || path === entry) return
    const from = path
    locate(area, parentPath(path))
    // Nach dem Laden steht der Zeiger auf dem Ordner, aus dem man kam (siehe load).
    pendingCursor = from.split('/').pop()
  }

  const date = (s) => formatDateTime(new Date(s * 1000).toISOString())

  let sortMenu = $derived(
    ['name', 'mtime', 'size'].map((by) => ({
      icon: sortBy === by ? (sortDesc ? 'chevron-down' : 'chevron-right') : 'sort',
      label: t('files.sortBy.' + by),
      active: sortBy === by,
      action: () => setSort(by),
    })),
  )
</script>

<!-- Ein Klick macht die Hälfte nur aktiv; per Tastatur geht das über Tab (dualpane.js), deshalb
     kein eigener Tastenhandler. Die Rolle region ergibt sich aus section mit aria-label. -->
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<section
  class="fpane card"
  data-pane
  class:active
  class:drop={dropHere}
  class:loading
  aria-label={areaLabel?.(areaObj) || ''}
  onclick={() => onactivate?.()}
  ondragover={paneDragover}
  ondragleave={() => (dropHere = false)}
  ondrop={paneDrop}
>
  <header class="phead">
    <!-- head: Umschalter der Quelle in der rechten Hälfte (Administratoren, RemotePane). -->
    {#if head}{@render head()}{/if}
    <div class="pcrumbs">
      <button class="crumb" disabled={entry !== '' || path === ''} onclick={() => locate(area, entry)}>{areaLabel?.(areaObj) || ''}</button>
      {#each crumbs(path, entry) as c (c.path)}
        <Icon name="chevron-right" size={12} />
        <button class="crumb" disabled={!c.reachable || c.path === path} onclick={() => locate(area, c.path)}>{c.name}</button>
      {/each}
    </div>
    {#if view === 'grid'}
      <Menu items={sortMenu} align="right" label={t('files.sort')}>
        {#snippet trigger()}<span class="pbtn" title={t('files.sort')}><Icon name="sort" size={16} /></span>{/snippet}
      </Menu>
    {/if}
    <button class="pbtn" title={t('files.view')} onclick={toggleView}><Icon name={view === 'grid' ? 'list' : 'grid'} size={16} /></button>
  </header>

  {#if error}<p class="error small">{error}</p>{/if}

  <div class="pbody" bind:this={listEl} role="presentation" oncontextmenu={(e) => onEmpty(e) && onbackground?.(e)} use:longpress={(e) => (onEmpty(e) ? onbackground?.(null) : false)}>
    {#if items.length === 0}
      {#if !loading}<p class="dim empty">{t('files.empty')}</p>{/if}
    {:else if view === 'grid'}
      <ItemGrid {items} selected={shown} onclick={clickRow} ondblclick={openItem} oncontext={contextRow} onlongpress={(it) => oncontext?.({ clientX: null, clientY: null, preventDefault() {} }, it)} {dnd} />
    {:else}
      <div class="clist" role="listbox" aria-multiselectable="true">
        <div class="crow chead">
          <button class="col name" onclick={() => setSort('name')}>{t('files.sortBy.name')}{#if sortBy === 'name'}<Icon name={sortDesc ? 'chevron-down' : 'chevron-up'} size={12} />{/if}</button>
          <button class="col size" onclick={() => setSort('size')}>{t('files.sortBy.size')}{#if sortBy === 'size'}<Icon name={sortDesc ? 'chevron-down' : 'chevron-up'} size={12} />{/if}</button>
          <button class="col date" onclick={() => setSort('mtime')}>{t('files.sortBy.mtime')}{#if sortBy === 'mtime'}<Icon name={sortDesc ? 'chevron-down' : 'chevron-up'} size={12} />{/if}</button>
        </div>
        {#each items as it (it.key)}
          <div
            class="crow"
            class:cursor={active && cursor === it.key}
            class:cursor-idle={!active && cursor === it.key}
            class:marked={marks.has(it.key)}
            class:drop={dropKey === it.key}
            role="option"
            aria-selected={marks.has(it.key) || cursor === it.key}
            tabindex="-1"
            data-key={it.key}
            draggable={dnd.draggable}
            ondragstart={(e) => dnd.start(e, it)}
            ondragend={endDrag}
            ondragover={(e) => rowDragover(e, it)}
            ondragleave={() => (dropKey = null)}
            ondrop={(e) => rowDrop(e, it)}
            onclick={(e) => clickRow(e, it)}
            ondblclick={() => openItem(it)}
            oncontextmenu={(e) => contextRow(e, it)}
            use:longpress={() => oncontext?.({ clientX: null, clientY: null, preventDefault() {} }, it)}
          >
            <span class="col name"><FileBadge item={it} small /><span class="nm">{it.name}</span></span>
            <span class="col size">{it.isDir ? '' : formatBytes(it.size)}</span>
            <span class="col date">{date(it.mtime)}</span>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</section>

<style>
  .fpane {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    padding: 0;
    overflow: hidden;
    border: 2px solid transparent;
  }

  .fpane.active {
    border-color: var(--accent);
  }

  .fpane.drop {
    background: var(--accent-soft);
  }

  .fpane.loading {
    opacity: 0.7;
  }

  .phead {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }

  .pcrumbs {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 2px;
    color: var(--text-dim);
  }

  .crumb {
    border: none;
    background: none;
    padding: 2px 5px;
    border-radius: 6px;
    color: var(--text);
    font-weight: 600;
    font-size: 0.88rem;
  }

  .crumb:not(:disabled):hover {
    background: var(--surface-2);
  }

  .crumb:disabled {
    opacity: 1;
  }

  .pbtn {
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    cursor: pointer;
  }

  .pbtn:hover {
    background: var(--surface-2);
  }

  .pbody {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 4px 6px 10px;
  }

  .empty {
    padding: 16px;
  }

  .clist {
    display: flex;
    flex-direction: column;
    font-size: 0.9rem;
  }

  .crow {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 90px 140px;
    align-items: center;
    gap: 8px;
    padding: 3px 8px;
    border-radius: 6px;
    cursor: default;
    user-select: none;
  }

  .chead {
    position: sticky;
    top: 0;
    z-index: 1;
    background: var(--surface);
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .chead .col {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    border: none;
    background: none;
    padding: 2px 0;
    color: inherit;
    font: inherit;
    cursor: pointer;
  }

  .col.size,
  .col.date {
    color: var(--text-dim);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .chead .col.size {
    justify-content: flex-end;
  }

  .col.size {
    text-align: right;
  }

  /* Gestaltung "Werkbank": Größe und Datum in Festbreitenschrift. */
  .crow:not(.chead) .col.size,
  .crow:not(.chead) .col.date {
    font-family: var(--font-mono, monospace);
    font-size: 0.8rem;
  }

  .col.name {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .nm {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .crow:not(.chead):hover {
    background: var(--surface-2);
  }

  .crow.marked {
    color: var(--accent);
    font-weight: 600;
  }

  /* Rahmen nach innen (outline-offset): sonst lag die obere Kante der ersten Zeile unter der
     festen Spaltenüberschrift und war abgeschnitten. */
  .crow.cursor {
    background: var(--accent-soft);
    outline: 1px solid var(--accent);
    outline-offset: -1px;
  }

  .crow.cursor-idle {
    outline: 1px dashed var(--border);
    outline-offset: -1px;
  }

  .crow.drop {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
</style>
