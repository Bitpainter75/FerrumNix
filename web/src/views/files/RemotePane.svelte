<script>
  // Rechte Hälfte der Zwei-Fenster-Ansicht, wenn sie eine Verbindung zeigt (nur Administratoren):
  // Ordner auf einem SFTP-Server mit Brotkrumen, kompakter Liste (Ordner zuerst), Zeiger und
  // Markierungen wie FilePane. Ohne Suche, Vorschaubilder, Betrachter, Rechte und Freigaben. Den
  // Ort hält die Seite (Files.svelte, gemerkt in fnx-dual); Aktionen der Funktionstasten ruft sie
  // über dieselben exportierten Funktionen wie bei FilePane auf.
  import { navIndex } from '../../lib/gridnav.js'
  import { tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import FileBadge from './FileBadge.svelte'
  import SourcePicker from './SourcePicker.svelte'
  import { t } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { marksAfterLoad, moveCursor, targetsOf, toggleMark } from '../../lib/dualpane.js'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import { listRemote, remoteCrumbs, remoteItems, remoteParent, sortRemote, remoteErrorText } from '../../lib/remote.js'
  import { startDrag, currentDrag, endDrag, finePointer } from './dnd.js'
  import { longpress, onEmpty } from './press.js'
  import { dragSelection } from '../../lib/dragselect.js'

  let {
    ref,
    path = '',
    active = false,
    token = 0,
    onactivate,
    onlocate,
    onsource,
    oncontext,
    onbackground, // Rechtsklick auf die freie Fläche der Liste; ohne Ereignis beim langen Drücken
    ondropitems,
  } = $props()

  let entries = $state([])
  let here = $state('')
  // Verbindung, von der die gezeigte Liste stammt ('' solange keine geladen ist).
  let listedRef = $state('')
  let start = $state('')
  let name = $state('')
  let loading = $state(false)
  let error = $state('')
  let marks = $state(new Set())
  let cursor = $state(null)
  let sortBy = $state('name')
  let sortDesc = $state(false)
  // Sortierung der Server-Hälfte je Konto gemerkt (viewprefs, Schlüssel remote).
  const sortPref = useSectionViewPref('remote', { view: 'list', sort: 'name', desc: false }, (p) => {
    sortBy = p.sort
    sortDesc = p.desc
  })
  let dropHere = $state(false)
  let dropKey = $state(null)
  let listEl = $state()
  let pendingCursor = null

  let items = $derived(remoteItems(sortRemote(entries, sortBy, sortDesc), { ref: listedRef, path: here }))
  let cursorItem = $derived(items.find((i) => i.key === cursor) ?? null)

  $effect(() => {
    const r = ref
    const p = path
    void token
    if (!r) return
    // Wie in FilePane: load liest und setzt selbst Zustand (listedRef).
    untrack(() => load(r, p))
  })

  // Andere Verbindung: nichts vom vorigen Server stehen lassen, bis der neue antwortet.
  function clearList() {
    listedRef = ''
    entries = []
    here = ''
    start = ''
    name = ''
    error = ''
    marks = new Set()
    cursor = null
    pendingCursor = null
  }

  async function load(r, p) {
    if (listedRef !== r) clearList()
    loading = true
    try {
      const res = await listRemote(r, p)
      if (r !== ref || p !== path) return
      const same = here === res.path
      listedRef = r
      entries = res.entries || []
      here = res.path
      start = res.start
      name = res.name
      error = ''
      const names = new Set(entries.map((e) => e.name))
      marks = marksAfterLoad(marks, names, same)
      if (pendingCursor && names.has(pendingCursor)) {
        cursor = pendingCursor
        scrollToCursor()
      } else if (!cursor || !names.has(cursor)) cursor = items[0]?.key ?? null
      pendingCursor = null
    } catch (err) {
      if (r !== ref || p !== path) return
      entries = []
      listedRef = r
      here = p || here
      error = remoteErrorText(err, t)
    } finally {
      if (r === ref && p === path) loading = false
    }
  }

  function locate(p) {
    marks = new Set()
    cursor = null
    onlocate?.(listedRef || ref, p)
  }

  function setSort(by) {
    if (sortBy === by) sortDesc = !sortDesc
    else {
      sortBy = by
      sortDesc = by !== 'name'
    }
    sortPref.save({ sort: sortBy, desc: sortDesc })
  }

  async function scrollToCursor() {
    await tick()
    listEl?.querySelector(`[data-key="${CSS.escape(cursor ?? '')}"], [data-nav-key="${CSS.escape(cursor ?? '')}"]`)?.scrollIntoView({ block: 'nearest' })
  }

  function openItem(it) {
    if (it?.isDir) locate(it.path)
  }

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
  // Gezogen wird { remote, paths, items }; die linke Hälfte lädt dann herunter. Abgelegt werden
  // hier Einträge der Ablage (hochladen) oder Einträge dieses Servers (verschieben in einen Ordner).

  const draggable = finePointer()

  function dragStart(e, it) {
    const next = dragSelection(e, marks, it.key)
    if (next) marks = next
    const list = next ? items.filter((i) => next.has(i.key)) : [it]
    startDrag(e, { remote: it.remote, paths: list.map((i) => i.path), items: list.map(({ name, isDir, size, mtime, path }) => ({ name, isDir, size, mtime, path })) })
  }

  // accepts: von der Ablage immer, vom selben Server nur in einen anderen Ordner.
  function accepts(drag, toPath) {
    if (!drag?.paths?.length) return false
    if (!listedRef) return false
    if (drag.remote === undefined) return drag.area !== undefined
    if (drag.remote !== listedRef) return false
    return !drag.paths.some((p) => p === toPath || toPath.startsWith(p + '/') || remoteParent(p) === toPath)
  }

  function paneDragover(e) {
    const drag = currentDrag(e)
    if (!accepts(drag, here)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = drag.remote ? 'move' : e.ctrlKey || e.metaKey ? 'copy' : 'move'
    dropHere = true
  }

  function paneDrop(e) {
    if (!dropHere) return
    e.preventDefault()
    e.stopPropagation()
    dropHere = false
    const drag = currentDrag(e)
    endDrag()
    if (drag) ondropitems?.(drag, here, e.ctrlKey || e.metaKey)
  }

  function rowDragover(e, it) {
    if (!it.isDir || !accepts(currentDrag(e), it.path)) return
    e.preventDefault()
    e.stopPropagation()
    dropKey = it.key
  }

  function rowDrop(e, it) {
    if (dropKey !== it.key) return
    e.preventDefault()
    e.stopPropagation()
    dropKey = null
    const drag = currentDrag(e)
    endDrag()
    if (drag) ondropitems?.(drag, it.path, e.ctrlKey || e.metaKey)
  }

  // --- Für die Seite (Funktionstasten), wie FilePane ---

  export function isRemote() {
    return true
  }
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
    return !!listedRef && !error
  }
  export function canManage() {
    return false
  }
  // Verbindung und Ordner der gezeigten Liste; ref ist leer, solange noch keine geladen ist.
  export function place() {
    return { ref: listedRef, path: here, name }
  }
  export function reload() {
    if (ref) load(ref, path)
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
  // Rücktaste: eine Ebene höher, bis zur Wurzel des Servers.
  export function goParent() {
    if (!here || here === '/') return
    const from = here
    locate(remoteParent(here))
    pendingCursor = from.split('/').pop()
  }

  const date = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')
  const sortIcon = (by) => (sortDesc ? 'chevron-down' : 'chevron-up')
</script>

<!-- Ein Klick macht die Hälfte nur aktiv; die Tastatur läuft über die Seite (wie FilePane). -->
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<section
  class="fpane card"
  data-pane
  class:active
  class:drop={dropHere}
  class:loading
  aria-label={name}
  onclick={() => onactivate?.()}
  ondragover={paneDragover}
  ondragleave={() => (dropHere = false)}
  ondrop={paneDrop}
>
  <header class="phead">
    <SourcePicker current={ref} onchange={onsource} />
    <span class="rname" title={name}><Icon name="cloud" size={14} />{name}</span>
    <div class="pcrumbs">
      {#each remoteCrumbs(here) as c, i (c.path)}
        {#if i > 1}<Icon name="chevron-right" size={12} />{/if}
        <button class="crumb" disabled={c.path === here} onclick={() => locate(c.path)}>{c.name}</button>
      {/each}
    </div>
    {#if start && here !== start}
      <button class="pbtn" title={t('remote.home')} onclick={() => locate(start)}><Icon name="home" size={16} /></button>
    {/if}
    <button class="pbtn" title={t('files.refresh')} onclick={() => reload()}><Icon name="refresh" size={16} /></button>
  </header>

  {#if error}<p class="error small">{error}</p>{/if}

  <div class="pbody" bind:this={listEl} role="presentation" oncontextmenu={(e) => onEmpty(e) && onbackground?.(e)} use:longpress={(e) => (onEmpty(e) ? onbackground?.(null) : false)}>
    {#if items.length === 0}
      {#if !loading && !error}<p class="dim empty">{t('files.empty')}</p>{/if}
    {:else}
      <div class="clist" role="listbox" aria-multiselectable="true">
        <div class="crow chead">
          <button class="col name" onclick={() => setSort('name')}>{t('files.sortBy.name')}{#if sortBy === 'name'}<Icon name={sortIcon()} size={12} />{/if}</button>
          <button class="col size" onclick={() => setSort('size')}>{t('files.sortBy.size')}{#if sortBy === 'size'}<Icon name={sortIcon()} size={12} />{/if}</button>
          <button class="col date" onclick={() => setSort('mtime')}>{t('files.sortBy.mtime')}{#if sortBy === 'mtime'}<Icon name={sortIcon()} size={12} />{/if}</button>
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
            {draggable}
            ondragstart={(e) => dragStart(e, it)}
            ondragend={endDrag}
            ondragover={(e) => rowDragover(e, it)}
            ondragleave={() => (dropKey = null)}
            ondrop={(e) => rowDrop(e, it)}
            onclick={(e) => clickRow(e, it)}
            ondblclick={() => openItem(it)}
            oncontextmenu={(e) => contextRow(e, it)}
            use:longpress={() => oncontext?.({ clientX: null, clientY: null, preventDefault() {} }, it)}
          >
            <span class="col name"><FileBadge item={it} small /><span class="nm">{it.name}</span>{#if it.link}<Icon name="link" size={12} />{/if}</span>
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

  .rname {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    max-width: 30%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
    font-size: 0.88rem;
    color: var(--accent);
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
    font-family: var(--font-mono, monospace);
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
