<script>
  import { imgready } from '../../lib/imgready.js'
  // Bibliothek "Bücher": alle E-Books, die das Konto lesen darf, mit Cover, Titel, Autor, Serie
  // und eigenem Fortschritt. Die Bücher bleiben gewöhnliche Dateien in ihren Ordnern; hier ist nur
  // eine Sicht darauf. Oben eine Reihe "Weiterlesen", links eigene Kategorien und Filter nach
  // Stand, Autor und Serie, rechts die Detailleiste.
  // Bedienung wie in der Ablage: Klick wählt (Strg ergänzt, Umschalt bis hierher), Doppelklick
  // oder Enter öffnet, der runde Knopf auf dem Cover öffnet direkt. Auf Geräten ohne Maus öffnet
  // ein Tipp, solange nichts ausgewählt ist.
  import { MediaQuery } from 'svelte/reactivity'
  import JumpList from '../JumpList.svelte'
  import { gridColumns } from '../../lib/paging.js'
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import ToolMenu from '../ToolMenu.svelte'
  import { setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import PageBar from '../PageBar.svelte'
  import { onMount, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import { keepsSelection } from '../../lib/dragselect.js'
  import Icon from '../Icon.svelte'
  import SelectDot from '../SelectDot.svelte'
  import SelectionBar from '../SelectionBar.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import BookDetails from '../books/BookDetails.svelte'
  import CategoriesDialog from '../books/CategoriesDialog.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { thumbUrl, thumbSrcset, fileUrl } from '../../lib/files.js'
  import { sizesOf, edgeMax } from '../../lib/srcset.js'
  import { relativeTime } from '../../lib/backup.js'
  import {
    getLibrary,
    percent,
    hasCoverThumb,
    bookTileSizes,
    bookTileWidth,
    libraryOfflineItem,
    getBookRoots,
    putBookRoots,
    bookKey,
    categoryFromQuery,
    categoryPath,
    clickSelection,
    applyCategoryDelta,
    moveId,
    createBookCategory,
    renameBookCategory,
    deleteBookCategory,
    orderBookCategories,
    setItemCategories,
    bulkItemCategories,
  } from '../../lib/books.js'
  import RootsPage from '../music/RootsPage.svelte'
  import Viewer from '../files/Viewer.svelte'
  import { offlineSupported } from '../../lib/offline.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import { isMarked, isLoading, toggleMark, offline } from '../../lib/offlinestore.svelte.js'
  import { setHeaderActions } from '../../lib/headerbar.svelte.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { runFileOp } from '../../lib/progress.svelte.js'
  import { createDetails } from '../../lib/detailsheet.svelte.js'
  import { coarsePointer, longpress } from '../files/press.js'

  let { me, onLogout, query = '' } = $props()

  let drawer = $state(false)
  let items = $state([])
  let authors = $state([])
  let series = $state([])
  let categories = $state([])
  let uncategorized = $state(0)
  let loading = $state(true)
  let error = $state('')
  // Filter wie beim letzten Verlassen (lib/sectionmemory.js).
  const kept = openSection('books')
  let q = $state(kept?.q || '')
  let status = $state(kept?.status || '')
  let author = $state(kept?.author || '')
  let serie = $state(kept?.series || '')
  // Kategorie aus der Adresse (?category=<n> bzw. none), damit Zurück im Browser wirkt.
  // svelte-ignore state_referenced_locally
  let category = $state(categoryFromQuery(query))
  let sort = $state('title')
  let marks = $state.raw(null) // Sprungmarken der Liste (JumpList)
  let gridEl = $state(null)
  let gridW = $state(0)
  // Spalten nach der Breite samt Sprungleiste; auf dem Handy kleinere Kacheln.
  const phone = new MediaQuery('max-width: 600px')
  let gridCols = $derived(gridColumns(gridW, phone.current ? tileW * 0.78 : tileW, 16))
  function bookY(i) {
    const c = gridEl?.children
    return c?.[i] ? c[i].getBoundingClientRect().top - c[0].getBoundingClientRect().top : 0
  }
  let reading = $state([])
  let open = $state(null)
  let readerModule = $state(null)
  let lang = $derived(currentLanguage())
  // Ohne Bücherordner zeigt die Seite statt der Bibliothek den Hinweis zum Wählen.
  let rootsSet = $state(true)
  // Seite Bücherordner (tab=roots) statt der Bibliothek.
  let rootsPage = $derived(new URLSearchParams(query || '').get('tab') === 'roots')
  // PDF öffnen im Betrachter der Ablage (der E-Book-Leser kann kein PDF).
  let pdf = $state(null)
  // Größe der Cover im Raster, je Browser gemerkt.
  let tileSize = $state(readTileSize())
  let tileW = $derived(bookTileWidth(tileSize))
  // Breite für sizes: das Raster dehnt die Kacheln bis knapp zur doppelten Mindestbreite.
  let gridSizes = $derived(sizesOf(`(max-width: 600px) ${Math.round(tileW * 0.78 * 1.4)}px, ${Math.round(tileW * 1.3)}px`))
  let coverMax = $derived(edgeMax(offline.active))

  // Auswahl (Schlüssel bookKey) und Anker für Umschalt.
  let selected = $state(new Set())
  let anchor = null
  const details = createDetails('bookDetails', true)
  let ctx = $state(null)
  let bulkCats = $state(false)
  let dragCat = $state(null)

  // Alle bekannten Bücher (Bibliothek und Weiterlesen) nach Schlüssel.
  let byKey = $derived.by(() => {
    const m = new Map()
    for (const b of reading) m.set(bookKey(b), b)
    for (const b of items) m.set(bookKey(b), b)
    return m
  })
  let selectedBooks = $derived([...selected].map((k) => byKey.get(k)).filter(Boolean))
  let detailsShown = $derived(rootsSet && !rootsPage && details.on && (!details.sheet || selectedBooks.length > 0))
  let currentCategory = $derived(category && category !== 'none' ? categories.find((c) => String(c.id) === category) : null)
  let noFilter = $derived(!q && !author && !serie && !status && !category)

  function readTileSize() {
    try {
      const v = localStorage.getItem('fnx-book-tiles')
      return v in bookTileSizes ? v : 'medium'
    } catch {
      return 'medium'
    }
  }

  function setTileSize(v) {
    tileSize = v
    try {
      localStorage.setItem('fnx-book-tiles', v)
    } catch {
      // ohne Speicher gilt die Wahl nur bis zum Neuladen
    }
  }

  let run = 0
  async function load() {
    const n = ++run
    loading = true
    try {
      const [res, cont] = await Promise.all([
        getLibrary({ q, author, series: serie, status, sort, category }),
        getLibrary({ status: 'reading', sort: 'read' }),
      ])
      if (n !== run) return
      items = res.items || []
      marks = res.marks || null
      rootsSet = res.rootsSet !== false
      authors = res.authors || []
      series = res.series || []
      categories = res.categories || []
      uncategorized = res.uncategorized || 0
      reading = (cont.items || []).slice(0, 8)
      // Eine gelöschte Kategorie (gemerkt oder in einer alten Adresse) fällt weg.
      if (category && category !== 'none' && !categories.some((c) => String(c.id) === category)) navigate('/books', { keep: true })
      // Ausgewählte, die es nicht mehr gibt (gelöscht, aus dem Filter gefallen), fallen weg.
      const keep = new Set([...items, ...reading].map(bookKey))
      if ([...selected].some((k) => !keep.has(k))) selected = new Set([...selected].filter((k) => keep.has(k)))
      error = ''
    } catch (err) {
      if (n === run) error = errorText(err)
    } finally {
      if (n === run) loading = false
    }
  }

  let mounted = false
  onMount(() => {
    // Erst mit der gemerkten Sortierung laden, sonst käme die Liste zweimal.
    sortPref.ready.then(() => {
      mounted = true
      load()
    })
  })

  // Sortierung je Konto gemerkt (viewprefs, Schlüssel books); kommt sie nach dem ersten Laden,
  // wird neu geladen.
  const sortPref = useSectionViewPref('books', { view: 'grid', sort: 'title', desc: false }, (p) => {
    const changed = p.sort !== sort
    sort = p.sort
    if (changed && mounted) load()
  })

  function pickSort(id) {
    sort = id
    sortPref.save({ sort })
    load()
  }

  // Andere Kategorie in der Adresse (Klick in der Leiste, Zurück im Browser): neu laden.
  $effect(() => {
    const c = categoryFromQuery(query)
    untrack(() => {
      if (c === category) return
      category = c
      if (c) {
        status = ''
      }
      if (mounted) load()
    })
  })

  keepSection('books', () => ({ path: categoryPath(category), state: { q, status, author, series: serie } }))

  function clearKept() {
    q = ''
    status = ''
    author = ''
    serie = ''
    setSearchText('')
  }

  // Gezielter Link bei offenen Büchern, auch ein Klick auf "Bücher" in der Navigation.
  onSectionLink('books', () => {
    if (!q && !status && !author && !serie) return
    clearKept()
    load()
  })

  function clearFilters() {
    clearKept()
    if (category) navigate('/books', { keep: true })
    else load()
  }

  let filterChips = $derived.by(() => {
    const out = []
    const add = (on, icon, label, clear) => on && out.push({ icon, label, clear: () => (clear(), load()) })
    add(q.trim(), 'search', t('bookmarks.searchFor', { q: q.trim() }), () => ((q = ''), setSearchText('')))
    add(status, 'book', t('books.status.' + status), () => (status = ''))
    if (category) out.push({ icon: 'tag', label: currentCategory?.name || (category === 'none' ? t('books.cat.uncategorized') : t('books.cat.title')), clear: () => navigate('/books', { keep: true }) })
    add(author, 'user', author, () => (author = ''))
    add(serie, 'book', serie, () => (serie = ''))
    return out
  })

  let timer

  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('books', () => t('search.in', { area: t('books.title') }), (v) => {
    q = v
    onsearch()
  }, () => q))

  function onsearch() {
    clearTimeout(timer)
    timer = setTimeout(load, 250)
  }

  function pick(kind, value) {
    if (kind === 'status') {
      status = value
      // Ein Stand zeigt die ganze Bibliothek: Kategorie, Autor und Serie fallen weg.
      if (category || rootsPage) {
        drawer = false
        navigate('/books', { keep: true })
        if (!category) load()
        return
      }
    }
    if (rootsPage) navigate(categoryPath(category), { keep: true })
    if (kind === 'author') author = author === value ? '' : value
    if (kind === 'series') serie = serie === value ? '' : value
    drawer = false
    load()
  }

  function pickCategory(c) {
    drawer = false
    navigate(categoryPath(category === c && !rootsPage ? '' : c), { keep: true })
  }

  function openBook(b) {
    if (b.kind === 'pdf') {
      pdf = { area: b.areaId, path: b.path, name: b.name, size: b.size, mtime: b.mtime, isDir: false }
      return
    }
    readerModule ??= import('../files/BookReader.svelte')
    open = b
  }

  function closeBook() {
    open = null
    load()
  }

  // --- Auswahl ---

  function clickBook(e, b, list) {
    const r = clickSelection(selected, list.map(bookKey), bookKey(b), {
      ctrl: e.ctrlKey || e.metaKey,
      shift: e.shiftKey,
      coarse: coarsePointer(),
      anchor,
    })
    if (r.open) {
      openBook(b)
      return
    }
    details.picked()
    selected = r.selected
    anchor = r.anchor
  }

  function toggleOne(b) {
    details.picked()
    const next = new Set(selected)
    const k = bookKey(b)
    next.has(k) ? next.delete(k) : next.add(k)
    selected = next
    anchor = k
  }

  function clearSelection() {
    selected = new Set()
  }

  function selectAll() {
    selected = new Set(items.map(bookKey))
  }

  // Pfeiltasten über lib/listnav.js: der Eintrag wird gewählt, Umschalt wählt einen Bereich,
  // Enter öffnet.
  const navOpts = {
    grid: true,
    activate: (el) => {
      const k = el.dataset.key
      if (!k) return
      selected = new Set([k])
      anchor = k
    },
    open: (el) => {
      const b = byKey.get(el.dataset.key)
      if (b) openBook(b)
    },
    range: (a, b, els) => {
      selected = new Set(rangeOf(els, a, b).map((el) => el.dataset.key).filter(Boolean))
    },
    current: () => (anchor ? document.querySelector(`[data-nav][data-key="${CSS.escape(anchor)}"]`) : null),
  }

  function onkey(e) {
    const el = e.target
    if (el?.tagName === 'INPUT' || el?.tagName === 'TEXTAREA' || el?.isContentEditable) return
    if (document.querySelector('[role="dialog"], [role="menu"]') || open || pdf) return
    if (e.key === 'Escape' && selected.size) {
      clearSelection()
    } else if (e.key === 'Delete' && selectedBooks.length && selectedBooks.every((b) => b.canDelete)) {
      e.preventDefault()
      removeBooks(selectedBooks)
    }
  }

  function backgroundClick(e) {
    if (e.target === e.currentTarget && selected.size && !coarsePointer() && !keepsSelection(e)) clearSelection()
  }

  $effect(() => {
    setHeaderActions('books', selected.size > 0 && !rootsPage ? selActions : null)
    return () => setHeaderActions('books', null)
  })

  // --- Löschen über die Ablage (Papierkorb) ---

  async function removeBooks(list) {
    if (!list.length) return
    const msg = list.length === 1 ? t('books.deleteOne', { name: list[0].title || list[0].name }) : t('books.deleteMany', { n: list.length })
    if (!(await askConfirm(msg, { danger: true, okLabel: t('files.delete') }))) return
    const byArea = new Map()
    for (const b of list) {
      if (!byArea.has(b.areaId)) byArea.set(b.areaId, [])
      byArea.get(b.areaId).push(b.path)
    }
    let failed = 0
    for (const [area, paths] of byArea) {
      try {
        const res = await runFileOp('/m/files/delete', { area, paths })
        if (res?.errors?.length && !res.inCard) failed += res.errors.length
      } catch (err) {
        error = errorText(err)
      }
    }
    if (failed) error = t('books.deleteFailed', { n: failed })
    const gone = new Set(list.map(bookKey))
    selected = new Set([...selected].filter((k) => !gone.has(k)))
    load()
  }

  // --- Kategorien ---

  async function createCategory(name) {
    const c = await createBookCategory(name)
    categories = [...categories, { ...c, count: 0 }]
    return c
  }

  async function newCategory() {
    const name = await askText(t('books.cat.new'))
    if (!name?.trim()) return
    try {
      await createCategory(name.trim())
    } catch (err) {
      error = errorText(err)
    }
  }

  async function renameCategory(c) {
    const name = await askText(t('books.cat.renameTitle'), c.name)
    if (!name?.trim() || name.trim() === c.name) return
    try {
      const r = await renameBookCategory(c.id, name.trim())
      categories = categories.map((x) => (x.id === c.id ? { ...x, name: r.name } : x))
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeCategory(c) {
    if (!(await askConfirm(t('books.cat.confirmDelete', { name: c.name }), { danger: true, okLabel: t('books.cat.delete') }))) return
    try {
      await deleteBookCategory(c.id)
      if (category === String(c.id)) navigate('/books', { keep: true })
      else load()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines Buchs (Rechtsklick, auf dem Handy langes Drücken) mit den Aktionen von
  // Auswahlleiste und Detailleiste. Ein nicht gewähltes Buch wird zuvor allein gewählt, langes
  // Drücken ergänzt die Auswahl.
  function bookMenu(e, b) {
    const k = bookKey(b)
    if (e) {
      e.preventDefault()
      if (!selected.has(k)) selected = new Set([k])
    } else if (!selected.has(k)) selected = new Set([...selected, k])
    const list = selectedBooks.length ? selectedBooks : [b]
    const one = list.length === 1
    const items = []
    if (one) {
      items.push({ icon: 'book-open', label: t('books.read'), action: () => openBook(b) })
      items.push({ icon: 'download', label: t('files.download'), href: fileUrl(b.areaId, b.path, true) })
      items.push({ icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(b.areaId, b.path) })
      items.push({ divider: true })
    }
    items.push({ icon: 'tag', label: t('books.cat.title'), action: () => (bulkCats = true) })
    if (one && offline.supported) {
      const item = libraryOfflineItem(b)
      if (item) items.push({ icon: 'download', label: isMarked(item) ? t('offline.unmark') : t('offline.mark'), disabled: isLoading(item), action: () => toggleMark(item) })
    }
    if (list.every((x) => x.canDelete)) {
      items.push({ divider: true })
      items.push({ icon: 'trash', label: t('files.delete'), danger: true, action: () => removeBooks(list) })
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : one ? b.title : t('files.selected', { n: list.length }), items }
  }

  function categoryMenu(e, c) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: c.name,
      items: [
        { icon: 'edit', label: t('books.cat.rename'), action: () => renameCategory(c) },
        { icon: 'trash', label: t('books.cat.delete'), danger: true, action: () => removeCategory(c) },
      ],
    }
  }

  async function dropCategory(target) {
    const from = dragCat
    dragCat = null
    if (from === null || from === target) return
    const ids = moveId(categories.map((c) => c.id), from, target)
    const counts = new Map(categories.map((c) => [c.id, c.count]))
    categories = ids.map((id) => categories.find((c) => c.id === id))
    try {
      const r = await orderBookCategories(ids)
      categories = (r.categories || []).map((c) => ({ ...c, count: counts.get(c.id) || 0 }))
    } catch (err) {
      error = errorText(err)
      load()
    }
  }

  async function setCategories(b, ids) {
    const before = b.categories || []
    try {
      const r = await setItemCategories(b.areaId, b.path, ids)
      const after = r.categoryIds || ids
      const d = applyCategoryDelta(categories, uncategorized, before, after)
      categories = d.categories
      uncategorized = d.uncategorized
      const k = bookKey(b)
      items = items.map((x) => (bookKey(x) === k ? { ...x, categories: after } : x))
      reading = reading.map((x) => (bookKey(x) === k ? { ...x, categories: after } : x))
    } catch (err) {
      error = errorText(err)
    }
  }

  async function applyBulk(changes) {
    bulkCats = false
    try {
      const res = await bulkItemCategories(selectedBooks, changes.add, changes.remove)
      if (res.errors?.length) error = t('books.deleteFailed', { n: res.errors.length })
    } catch (err) {
      error = errorText(err)
    }
    load()
  }

  const statuses = ['', 'reading', 'unread', 'finished']

  // Offline verfügbar je Buch (nur über HTTPS mit Service Worker).
  const canOffline = typeof window !== 'undefined' && offlineSupported()
  const itemOf = (b) => libraryOfflineItem(b)
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <nav class="side">
      <div class="section">{t('books.title')}</div>
      {#each statuses as s (s)}
        <button class="item" class:here={status === s && !author && !serie && !category && !rootsPage} onclick={() => ((author = ''), (serie = ''), pick('status', s))}>
          <Icon name="book" size={18} /><span>{t('books.status.' + (s || 'all'))}</span>
        </button>
      {/each}
      <div class="section row-head">
        <span>{t('books.cat.title')}</span>
        <button class="add" title={t('books.cat.new')} aria-label={t('books.cat.new')} onclick={newCategory}><Icon name="plus" size={14} /></button>
      </div>
      {#each categories as c (c.id)}
        <button
          class="item"
          class:here={category === String(c.id) && !rootsPage}
          class:dropping={dragCat !== null && dragCat !== c.id}
          draggable="true"
          ondragstart={(e) => ((dragCat = c.id), e.dataTransfer.setData('text/plain', String(c.id)), (e.dataTransfer.effectAllowed = 'move'))}
          ondragend={() => (dragCat = null)}
          ondragover={(e) => dragCat !== null && e.preventDefault()}
          ondrop={(e) => (e.preventDefault(), dropCategory(c.id))}
          oncontextmenu={(e) => categoryMenu(e, c)}
          use:longpress={() => categoryMenu(null, c)}
          onclick={() => pickCategory(String(c.id))}
        >
          <Icon name="tag" size={18} /><span>{c.name}</span><span class="count">{c.count}</span>
        </button>
      {/each}
      {#if categories.length}
        <button class="item" class:here={category === 'none' && !rootsPage} onclick={() => pickCategory('none')}>
          <Icon name="tag" size={18} /><span class="dim">{t('books.cat.uncategorized')}</span><span class="count">{uncategorized}</span>
        </button>
      {/if}
      {#if authors.length}
        <div class="section">{t('books.authors')}</div>
        {#each authors as a (a)}
          <button class="item sub" class:here={author === a} onclick={() => pick('author', a)}><span>{a}</span></button>
        {/each}
      {/if}
      {#if series.length}
        <div class="section">{t('books.series')}</div>
        {#each series as s (s)}
          <button class="item sub" class:here={serie === s} onclick={() => pick('series', s)}><span>{s}</span></button>
        {/each}
      {/if}
      <div class="section">{t('books.tools')}</div>
      <button class="item" class:here={rootsPage} onclick={() => ((drawer = false), navigate('/books?tab=roots', { keep: true }))}>
        <Icon name="folder" size={18} /><span>{t('books.roots.title')}</span>
      </button>
    </nav>
  {/snippet}


  {#if rootsPage}
    <RootsPage
      kind="books"
      isAdmin={!!me?.isAdmin}
      load={getBookRoots}
      store={putBookRoots}
      title={t('books.roots.title')}
      hint={t('books.roots.hint')}
      none={t('books.roots.none')}
      onchange={() => load()}
    />
  {:else}
  <!-- Die Leiste steht immer da, damit der Ort auch ohne Bücherordner in der Titelkarte steht. -->
  {#snippet bookTools()}
    <SortMenu fields={['title', 'author', 'added', 'read'].map((id) => ({ id, label: t('books.sort.' + id) }))} key={sort} onpick={pickSort} />
    <ToolMenu icon="grid" label={t('docs.tileSize')} items={Object.keys(bookTileSizes).map((k) => ({ label: t('docs.tileSize.' + k), active: tileSize === k, action: () => setTileSize(k) }))} />
    {#if !details.sheet}<button title={t('files.details')} aria-label={t('files.details')} class:on={details.on} onclick={details.toggle}><Icon name="info" size={18} /></button>{/if}
  {/snippet}
  <PageBar
    icon={category ? 'tag' : 'book'}
    title={currentCategory?.name || (category === 'none' ? t('books.cat.uncategorized') : '') || author || serie || t('books.status.' + (status || 'all'))}
    tools={rootsSet ? bookTools : null}
  />
  {#if rootsSet}<FilterBar items={filterChips} onclear={clearFilters} />{/if}

  {#if error}<p class="error">{error} <button class="plain" onclick={() => (error = '')} aria-label={t('files.close')}><Icon name="close" size={14} /></button></p>{/if}

  <div class="layout">
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div class="main-col" role="presentation" onclick={backgroundClick}>
  <!-- Pfeiltasten (lib/listnav.js): Weiterlesen und Bibliothek als ein Raster; der Eintrag wird
       gewählt, Umschalt wählt einen Bereich, Enter öffnet. -->
  <div use:listnav={navOpts} role="presentation" class:selecting={selected.size > 0} onclick={backgroundClick}>
  {#if reading.length && noFilter}
    <section>
      <h2>{t('books.continue')}</h2>
      <div class="row">
        {#each reading as b (bookKey(b))}
          <button
            class="cont card"
            class:picked={selected.has(bookKey(b))}
            data-nav
            data-key={bookKey(b)}
            onclick={(e) => clickBook(e, b, reading)}
            ondblclick={() => openBook(b)}
            oncontextmenu={(e) => bookMenu(e, b)}
            use:longpress={() => bookMenu(null, b)}
          >
            <span class="cover small">
              {#if b.hasCover && hasCoverThumb(b.name)}<img use:imgready src={thumbUrl(b.areaId, b.path, 256, b.mtime)} srcset={thumbSrcset(b.areaId, b.path, b.mtime, { min: 128, max: Math.min(512, coverMax), aspect: 0.67 })} sizes={sizesOf('64px')} alt="" loading="lazy" />{:else}<span class="ph">{b.title.slice(0, 1)}</span>{/if}
            </span>
            <span class="meta">
              <strong>{b.title}</strong>
              <span class="dim">{b.author}</span>
              <span class="bar"><span style:width={percent(b.fraction) + '%'}></span></span>
              <span class="dim small">{percent(b.fraction)} % · {relativeTime(b.lastRead, lang)}</span>
            </span>
            <span class="tread small-read" role="button" tabindex="-1" title={t('books.read')} aria-label={t('books.readNow', { name: b.title })} onclick={(e) => { e.stopPropagation(); openBook(b) }} onkeydown={() => {}}><Icon name="book-open" size={16} /></span>
          </button>
        {/each}
      </div>
    </section>
  {/if}

  {#if !rootsSet}
    <div class="noroots card">
      <Icon name="folder" size={32} />
      <h2>{t('books.roots.emptyTitle')}</h2>
      <p class="dim">{t('books.roots.emptyText')}</p>
      <button class="accent" onclick={() => navigate('/books?tab=roots', { keep: true })}>{t('books.roots.pick')}</button>
    </div>
  {:else if loading && items.length === 0}
    <p class="dim">{t('app.loading')}</p>
  {:else if items.length === 0}
    <div class="empty card">
      <Icon name="book" size={44} />
      <p>{noFilter ? t('books.none') : t('books.noneFiltered')}</p>
      {#if !noFilter}<button onclick={clearFilters}>{t('photos.filter.clear')}</button>{/if}
    </div>
  {:else}
    <JumpList {marks} yOf={bookY} bind:outerW={gridW}>
    <div class="grid" bind:this={gridEl} style:grid-template-columns="repeat({gridCols}, minmax(0, 1fr))">
      {#each items as b (bookKey(b))}
        <div class="book sel-host" class:picked={selected.has(bookKey(b))} role="group" oncontextmenu={(e) => bookMenu(e, b)} use:longpress={() => bookMenu(null, b)}>
          <button class="cover-btn" data-nav data-key={bookKey(b)} onclick={(e) => clickBook(e, b, items)} ondblclick={() => openBook(b)} title={b.path}>
            <span class="cover">
              {#if b.hasCover && hasCoverThumb(b.name)}<img use:imgready src={thumbUrl(b.areaId, b.path, 256, b.mtime)} srcset={thumbSrcset(b.areaId, b.path, b.mtime, { max: coverMax, aspect: 0.67 })} sizes={gridSizes} alt="" loading="lazy" />{:else}<span class="ph">{b.title}</span>{/if}
              {#if b.finished}<span class="badge done"><Icon name="check" size={14} /></span>{:else if b.fraction > 0}<span class="bar on-cover"><span style:width={percent(b.fraction) + '%'}></span></span>{/if}
              <span class="tread" role="button" tabindex="-1" title={t('books.read')} aria-label={t('books.readNow', { name: b.title })} onclick={(e) => { e.stopPropagation(); openBook(b) }} ondblclick={(e) => e.stopPropagation()} onkeydown={() => {}}><Icon name="book-open" size={20} /></span>
            </span>
          </button>
          <SelectDot on={selected.has(bookKey(b))} visible={selected.size > 0} label={t('books.select', { name: b.title })} onclick={() => toggleOne(b)} />
          {#if canOffline}
            <button
              class="off"
              class:on={isMarked(itemOf(b))}
              title={isMarked(itemOf(b)) ? t('books.offlineOn') : t('books.offline')}
              aria-label={t('books.offline')}
              onclick={(e) => { e.stopPropagation(); if (!isLoading(itemOf(b))) toggleMark(itemOf(b)) }}
            ><Icon name="download" size={14} /></button>
          {/if}
          <button class="info" tabindex="-1" onclick={(e) => clickBook(e, b, items)} ondblclick={() => openBook(b)}>
            <strong class="bt">{b.title}</strong>
            <span class="dim ba">{b.author}{#if b.series}<br />{b.series}{b.seriesIndex ? ' ' + b.seriesIndex : ''}{/if}</span>
          </button>
        </div>
      {/each}
    </div>
    </JumpList>
  {/if}
  </div>
  </div>

  {#if detailsShown}
    <BookDetails
      books={selectedBooks}
      {categories}
      onclose={details.toggle}
      onread={openBook}
      ondelete={removeBooks}
      onsetcategories={setCategories}
      oncreate={createCategory}
      onbulkcategories={() => (bulkCats = true)}
    />
  {/if}
  </div>
  {/if}
</AppFrame>

{#snippet selActions()}
  <SelectionBar label={t('files.selected', { n: selected.size })} onclear={clearSelection}>
    {#if selectedBooks.length === 1}
      <button data-prio="1" title={t('books.read')} onclick={() => openBook(selectedBooks[0])}><Icon name="book-open" size={16} /><span class="lbl">{t('books.read')}</span></button>
    {/if}
    {#if details.sheet && selectedBooks.length}<button data-prio="1" class:on={details.on} title={t('files.details')} onclick={details.toggle}><Icon name="info" size={16} /><span class="lbl">{t('files.details')}</span></button>{/if}
    <button data-prio="2" title={t('books.cat.title')} onclick={() => (bulkCats = true)}><Icon name="tag" size={16} /><span class="lbl">{t('books.cat.title')}</span></button>
    {#if selectedBooks.length && selectedBooks.every((b) => b.canDelete)}
      <button data-prio="2" data-write title={t('files.delete')} onclick={() => removeBooks(selectedBooks)}><Icon name="trash" size={16} /><span class="lbl">{t('files.delete')}</span></button>
    {/if}
    <span class="sep"></span>
    <button data-prio="6" title={t('select.all')} onclick={selectAll}><Icon name="check-square" size={16} /><span class="lbl">{t('select.all')}</span></button>
  </SelectionBar>
{/snippet}

{#if bulkCats && selectedBooks.length}
  <CategoriesDialog books={selectedBooks} {categories} oncreate={createCategory} onapply={applyBulk} onclose={() => (bulkCats = false)} />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if pdf}
  <Viewer items={[pdf]} index={0} onclose={() => (pdf = null)} onindex={() => {}} />
{/if}

{#if open && readerModule}
  {#await readerModule then mod}
    {@const Reader = mod.default}
    <Reader area={open.areaId} path={open.path} name={open.name} mtime={open.mtime} size={open.size} onclose={closeBook} />
  {/await}
{/if}

<style>
  .noroots {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    max-width: 520px;
    margin: 40px auto;
    padding: 28px;
    text-align: center;
  }

  .layout {
    display: flex;
    gap: var(--gap-edge, 14px);
    align-items: flex-start;
  }

  .main-col {
    flex: 1;
    min-width: 0;
    align-self: stretch;
  }

  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .section {
    margin: 14px 12px 4px;
    color: var(--text-dim);
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .row-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .add {
    display: inline-flex;
    padding: 3px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
  }

  .add:hover {
    background: var(--surface-2);
    color: var(--accent);
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .item span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .item .count {
    margin-left: auto;
    flex: none;
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .item.sub {
    padding-left: 40px;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.dropping:hover {
    outline: 2px dashed var(--accent);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  h2 {
    margin: 0 0 10px;
    font-size: 1rem;
  }

  section {
    margin-bottom: 22px;
  }

  .row {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: minmax(260px, 320px);
    gap: var(--gap-edge, 14px);
    overflow-x: auto;
    padding-bottom: 6px;
  }

  .cont {
    position: relative;
    display: flex;
    gap: 12px;
    padding: 10px;
    border: 1px solid var(--border);
    color: var(--text);
    text-align: left;
  }

  .cont.picked {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .meta {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    flex: 1;
  }

  .meta strong,
  .meta .dim {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .grid {
    display: grid;
    gap: 18px var(--gap-edge, 14px);
  }

  .book {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }

  .cover-btn,
  .info {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    min-width: 0;
  }

  .cover {
    position: relative;
    aspect-ratio: 2 / 3;
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
    border-radius: 6px;
    background: linear-gradient(160deg, var(--accent-soft), var(--surface-2));
    box-shadow: var(--shadow);
  }

  .cover.small {
    flex: none;
    width: 64px;
    box-shadow: none;
  }

  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .ph {
    padding: 10px;
    color: var(--accent);
    font-weight: 600;
    text-align: center;
    overflow: hidden;
    display: -webkit-box;
    -webkit-line-clamp: 5;
    line-clamp: 5;
    -webkit-box-orient: vertical;
  }

  /* Runder Knopf "Lesen" auf dem Cover, gestaltet wie der Abspielknopf der Alben. */
  .tread {
    position: absolute;
    right: 8px;
    bottom: 14px;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
    opacity: 0;
    transition: opacity 0.12s;
  }

  .tread.small-read {
    right: 10px;
    bottom: 10px;
    width: 32px;
    height: 32px;
  }

  .cover-btn:hover .tread,
  .cover-btn:focus-visible .tread,
  .cont:hover .tread,
  .cont:focus-visible .tread {
    opacity: 1;
  }

  /* Ohne Maus öffnet ein Tipp ohnehin (wie bei den Alben); erst während einer Auswahl, wenn ein
     Tipp auswählt, erscheint der Knopf, damit Lesen weiter direkt geht. */
  @media (hover: none) {
    .selecting .tread {
      opacity: 0.9;
    }
  }

  .off {
    position: absolute;
    top: 6px;
    left: 6px;
    z-index: 2;
    display: inline-flex;
    padding: 5px;
    border: none;
    border-radius: 50%;
    background: rgb(0 0 0 / 0.5);
    color: #fff;
    opacity: 0;
  }

  .book:hover .off,
  .off.on,
  .off:focus-visible {
    opacity: 1;
  }

  .off.on {
    background: var(--accent);
    color: var(--accent-text);
  }

  @media (hover: none) {
    .off {
      opacity: 0.85;
    }
  }

  .cover-btn:hover .cover,
  .book.picked .cover {
    outline: 2px solid var(--accent);
  }

  .book.picked .cover {
    outline-width: 3px;
  }

  .bt,
  .ba {
    overflow: hidden;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
  }

  .ba {
    font-size: 0.85rem;
  }

  .bar {
    display: block;
    height: 4px;
    border-radius: 2px;
    background: var(--surface-2);
    overflow: hidden;
  }

  .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
  }

  .bar.on-cover {
    position: absolute;
    left: 6px;
    right: 6px;
    bottom: 6px;
    background: rgb(0 0 0 / 0.45);
  }

  /* Gelesen: Haken unten links (oben rechts sitzt der Auswahlkreis). */
  .badge.done {
    position: absolute;
    left: 6px;
    bottom: 6px;
    display: inline-flex;
    padding: 3px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
  }

  .small {
    font-size: 0.8rem;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 60px 16px;
    color: var(--text-dim);
    text-align: center;
  }
</style>
