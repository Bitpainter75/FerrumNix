<script>
  // Lesezeichen: privat je Konto, geordnet in Ordnern und mit Schlagworten. Links die eigene
  // Leiste (Alle, Ohne Ordner, Ordnerbaum, Schlagworte), oben "Neu" und die Suche, in der Mitte
  // die Liste oder Kacheln. Die Adresse hält den Ordner fest (/m/bookmarks/folder/<id>);
  // /m/bookmarks/new nimmt Geteiltes vom Handy und vom Bookmarklet an.
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import { nearEnd } from '../../lib/paging.js'
  import { useSectionSearch, focusSearch, setSearchText } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import { onMount, untrack } from 'svelte'
  import { offline, isMarked as offlineMarked, mark as offlineMark, unmark as offlineUnmark } from '../../lib/offlinestore.svelte.js'
  import { offlineBookmarks } from '../../lib/offline.js'
  import { matchBookmark } from '../../lib/offlinecore.js'
  import AppFrame from '../AppFrame.svelte'
  import { dragSelection, keepsSelection } from '../../lib/dragselect.js'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import RowActions from '../RowActions.svelte'
  import SelectBox from '../SelectBox.svelte'
  import BookmarkSidebar from '../bookmarks/BookmarkSidebar.svelte'
  import BookmarkIcon from '../bookmarks/BookmarkIcon.svelte'
  import BookmarkDialog from '../bookmarks/BookmarkDialog.svelte'
  import MoveDialog from '../bookmarks/MoveDialog.svelte'
  import ImportPage from '../bookmarks/ImportPage.svelte'
  import BookmarkletPage from '../bookmarks/BookmarkletPage.svelte'
  import FloccusPage from '../bookmarks/FloccusPage.svelte'
  import PageBar from '../PageBar.svelte'
  import { longpress, coarsePointer } from '../files/press.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import { finePointer } from '../files/dnd.js'
  import { startDrag, currentDrag, endDrag } from '../bookmarks/dnd.js'
  import HeaderSlot from '../HeaderSlot.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { loadPref } from '../../lib/theme.js'
  import {
    listFolders,
    listTags,
    listBookmarks,
    createFolder,
    updateFolder,
    deleteFolder,
    renameTag,
    deleteTag,
    deleteBookmark,
    batchBookmarks,
    refreshBookmark,
    getBookmark,
    exportUrl,
    parseBookmarksRest,
    bookmarksPath,
    folderPath,
    folderChain,
    childFolders,
    subtreeStats,
    isInside,
    splitTags,
    hostOf,
    formatDay,
    sortFields,
    defaultOrder,
    linkHref,
    bookmarkToolPages,
    bookmarkToolPath,
  } from '../../lib/bookmarks.js'

  let { me, onLogout, rest } = $props()

  const pageSize = 100

  let folders = $state([])
  let tags = $state([])
  let items = $state([])
  let total = $state(0)
  let totalAll = $state(null)
  let unfiled = $state(null)
  let loading = $state(true)
  let error = $state('')
  let selected = $state(new Set())
  let anchor = null

  // Ansicht und Sortierung je Konto gemerkt (viewprefs, Schlüssel bookmarks). Die früher nur im
  // Browser gemerkte Wahl (fnx-bmView, fnx-bmSort, fnx-bmOrder) dient als Vorgabe, bis der Server
  // einen Stand hat.
  const storedSort = loadPref('bmSort', 'created')
  const storedOrder = loadPref('bmOrder', '')
  const initialSort = sortFields.includes(storedSort) ? storedSort : 'created'
  let view = $state('list')
  let sort = $state(initialSort)
  let order = $state('desc')
  const viewPref = useSectionViewPref(
    'bookmarks',
    {
      view: loadPref('bmView', 'list'),
      sort: initialSort,
      desc: (storedOrder === 'asc' || storedOrder === 'desc' ? storedOrder : defaultOrder(initialSort)) === 'desc',
    },
    (p) => {
      view = p.view
      sort = p.sort
      order = p.desc ? 'desc' : 'asc'
    },
  )
  // Filter wie beim letzten Verlassen (lib/sectionmemory.js); der Ordner steht in der Adresse.
  const kept = openSection('bookmarks')
  let activeTags = $state(kept?.tags || [])
  let query = $state(kept?.q || '')
  let q = $state(kept?.q.trim() || '')
  let searchTimer

  let dialog = $state(null)
  let ctx = $state(null)
  let drawer = $state(false)

  let loc = $derived(parseBookmarksRest(rest))
  let folder = $derived(loc.folder)
  // Seite unter "Werkzeuge" (Importieren, Von außen hinzufügen, Floccus) statt der Liste.
  let tool = $derived(bookmarkToolPages.find((p) => p.id === loc.view) || null)
  let lang = $derived(currentLanguage())
  let selectedItems = $derived(items.filter((b) => selected.has(b.id)))
  let hasMore = $derived(items.length < total)

  // Hierarchie in der Mitte: Brotkrumen des Ordners und seine Unterordner über den Lesezeichen
  // (nicht bei Suche oder Schlagwortfilter, die über alle Ordner gehen).
  let chain = $derived(folder ? folderChain(folders, folder) : [])
  let subfolders = $derived(folder && !q && !activeTags.length ? childFolders(folders, folder) : [])

  let place = $derived(
    folder === null ? t('bookmarks.all') : folder === 0 ? t('bookmarks.unfiled') : folderPath(folders, folder).join(' / ') || t('bookmarks.folder'),
  )

  // --- Laden ---

  async function loadSide() {
    try {
      const [f, tg, all, none] = await Promise.all([
        listFolders(),
        listTags(),
        listBookmarks({ limit: 1 }),
        listBookmarks({ folder: 0, limit: 1 }),
      ])
      folders = f
      tags = tg
      // Gemerkte Schlagworte, die es nicht mehr gibt, fallen weg.
      const known = activeTags.filter((a) => tg.some((x) => x.name.toLowerCase() === a.toLowerCase()))
      if (known.length < activeTags.length) activeTags = known
      totalAll = all.total
      unfiled = none.total
    } catch (err) {
      // Ohne Netz: Zahlen aus der offline gespeicherten Liste, Ordner und Schlagworte, soweit
      // gespeichert.
      const stored = await offlineBookmarks().catch(() => null)
      if (stored) {
        folders = await listFolders().catch(() => folders)
        tags = await listTags().catch(() => tags)
        totalAll = stored.items.length
        unfiled = stored.items.filter((b) => !b.folderId).length
      } else error = errorText(err)
    }
  }

  // Suche in der offline gespeicherten Liste, sortiert wie online.
  function offlineResult(stored) {
    const list = stored.items.filter((b) => matchBookmark(b, { q, folder, tags: activeTags }))
    const desc = (order || defaultOrder(sort)) === 'desc'
    const val = (b) => (sort === 'title' ? (b.title || '').toLowerCase() : sort === 'url' ? b.url : b.createdAt)
    list.sort((a, b) => (val(a) < val(b) ? -1 : val(a) > val(b) ? 1 : 0) * (desc ? -1 : 1))
    return { items: list, total: list.length }
  }

  // Jede neue Abfrage bekommt eine Nummer; Antworten älterer Abfragen werden verworfen.
  let generation = 0

  async function load(append = false) {
    const gen = ++generation
    loading = true
    try {
      const res = await listBookmarks({ folder, tags: activeTags, q, sort, order, offset: append ? items.length : 0, limit: pageSize })
      if (gen !== generation) return
      items = append ? [...items, ...res.items.filter((b) => !items.some((x) => x.id === b.id))] : res.items
      total = res.total
      if (!append) selected = new Set()
    } catch (err) {
      const stored = append ? null : await offlineBookmarks().catch(() => null)
      if (gen !== generation) return
      if (stored) {
        const res = offlineResult(stored)
        items = res.items
        total = res.total
        error = ''
      } else error = errorText(err)
    } finally {
      if (gen === generation) loading = false
    }
  }

  function reload() {
    load(false)
    loadSide()
  }

  onMount(loadSide)

  // Neu laden, wenn Ordner, Schlagworte, Suche oder Sortierung wechseln; zuerst mit der gemerkten
  // Sortierung, sonst käme die Liste zweimal.
  let prefReady = $state(false)
  viewPref.ready.then(() => (prefReady = true))
  $effect(() => {
    if (!prefReady) return
    folder
    activeTags
    q
    sort
    order
    untrack(() => load(false))
  })

  // Seitenweise nachladen, sobald das Ende der Liste ins Bild kommt (nearEnd in lib/paging.js:
  // beobachtet nach jeder Seite neu; vorher blieb es stehen, wenn der Wächter nach dem Laden noch
  // im Bild war, und es kam keine weitere Seite).
  function loadMore() {
    if (hasMore && !loading) load(true)
  }

  // Ein Ordner, den es nicht (mehr) gibt: zurück zu allen.
  $effect(() => {
    if (folder && folders.length && !folders.some((f) => f.id === folder)) untrack(() => navigate(bookmarksPath(null), { replace: true }))
  })

  // Geteiltes vom Handy oder vom Bookmarklet: Dialog zum Anlegen gleich öffnen.
  $effect(() => {
    if (loc.view === 'new') untrack(() => (dialog = { kind: 'new', shared: loc.shared }))
  })

  // --- Navigation und Filter ---

  function goFolder(f) {
    drawer = false
    activeTags = f === null ? [] : activeTags
    navigate(bookmarksPath(f), { keep: true })
  }

  function toggleTag(name) {
    drawer = false
    if (tool) navigate(bookmarksPath(null), { keep: true })
    const has = activeTags.some((a) => a.toLowerCase() === name.toLowerCase())
    activeTags = has ? activeTags.filter((a) => a.toLowerCase() !== name.toLowerCase()) : [...activeTags, name]
  }


  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('bookmarks', () => t('search.in', { area: t('bookmarks.title') }), (v) => {
    query = v
    onSearchInput()
  }, () => query))

  // Der Ordner bleibt die gemerkte Stelle, auch wenn gerade eine Seite der Werkzeuge offen ist.
  let listPath = bookmarksPath(null)
  keepSection('bookmarks', () => {
    if (!tool && loc.view !== 'new') listPath = bookmarksPath(folder)
    return { path: listPath, state: { q: query, tags: activeTags } }
  })

  function clearFilters() {
    activeTags = []
    query = ''
    q = ''
    setSearchText('')
  }
  onSectionLink('bookmarks', clearFilters)

  let filterChips = $derived([
    ...(q ? [{ icon: 'search', label: t('bookmarks.searchFor', { q }), clear: () => ((query = ''), (q = ''), setSearchText('')) }] : []),
    ...activeTags.map((tag) => ({ icon: 'tag', label: tag, clear: () => toggleTag(tag) })),
  ])

  function onSearchInput() {
    clearTimeout(searchTimer)
    searchTimer = setTimeout(() => (q = query.trim()), 300)
  }

  function setSort(field) {
    if (sort === field) order = order === 'asc' ? 'desc' : 'asc'
    else {
      sort = field
      order = defaultOrder(field)
    }
    viewPref.save({ sort, desc: order === 'desc' })
  }

  function setView(v) {
    view = v
    viewPref.save({ view: v })
  }

  // --- Öffnen und Auswählen ---

  function openUrl(b) {
    // Bookmarklets (javascript:) und ftp: aus dem Abgleich öffnen sich nicht.
    const href = linkHref(b.url)
    if (href) window.open(href, '_blank', 'noopener,noreferrer')
  }

  // Maus: ein Klick wählt (STRG schaltet um, Umschalt wählt einen Bereich), auch auf dem Titel;
  // Doppelklick, Enter oder "Öffnen" in der Auswahlleiste öffnen, Mittelklick auf den Titel öffnet
  // in einem neuen Tab.
  // Finger: Tipp öffnet, außer während einer Auswahl.
  function clickItem(e, b) {
    if (coarsePointer()) {
      if (selected.size) toggle(b)
      else openUrl(b)
      return
    }
    if (e.shiftKey && anchor !== null) {
      const a = items.findIndex((x) => x.id === anchor)
      const z = items.findIndex((x) => x.id === b.id)
      if (a >= 0 && z >= 0) {
        const [from, to] = a < z ? [a, z] : [z, a]
        selected = new Set(items.slice(from, to + 1).map((x) => x.id))
        return
      }
    }
    if (e.ctrlKey || e.metaKey) {
      toggle(b)
      return
    }
    selected = new Set([b.id])
    anchor = b.id
  }

  // Pfeiltasten (lib/listnav.js): wählen wie ein Klick, Umschalt wählt einen Bereich.
  let nav = $derived({
    grid: view === 'grid',
    activate: (el) => {
      const id = Number(el.dataset.nav)
      selected = new Set([id])
      anchor = id
    },
    range: (a, el, els) => (selected = new Set(rangeOf(els, a, el).map((x) => Number(x.dataset.nav)))),
  })

  function toggle(b) {
    const next = new Set(selected)
    if (next.has(b.id)) next.delete(b.id)
    else next.add(b.id)
    selected = next
    anchor = b.id
  }

  function selectAll() {
    selected = new Set(items.map((b) => b.id))
  }

  function backgroundClick(e) {
    if (e.target === e.currentTarget && !keepsSelection(e)) selected = new Set()
  }

  // --- Ändern ---

  function openEdit(b) {
    dialog = { kind: 'edit', bookmark: b }
  }

  function openNew() {
    dialog = { kind: 'new', shared: null }
  }

  function afterSaved(b) {
    const wasShared = dialog?.kind === 'new' && dialog.shared
    dialog = null
    if (wasShared) {
      if (wasShared.popup) {
        window.close()
      }
      navigate(bookmarksPath(null), { keep: true })
    }
    reload()
    if (b && !wasShared) selected = new Set([b.id])
  }

  function closeDialog() {
    const wasShared = dialog?.kind === 'new' && dialog.shared
    dialog = null
    if (wasShared) {
      if (wasShared.popup) window.close()
      navigate(bookmarksPath(null), { keep: true })
    }
  }

  async function openExisting(id) {
    try {
      const b = items.find((x) => x.id === id) || (await getBookmark(id))
      dialog = { kind: 'edit', bookmark: b }
      reload()
    } catch (err) {
      error = errorText(err)
      dialog = null
    }
  }

  async function remove(list) {
    if (!list.length) return
    const msg = list.length === 1 ? t('bookmarks.deleteOne', { name: list[0].title || hostOf(list[0].url) }) : t('bookmarks.deleteMany', { n: list.length })
    if (!(await askConfirm(msg, { okLabel: t('bookmarks.delete'), danger: true }))) return
    try {
      if (list.length === 1) await deleteBookmark(list[0].id)
      else await batchBookmarks({ ids: list.map((b) => b.id), action: 'delete' })
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function moveTo(ids, target) {
    try {
      await batchBookmarks({ ids, action: 'move', folderId: target })
      dialog = null
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function batchTags(action) {
    const ids = selectedItems.map((b) => b.id)
    const input = await askText(action === 'addTags' ? t('bookmarks.addTagsAsk', { n: ids.length }) : t('bookmarks.removeTagsAsk', { n: ids.length }))
    if (input === null) return
    const { tags: list } = splitTags(input + ',')
    if (!list.length) return
    try {
      await batchBookmarks({ ids, action, tags: list })
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function refreshOne(b) {
    try {
      const fresh = await refreshBookmark(b.id)
      items = items.map((x) => (x.id === fresh.id ? fresh : x))
      if (fresh.fetchError) error = t('bookmarks.fetchFailed')
    } catch (err) {
      error = errorText(err)
    }
  }

  async function copyUrl(b) {
    try {
      await navigator.clipboard.writeText(b.url)
    } catch {
      error = t('bookmarks.copyFailed')
    }
  }

  // --- Ordner ---

  async function newFolder(parentId) {
    const name = await askText(t('bookmarks.newFolderName'))
    if (!name || !name.trim()) return
    try {
      const f = await createFolder(name.trim(), parentId)
      await loadSide()
      goFolder(f.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function renameFolder(node) {
    const name = await askText(t('bookmarks.renameFolder'), node.name)
    if (!name || !name.trim() || name.trim() === node.name) return
    try {
      await updateFolder(node.id, { name: name.trim(), parentId: node.parentId, position: node.position || 0 })
      loadSide()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeFolder(node) {
    const s = subtreeStats(folders, node.id)
    const msg = s.folders || s.bookmarks ? t('bookmarks.deleteFolderFull', { name: node.name, folders: s.folders, bookmarks: s.bookmarks }) : t('bookmarks.deleteFolderEmpty', { name: node.name })
    if (!(await askConfirm(msg, { okLabel: t('bookmarks.delete'), danger: true }))) return
    try {
      await deleteFolder(node.id)
      if (folder === node.id || isInside(folders, folder, node.id)) navigate(bookmarksPath(null), { keep: true })
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function moveFolder(id, parentId) {
    const f = folders.find((x) => x.id === id)
    if (!f || f.parentId === parentId) return
    try {
      await updateFolder(id, { name: f.name, parentId, position: f.position || 0 })
      loadSide()
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Schlagworte ---

  async function renameTagAsk(tag) {
    const name = await askText(t('bookmarks.renameTag'), tag.name)
    if (!name || !name.trim() || name.trim() === tag.name) return
    try {
      await renameTag(tag.id, name.trim())
      activeTags = activeTags.map((a) => (a.toLowerCase() === tag.name.toLowerCase() ? name.trim() : a))
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeTag(tag) {
    if (!(await askConfirm(t('bookmarks.deleteTag', { name: tag.name, n: tag.count }), { okLabel: t('bookmarks.delete'), danger: true }))) return
    try {
      await deleteTag(tag.id)
      activeTags = activeTags.filter((a) => a.toLowerCase() !== tag.name.toLowerCase())
      reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Kontextmenüs ---

  function bookmarkMenu(e, b) {
    if (!selected.has(b.id)) selected = new Set([b.id])
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: b.title || hostOf(b.url),
      items: [
        { icon: 'globe', label: t('bookmarks.open'), action: () => openUrl(b) },
        { icon: 'edit', label: t('bookmarks.edit'), action: () => openEdit(b) },
        { icon: 'copy', label: t('bookmarks.copyUrl'), action: () => copyUrl(b) },
        { icon: 'refresh', label: t('bookmarks.refresh'), action: () => refreshOne(b) },
        { icon: 'move', label: t('bookmarks.move'), action: () => (dialog = { kind: 'move', ids: [b.id] }) },
        { divider: true },
        { icon: 'trash', label: t('bookmarks.delete'), danger: true, action: () => remove([b]) },
      ],
    }
  }

  // Symbole in der Zeile bzw. Kachel: die wichtigsten Einträge des Menüs ohne Beschriftung.
  function rowActions(b) {
    return [
      { icon: 'globe', label: t('bookmarks.open'), hidden: !linkHref(b.url), action: () => openUrl(b) },
      { icon: 'copy', label: t('bookmarks.copyUrl'), action: () => copyUrl(b) },
      { icon: 'edit', label: t('bookmarks.edit'), action: () => openEdit(b) },
    ]
  }

  function folderMenu(e, node) {
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: node.name,
      items: [
        { icon: 'folder-plus', label: t('bookmarks.newSubfolder'), action: () => newFolder(node.id) },
        { icon: 'edit', label: t('bookmarks.rename'), action: () => renameFolder(node) },
        ...(node.parentId ? [{ icon: 'folder-up', label: t('bookmarks.toTop'), action: () => moveFolder(node.id, 0) }] : []),
        { divider: true },
        { icon: 'trash', label: t('bookmarks.delete'), danger: true, action: () => removeFolder(node) },
      ],
    }
  }

  function tagMenu(e, tag) {
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: tag.name,
      items: [
        { icon: 'edit', label: t('bookmarks.rename'), action: () => renameTagAsk(tag) },
        { icon: 'trash', label: t('bookmarks.delete'), danger: true, action: () => removeTag(tag) },
      ],
    }
  }

  // --- Ziehen und Ablegen ---

  function dragStart(e, b) {
    const next = dragSelection(e, selected, b.id)
    if (next) selected = next
    const ids = next ? [...next] : [b.id]
    startDrag(e, { bookmarks: ids })
  }

  const drop = {
    accepts(e, target) {
      const d = currentDrag(e)
      if (!d) return false
      if (d.bookmarks) return true
      if (d.folder) {
        if (target === d.folder) return false
        if (target && isInside(folders, target, d.folder)) return false
        return folders.find((f) => f.id === d.folder)?.parentId !== target
      }
      return false
    },
    drop(e, target) {
      const d = currentDrag(e)
      endDrag()
      if (!d) return
      if (d.bookmarks) moveTo(d.bookmarks, target)
      else if (d.folder) moveFolder(d.folder, target)
    },
  }

  // --- Export ---

  function exportAll() {
    const a = document.createElement('a')
    a.href = exportUrl()
    a.download = ''
    document.body.appendChild(a)
    a.click()
    a.remove()
  }

  // Tastatur: "/" springt in die Suche, ESC hebt die Auswahl auf, Entf löscht, STRG+A wählt alles.
  function onkey(e) {
    const tag = e.target?.tagName
    if (e.defaultPrevented) return
    if (dialog || ctx || tool || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
    if (e.key === '/') {
      e.preventDefault()
      focusSearch()
    } else if (e.key === 'Escape') selected = new Set()
    else if ((e.key === 'a' || e.key === 'A') && (e.ctrlKey || e.metaKey)) {
      e.preventDefault()
      selectAll()
    } else if (e.key === 'Delete' && selectedItems.length) remove(selectedItems)
    else if (e.key === 'Enter' && selectedItems.length === 1) openUrl(selectedItems[0])
  }

  let sortFieldItems = $derived(sortFields.map((f) => ({ id: f, label: t('bookmarks.sortBy.' + f) })))

  let toolItems = $derived([
    { icon: 'upload', label: t('bookmarks.import'), action: () => goTool('import') },
    { icon: 'download', label: t('bookmarks.export'), action: exportAll },
    { divider: true },
    { icon: 'share', label: t('bookmarks.addFromOutside'), action: () => goTool('bookmarklet') },
    { icon: 'refresh', label: t('bookmarks.floccus.menu'), action: () => goTool('floccus') },
    ...(offline.supported
      ? [{ icon: 'download', label: offlineMarked({ kind: 'bookmarks' }) ? t('offline.unmarkBookmarks') : t('offline.markBookmarks'), action: toggleBookmarksOffline }]
      : []),
  ])

  function goTool(id) {
    drawer = false
    navigate(bookmarkToolPath(id), { keep: true })
  }

  async function toggleBookmarksOffline() {
    const it = { kind: 'bookmarks', name: t('offline.kind.bookmarks') }
    if (offlineMarked(it)) await offlineUnmark(it)
    else await offlineMark(it)
  }
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <BookmarkSidebar
      {folders}
      {tags}
      folder={tool ? undefined : folder}
      activeTags={tool ? [] : activeTags}
      page={tool?.id || ''}
      onpage={goTool}
      total={totalAll}
      {unfiled}
      onfiles={() => navigate('/m/files')}
      onfolder={goFolder}
      ontag={toggleTag}
      onnewfolder={newFolder}
      onfolderctx={folderMenu}
      ontagctx={tagMenu}
      {drop}
    />
  {/snippet}


  {#if tool}
    <PageBar icon={tool.icon} title={t(tool.label)} />
    <div class="card tool-page">
      {#if tool.id === 'import'}
        <ImportPage {folders} ondone={reload} onfolder={loadSide} />
      {:else if tool.id === 'bookmarklet'}
        <BookmarkletPage />
      {:else}
        <FloccusPage {me} />
      {/if}
    </div>
  {:else}
  <div class="layout">
    <!-- Wie in der Ablage: "Neu" am Anfang der Leiste, dann der Ort, die Suche, die Werkzeuge. -->
    <HeaderSlot>
    <div class="bar">
      <span class="new-desktop">
        <button class="new-btn" onclick={openNew}><Icon name="plus" size={20} /><span>{t('bookmarks.newShort')}</span></button>
      </span>
      <div class="crumbs card">
        <span class="crumb-ico"><Icon name={folder ? 'folder' : folder === 0 ? 'box' : 'bookmark'} size={18} /></span>
        {#if chain.length > 1}
          <span class="trail">
            {#each chain as c, ci (c.id)}
              {#if ci > 0}<Icon name="chevron-right" size={14} />{/if}
              {#if ci < chain.length - 1}
                <button class="crumb" onclick={() => goFolder(c.id)}>{c.name}</button>
              {:else}
                <strong class="place">{c.name}</strong>
              {/if}
            {/each}
          </span>
        {:else}
          <strong class="place">{place}</strong>
        {/if}
        <span class="dim small total">{t('bookmarks.count', { n: total })}</span>
      </div>
      <div class="tool-group card">
        <button title={t('bookmarks.reload')} onclick={reload}><Icon name="refresh" size={18} /></button>
        <button title={t('bookmarks.view')} onclick={() => setView(view === 'grid' ? 'list' : 'grid')}>
          <Icon name={view === 'grid' ? 'list' : 'grid'} size={18} /><span class="lbl">{t('bookmarks.view')}</span>
        </button>
        <SortMenu fields={sortFieldItems} key={sort} desc={order === 'desc'} onpick={setSort} />
        <Menu items={toolItems} align="right" label={t('bookmarks.tools')}>
          {#snippet trigger()}<span class="tool-trigger" title={t('bookmarks.tools')}><Icon name="settings" size={18} /></span>{/snippet}
        </Menu>
      </div>
    </div>
    </HeaderSlot>
    <FilterBar items={filterChips} onclear={clearFilters} />

    {#if selected.size > 0}
      <div class="selbar card">
        <span class="count">{t('bookmarks.selected', { n: selected.size })}</span>
        {#if selectedItems.length === 1 && linkHref(selectedItems[0].url)}<button title={t('bookmarks.open')} onclick={() => openUrl(selectedItems[0])}><Icon name="globe" size={16} /><span class="lbl">{t('bookmarks.open')}</span></button>{/if}
        <button title={t('bookmarks.move')} onclick={() => (dialog = { kind: 'move', ids: [...selected] })}><Icon name="move" size={16} /><span class="lbl">{t('bookmarks.move')}</span></button>
        <button title={t('bookmarks.addTags')} onclick={() => batchTags('addTags')}><Icon name="tag" size={16} /><span class="lbl">{t('bookmarks.addTags')}</span></button>
        <button title={t('bookmarks.removeTags')} onclick={() => batchTags('removeTags')}><Icon name="close" size={16} /><span class="lbl">{t('bookmarks.removeTags')}</span></button>
        <button title={t('bookmarks.delete')} onclick={() => remove(selectedItems)}><Icon name="trash" size={16} /><span class="lbl">{t('bookmarks.delete')}</span></button>
        <span class="sep"></span>
        <button title={t('select.all')} onclick={selectAll}><Icon name="check-square" size={16} /><span class="lbl">{t('select.all')}</span></button>
        <button class="plain" title={t('select.none')} onclick={() => (selected = new Set())}><Icon name="close" size={16} /></button>
      </div>
    {/if}

    {#if error}
      <p class="error">{error} <button class="plain" onclick={() => (error = '')}><Icon name="close" size={14} /></button></p>
    {/if}

    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div class="pane card" class:loading role="presentation" onclick={backgroundClick}>
      {#if subfolders.length}
        <div class="subfolders">
          {#each subfolders as f (f.id)}
            <button class="subfolder" onclick={() => goFolder(f.id)} oncontextmenu={(e) => { e.preventDefault(); folderMenu(e, f) }} use:longpress={() => folderMenu(null, f)}>
              <Icon name="folder" size={20} /><span class="sfname">{f.name}</span>
              {#if f.count}<span class="dim small">{f.count}</span>{/if}
            </button>
          {/each}
        </div>
      {/if}
      {#if items.length === 0}
        {#if !loading && !subfolders.length}
          <div class="empty dim">
            <Icon name={q || activeTags.length ? 'search' : 'bookmark'} size={44} />
            <p>{q || activeTags.length ? t('bookmarks.noResults') : t('bookmarks.empty')}</p>
            {#if !q && !activeTags.length}
              <button class="accent" onclick={openNew}><Icon name="plus" size={16} /> {t('bookmarks.new')}</button>
            {:else}
              <button onclick={clearFilters}>{t('photos.filter.clear')}</button>
            {/if}
          </div>
        {/if}
      {:else if view === 'grid'}
        <div class="grid" class:selecting={selected.size > 0} use:listnav={nav}>
          {#each items as b (b.id)}
            <div
              class="tile"
              class:sel={selected.has(b.id)}
              data-nav={b.id}
              role="button"
              tabindex="0"
              draggable={finePointer()}
              ondragstart={(e) => dragStart(e, b)}
              ondragend={endDrag}
              onclick={(e) => clickItem(e, b)}
              ondblclick={() => openUrl(b)}
              onkeydown={(e) => e.key === 'Enter' && e.target === e.currentTarget && (e.preventDefault(), openUrl(b))}
              oncontextmenu={(e) => { e.preventDefault(); bookmarkMenu(e, b) }}
              use:longpress={() => bookmarkMenu(null, b)}
            >
              <span class="check"><SelectBox checked={selected.has(b.id)} label={t('bookmarks.select')} onpick={(e) => (e.shiftKey && anchor !== null ? clickItem(e, b) : toggle(b))} /></span>
              <span class="tile-actions"><RowActions actions={rowActions(b)} minWidth={0} overlay /></span>
              <button class="more" aria-label={t('bookmarks.more')} onclick={(e) => { e.stopPropagation(); bookmarkMenu(e, b) }}><Icon name="more" size={16} /></button>
              <div class="tile-ico"><BookmarkIcon bookmark={b} size={40} /></div>
              <a class="title" href={linkHref(b.url)} target="_blank" rel="noopener noreferrer" onclick={(e) => e.preventDefault()} draggable="false">{b.title || hostOf(b.url)}</a>
              <span class="host dim">{hostOf(b.url)}</span>
              {#if b.description}<p class="desc dim">{b.description}</p>{/if}
              {#if b.tags?.length}
                <div class="tags">{#each b.tags as tag (tag)}<span class="tag">{tag}</span>{/each}</div>
              {/if}
            </div>
          {/each}
        </div>
      {:else}
        <div class="list" class:selecting={selected.size > 0} use:listnav={nav}>
          {#each items as b (b.id)}
            <div
              class="row"
              class:sel={selected.has(b.id)}
              data-nav={b.id}
              role="button"
              tabindex="0"
              draggable={finePointer()}
              ondragstart={(e) => dragStart(e, b)}
              ondragend={endDrag}
              onclick={(e) => clickItem(e, b)}
              ondblclick={() => openUrl(b)}
              onkeydown={(e) => e.key === 'Enter' && e.target === e.currentTarget && (e.preventDefault(), openUrl(b))}
              oncontextmenu={(e) => { e.preventDefault(); bookmarkMenu(e, b) }}
              use:longpress={() => bookmarkMenu(null, b)}
            >
              <span class="check"><SelectBox checked={selected.has(b.id)} label={t('bookmarks.select')} onpick={(e) => (e.shiftKey && anchor !== null ? clickItem(e, b) : toggle(b))} /></span>
              <BookmarkIcon bookmark={b} size={22} />
              <span class="main">
                <a class="title" href={linkHref(b.url)} target="_blank" rel="noopener noreferrer" onclick={(e) => e.preventDefault()} draggable="false">{b.title || hostOf(b.url)}</a>
                <span class="sub">
                  <span class="host dim">{hostOf(b.url)}</span>
                  {#each b.tags || [] as tag (tag)}<span class="tag">{tag}</span>{/each}
                </span>
              </span>
              <span class="date dim">{formatDay(b.createdAt, lang)}</span>
              <RowActions actions={rowActions(b)} minWidth={520} />
              <button class="more" aria-label={t('bookmarks.more')} onclick={(e) => { e.stopPropagation(); bookmarkMenu(e, b) }}><Icon name="more" size={16} /></button>
            </div>
          {/each}
        </div>
      {/if}
      {#if hasMore}
        <div class="more-row" use:nearEnd={{ onmore: loadMore, key: items.length, enabled: !loading }}>
          <button onclick={() => load(true)} disabled={loading}>{t('bookmarks.loadMore')}</button>
        </div>
      {/if}
    </div>
  </div>
  {/if}
</AppFrame>

{#if !tool}
  <div class="fab">
    <button class="fab-btn" aria-label={t('bookmarks.new')} onclick={openNew}><Icon name="plus" size={26} /></button>
  </div>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if dialog?.kind === 'new' || dialog?.kind === 'edit'}
  <BookmarkDialog
    bookmark={dialog.kind === 'edit' ? dialog.bookmark : null}
    initial={dialog.kind === 'new' ? { url: dialog.shared?.url ?? '', title: dialog.shared?.title ?? '', folderId: dialog.shared ? 0 : folder || 0 } : {}}
    {folders}
    {tags}
    onclose={closeDialog}
    onsaved={afterSaved}
    onfolder={loadSide}
    onopen={openExisting}
  />
{:else if dialog?.kind === 'move'}
  <MoveDialog count={dialog.ids.length} {folders} initial={folder || 0} onclose={() => (dialog = null)} onmove={(target) => moveTo(dialog.ids, target)} onfolder={loadSide} />
{/if}

<style>
  /* Hülle des Knopfs "Neu" als Flex-Element: als Inline-Element brachte sie eine Textzeile mit
     Unterlänge mit, der Knopf saß dann versetzt und war nicht so hoch wie die Leiste. */
  .new-desktop {
    display: flex;
  }

  .new-btn {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: var(--bar-h, 44px);
    box-sizing: border-box;
    padding: 0 20px 0 16px;
    border: none;
    border-radius: var(--radius);
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }

  .trail {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }

  .crumb {
    padding: 2px 6px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
  }

  .crumb:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .subfolders {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
    gap: 8px;
    margin-bottom: 12px;
  }

  .subfolder {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: 10px;
    background: var(--surface);
    color: var(--text);
    text-align: left;
  }

  .subfolder:hover {
    border-color: var(--accent);
  }

  .sfname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .layout {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .bar {
    display: flex;
    gap: 10px;
    align-items: stretch;
  }

  .crumbs {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 12px;
  }

  .crumb-ico {
    display: inline-flex;
    color: var(--text);
  }

  .place {
    margin-right: 4px;
  }

  .total {
    margin-left: auto;
  }

  .selbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-color: var(--accent);
  }

  .selbar .count {
    margin-right: auto;
    font-weight: 600;
  }

  .selbar button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
  }

  .selbar .sep {
    width: 1px;
    height: 22px;
    background: var(--border);
  }

  .plain {
    display: inline-flex;
    border: none;
    background: none;
    padding: 4px;
    color: var(--text-dim);
  }

  .pane {
    flex: 1;
    min-height: 240px;
    padding: 6px 12px 18px;
  }

  .pane.loading {
    opacity: 0.6;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 80px 16px;
    text-align: center;
  }

  .empty button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .small {
    font-size: 0.82rem;
  }

  /* Liste */
  .row {
    position: relative;
    display: grid;
    grid-template-columns: 20px 22px minmax(0, 1fr) auto auto 32px;
    align-items: center;
    gap: 12px;
    min-height: 54px;
    padding: 6px 8px;
    border: 1px solid transparent;
    border-bottom-color: var(--border);
    border-radius: 8px;
    cursor: default;
    user-select: none;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.sel,
  .tile.sel {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .main {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 2px;
  }

  .title {
    overflow: hidden;
    color: var(--text);
    font-weight: 600;
    text-decoration: none;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .title:hover {
    color: var(--accent);
    text-decoration: underline;
  }

  .sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    min-width: 0;
    font-size: 0.82rem;
  }

  .host {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag {
    padding: 0 8px;
    border-radius: 999px;
    background: var(--surface-3);
    color: var(--text-dim);
    font-size: 0.75rem;
    line-height: 1.6;
  }

  .date {
    font-size: 0.82rem;
    white-space: nowrap;
  }

  .check {
    display: inline-flex;
    opacity: 0;
    transition: opacity 0.1s;
  }

  .row:hover .check,
  .row:focus-within .check,
  .tile:hover .check,
  .tile:focus-within .check,
  .sel .check,
  .selecting .check {
    opacity: 1;
  }

  .more {
    display: inline-flex;
    justify-content: center;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  /* Kacheln */
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 12px;
    padding-top: 8px;
  }

  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    padding: 14px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    user-select: none;
  }

  .tile:hover {
    background: var(--surface-2);
  }

  .tile .check {
    position: absolute;
    top: 10px;
    left: 10px;
    --sel-area: -10px;
    --sel-area-width: auto;
  }

  .tile .more {
    position: absolute;
    top: 4px;
    right: 4px;
  }

  /* Symbole der Kachel oben rechts links neben "...". */
  .tile-actions {
    position: absolute;
    top: 4px;
    right: 36px;
    z-index: 1;
  }

  .tile.sel .tile-actions {
    --ra-bg: color-mix(in srgb, var(--accent) 16%, var(--surface));
  }

  .tile-ico {
    display: flex;
    justify-content: center;
    padding: 8px 0 6px;
  }

  .tile .host {
    font-size: 0.8rem;
  }

  .desc {
    display: -webkit-box;
    margin: 2px 0 0;
    overflow: hidden;
    font-size: 0.85rem;
    line-clamp: 3;
    -webkit-line-clamp: 3;
    -webkit-box-orient: vertical;
  }

  .tags {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 4px;
  }

  .more-row {
    display: flex;
    justify-content: center;
    padding: 16px 0 4px;
  }

  .tool-page {
    padding: 14px 16px;
    max-width: 900px;
    margin-bottom: 16px;
  }

  .fab {
    display: none;
  }

  @media (hover: none) {
    .check {
      opacity: 1;
    }
  }

  @media (max-width: 900px) {
    .new-desktop,
    .lbl {
      display: none;
    }

    .bar {
      flex-wrap: wrap;
    }

    /* Genau so hoch wie die Werkzeugkarten (--bar-h, wie der Knopf "Neu" der übrigen Seiten),
       als feste Höhe: mit größerer Schrift des Systems wuchs die Karte sonst auf 56 bis 96 px.
       Lange Pfade rollen seitlich wie am Rechner. */
    .crumbs {
      flex-basis: 100%;
      height: var(--bar-h, 44px);
      min-width: 0;
      flex-wrap: nowrap;
      overflow-x: auto;
      overflow-y: hidden;
      scrollbar-width: none;
      white-space: nowrap;
    }

    .pane {
      padding: 4px 8px 90px;
    }

    .row {
      grid-template-columns: 20px 22px minmax(0, 1fr) 32px;
    }

    .date {
      display: none;
    }

    .grid {
      grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
    }

    .fab {
      display: block;
      position: fixed;
      right: 18px;
      /* Über der unteren Leiste und dem Player; --bottom-nav enthält schon den sicheren Rand. */
      bottom: calc(var(--player-space, 0px) + var(--bottom-nav, 0px) + 16px);
      z-index: 30;
    }

    .fab-btn {
      display: grid;
      place-items: center;
      width: 58px;
      height: 58px;
      padding: 0;
      border: none;
      border-radius: 18px;
      background: var(--accent);
      color: var(--accent-text);
      box-shadow: var(--shadow);
    }
  }

  /* Leiste über dem Inhalt: auf dem Rechner überall dieselbe Höhe (--bar-h); was nicht passt,
     rollt seitlich statt die Leiste höher zu machen. */
  @media (min-width: 901px) {
    .bar {
      height: var(--bar-h, 44px);
    }

    .crumbs {
      flex-wrap: nowrap;
      overflow-x: auto;
      overflow-y: hidden;
      scrollbar-width: none;
      white-space: nowrap;
    }
  }
</style>
