<script>
  // Sicht "Fotos": alle Fotos und Videos aus den Fotoordnern des Kontos als Zeitleiste (Tag,
  // Monat, Jahr) oder gruppiert nach Kamera, Dateityp oder Ordner. Die Dateien bleiben gewöhnliche
  // Dateien der Ablage; Begleitdateien (.xmp usw.) erscheinen hier nie. Favorit, Sterne,
  // Farbetikett und Stichwörter sind privat je Konto und lassen sich direkt im Raster setzen:
  // Herz auf der Kachel, Auswahlleiste, Tasten (0 bis 5 Sterne, F Favorit, Alt+1 bis 9
  // Farbetikett, Alt+0 keines) und im Betrachter unter dem Bild.
  // Die Liste kommt seitenweise: der Server nennt Gruppen und Gesamtzahl, das Raster fordert
  // fehlende Seiten an, sobald sie ins Bild kommen.
  import { onMount, tick, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import PageBar from '../PageBar.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import ToolMenu from '../ToolMenu.svelte'
  import SortMenu from '../SortMenu.svelte'
  import SelectionBar from '../SelectionBar.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import Dialog from '../files/Dialog.svelte'
  import Viewer from '../files/Viewer.svelte'
  import RootsPage from '../music/RootsPage.svelte'
  import PhotoGrid from '../photos/PhotoGrid.svelte'
  import MarksBar from '../photos/MarksBar.svelte'
  import KeywordDialog from '../photos/KeywordDialog.svelte'
  import ShareDialog from '../files/ShareDialog.svelte'
  import { canShareLinks } from '../../lib/shares.js'
  import { MAX_SEND, canSendFiles, sendFiles, shareRefs } from '../../lib/photoshare.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { arrival, navigate } from '../../lib/router.svelte.js'
  import { keepSection, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import { setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import { setHeaderActions } from '../../lib/headerbar.svelte.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { fileUrl } from '../../lib/files.js'
  import { showInFolder as revealInFolder } from '../../lib/reveal.js'
  import { runFileOp } from '../../lib/progress.svelte.js'
  import { errorList } from '../../lib/progress.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { formatBytes } from '../../lib/format.js'
  import { photoDetails } from '../../lib/photoinfo.js'
  import { formatDocDate } from '../../lib/docs.js'
  import {
    photoLabels,
    labelOf,
    photoGroups,
    photoSorts,
    timeGroups,
    maxSelection,
    getPhotoRoots,
    putPhotoRoots,
    getPhotos,
    getPhotoItems,
    getPhotoFacets,
    getPhotoFolders,
    getPhotoItem,
    getPhotoMetaStatus,
    markPhotos,
    previewPhotoDelete,
    deletePath,
    deleteQuestion,
    topAfter,
    refs,
    renamePhotoKeyword,
    deletePhotoKeyword,
    bulkPhotoKeywords,
    photoZip,
    photoKey,
    stateFromQuery,
    pathFor,
    activeFilters,
    clearFilters,
    keptFilters,
    withKept,
    pagesFor,
    rangeKeys,
    markKey,
    applyMark,
    folderTree,
    folderLabel,
    clampZoom,
    takenText,
    tileBadge,
    hasCompanion,
    onThisDay,
    canRotate,
  } from '../../lib/photos.js'

  let { me, onLogout, query = '' } = $props()

  const pageSize = 300
  let drawer = $state(false)
  let lang = $derived(currentLanguage())
  let rootsPage = $derived(new URLSearchParams(query || '').get('tab') === 'roots')

  // Zustand: Ansicht und Filter aus der Adresse, die übrigen Filter wie beim letzten Verlassen,
  // Sortierung aus den gemerkten Einstellungen.
  // svelte-ignore state_referenced_locally
  let s = $state(withKept(stateFromQuery(query), openSection('photos')))
  let groups = $state.raw([])
  let items = $state.raw([])
  let total = $state(0)
  let library = $state(0)
  let rootsSet = $state(true)
  let complete = $state(true)
  let loading = $state(true)
  let error = $state('')
  let facets = $state(null)
  let folders = $state([])
  let meta = $state(null)
  let zoom = $state(readZoom())
  let grid = $state(null)

  // Auswahl: Schlüssel und die Einträge dazu (auch wenn ihre Seite nicht mehr im Bild ist).
  let selected = $state.raw(new Set())
  let selItems = new Map()
  let selecting = $state(false)
  let anchor = -1
  let ctx = $state(null)
  let kwDialog = $state(false)
  // Teilen (lib/photoshare.js): Link für ein Foto oder eine Auswahl, Senden an Apps.
  let sharing = $state(null)
  const canSend = canSendFiles()
  let sending = $state(false)
  let rangeDialog = $state(null)
  let viewerIndex = $state(-1)
  let detail = $state(null)

  let loaded = new Set()
  let run = 0
  let selectedList = $derived([...selected].map((k) => selItems.get(k)).filter(Boolean))

  function readZoom() {
    try {
      return clampZoom(Number(localStorage.getItem('fnx-photo-zoom')) || 1)
    } catch {
      return 1
    }
  }

  function setZoom(z) {
    zoom = clampZoom(z)
    try {
      localStorage.setItem('fnx-photo-zoom', String(zoom))
    } catch {
      // ohne Speicher gilt der Zoom bis zum Neuladen
    }
  }

  // --- Laden ---

  // around: Stelle, die sofort da sein soll (der Betrachter bleibt beim Neuladen dort offen).
  async function load(keep = false, around = -1) {
    const n = ++run
    // Seiten der vorigen Liste zählen nicht mehr; auf sie zu warten ließe Kacheln leer.
    pending = new Map()
    reloadLater = false
    loading = true
    try {
      const res = await getPhotos(s, 0, pageSize)
      if (n !== run) return
      const page = Math.floor(Math.min(around, (res.total || 0) - 1) / pageSize)
      const more = page > 0 ? await getPhotoItems(s, page * pageSize, pageSize) : null
      if (n !== run) return
      rootsSet = res.rootsSet !== false
      complete = res.complete !== false
      total = res.total || 0
      library = res.library || 0
      const next = res.groups || []
      // Gleiche Gruppen (Neu laden nach Änderungen): die Lage im Raster bleibt.
      if (!(keep && JSON.stringify(next) === JSON.stringify(groups))) groups = next
      const list = new Array(total)
      ;(res.items || []).forEach((it, i) => (list[i] = it))
      ;(more?.items || []).forEach((it, i) => (list[page * pageSize + i] = it))
      items = list
      loaded = new Set(more ? [0, page] : [0])
      error = ''
    } catch (err) {
      if (n === run) error = errorText(err)
    } finally {
      if (n === run) loading = false
    }
    loadFacets()
    if (s.group === 'folder' || s.folderArea) loadFolders()
  }

  async function loadFacets() {
    try {
      facets = await getPhotoFacets()
      // Ein gelöschtes Stichwort (gemerkt oder in einer alten Adresse) fällt weg.
      if (s.keyword > 0 && !facets.keywords?.some((k) => k.id === s.keyword)) go({ ...s, keyword: 0 })
    } catch {
      // Die Leiste bleibt ohne Zahlen.
    }
  }

  async function loadFolders() {
    try {
      folders = (await getPhotoFolders()).folders || []
    } catch {
      folders = []
    }
  }

  let pending = new Map()
  async function ensure(first, last) {
    const r = run
    const open = pending
    const waits = []
    for (const p of pagesFor(first, Math.min(last, total - 1), pageSize, loaded)) {
      if (!open.has(p)) {
        open.set(
          p,
          getPhotoItems(s, p * pageSize, pageSize)
            .then((res) => {
              if (r !== run) return
              const list = items.slice()
              ;(res.items || []).forEach((it, i) => (list[p * pageSize + i] = it))
              items = list
              loaded.add(p)
            })
            .catch(() => {})
            .finally(() => open.delete(p)),
        )
      }
      waits.push(open.get(p))
    }
    await Promise.all(waits)
  }

  onMount(() => {
    // Erst mit der gemerkten Sortierung laden, sonst käme die Liste zweimal.
    pref.ready.then(() => {
      mounted = true
      load()
    })
    const timer = setInterval(pollMeta, 4000)
    pollMeta()
    return () => clearInterval(timer)
  })

  // Von selbst neu laden: bei offenem Betrachter erst nach dem Schließen, sonst stünde unter ihm
  // plötzlich ein anderes oder gar kein Foto.
  let reloadLater = false
  function reloadQuietly() {
    if (viewerIndex >= 0) reloadLater = true
    else load(true, grid?.topRow().index ?? -1)
  }

  let day = onThisDay()

  // Einlesen der Angaben (Datum aus EXIF usw.): Fortschritt zeigen und am Ende neu laden.
  async function pollMeta() {
    if (document.hidden || rootsPage) return
    // Über Mitternacht offen: "An diesem Tag" und seine Zahl gelten für den neuen Tag.
    if (day !== onThisDay()) {
      day = onThisDay()
      if (s.today) reloadQuietly()
      else loadFacets()
    }
    try {
      const st = await getPhotoMetaStatus()
      const was = meta
      meta = st
      if (was && (was.pending > 0 || !complete) && st.pending === 0 && !st.running) {
        complete = true
        reloadQuietly()
      }
    } catch {
      // ohne Stand kein Hinweis
    }
  }

  let mounted = false

  // Sortierung und Ansicht je Konto gemerkt (viewprefs, Schlüssel photos).
  const pref = useSectionViewPref('photos', { view: 'day', sort: 'taken', desc: true }, (p) => {
    const changed = p.sort !== s.sort || p.desc !== s.desc || (p.view !== s.group && !new URLSearchParams(query || '').get('view'))
    s.sort = p.sort
    s.desc = p.desc
    if (!new URLSearchParams(query || '').get('view')) s.group = p.view
    if (changed && mounted) load()
  })

  // Andere Adresse (Leiste, Zurück im Browser): Filter und Ansicht übernehmen; ein gezielter Link
  // (auch das Symbol "Fotos" in der Navigation) nimmt die übrigen Filter weg.
  let seen = untrack(() => arrival.current.seq)
  $effect(() => {
    const q = query
    const a = arrival.current
    untrack(() => {
      const fresh = a.kind === 'link' && a.seq !== seen
      seen = a.seq
      if (new URLSearchParams(q || '').get('tab')) return
      const next = withKept(stateFromQuery(q, { ...s, group: new URLSearchParams(q || '').get('view') ? s.group : pref.current.view }), fresh ? null : keptFilters(s))
      // "Unterordner einbeziehen" gilt für den gewählten Ordner, ein anderer beginnt wieder damit.
      if (next.folderArea !== s.folderArea || next.folder !== s.folder) next.sub = true
      if (fresh) setSearchText('')
      if (JSON.stringify(next) === JSON.stringify(s)) return
      s = next
      clearSelection()
      if (mounted) load()
    })
  })

  // Das Suchfeld oben sucht in den Fotos.
  let searchTimer
  $effect(() =>
    useSectionSearch('photos', () => t('search.in', { area: t('photos.title') }), (v) => {
      s.q = v
      clearTimeout(searchTimer)
      searchTimer = setTimeout(() => load(), 250)
    }, () => s.q),
  )

  // Ohne Ansicht in der Adresse: die merkt sich das Konto (viewprefs).
  keepSection('photos', () => ({ path: pathFor({ ...s, group: 'day' }), state: keptFilters(s) }))

  function go(next) {
    drawer = false
    navigate(pathFor(next), { keep: true })
  }

  // Dateityp auf den Kacheln, je Konto gemerkt (viewprefs, Schlüssel photos:tiles).
  let showType = $state(false)
  const tilePref = useSectionViewPref('photos:tiles', { view: 'plain', sort: 'none' }, (p) => (showType = p.view === 'type'))

  function toggleType() {
    showType = !showType
    tilePref.save({ view: showType ? 'type' : 'plain' })
  }

  function setGroup(g) {
    pref.save({ view: g })
    go({ ...s, group: g })
  }

  function pickSort(id) {
    if (id === s.sort) s.desc = !s.desc
    else {
      s.sort = id
      s.desc = id === 'taken' || id === 'rating' || id === 'size'
    }
    pref.save({ sort: s.sort, desc: s.desc })
    load()
  }

  function setFilter(patch) {
    const next = { ...s, ...patch }
    // Filter aus der Adresse (Leiste) über navigate, die übrigen direkt.
    const routed = ['fav', 'minRating', 'label', 'keyword', 'folderArea', 'folder', 'hidden', 'today']
    if (Object.keys(patch).some((k) => routed.includes(k))) {
      // Nicht vorher in s schreiben: sonst sieht der Abgleich mit der neuen Adresse keinen
      // Unterschied und lädt nicht (Fehler 2026-12-11: Filter "Nur Favoriten" wirkte nicht).
      go(next)
      return
    }
    s = next
    clearSelection()
    load()
  }

  function resetFilters() {
    // Selbst laden: Zeitraum, Kamera und Art stehen nicht in der Adresse, ein Wechsel der Adresse
    // allein lädt also nicht immer (und s ist hier schon der neue Stand).
    s = { ...clearFilters(s), q: '' }
    setSearchText('')
    clearSelection()
    load()
    go(s)
  }

  // --- Auswahl ---

  function syncSelection(keys) {
    selected = keys
    selecting = keys.size > 0
  }

  function toggle(index, only = false) {
    const it = items[index]
    if (!it) return
    const k = photoKey(it)
    const next = new Set(selected)
    if (next.has(k)) {
      if (!only) next.delete(k)
    } else if (next.size >= maxSelection) {
      error = t('photos.selectionLimit', { n: maxSelection })
    } else {
      next.add(k)
      selItems.set(k, it)
    }
    anchor = index
    syncSelection(next)
  }

  async function selectRange(a, b) {
    await ensure(Math.min(a, b), Math.max(a, b))
    const next = new Set(selected)
    const keys = rangeKeys(items, a, b, maxSelection - next.size)
    for (let i = Math.min(a, b); i <= Math.max(a, b); i++) if (items[i]) selItems.set(photoKey(items[i]), items[i])
    for (const k of keys) next.add(k)
    syncSelection(next)
  }

  function onrange(index) {
    if (anchor < 0) {
      toggle(index)
      return
    }
    selectRange(anchor, index)
  }

  async function toggleGroup(gi) {
    let start = 0
    for (let i = 0; i < gi; i++) start += groups[i][2]
    const count = groups[gi][2]
    await ensure(start, start + count - 1)
    const keys = []
    for (let i = start; i < start + count; i++) if (items[i]) keys.push(photoKey(items[i]))
    const all = keys.every((k) => selected.has(k))
    const next = new Set(selected)
    for (let i = start; i < start + count; i++) {
      const it = items[i]
      if (!it) continue
      const k = photoKey(it)
      if (all) next.delete(k)
      else if (next.size < maxSelection) {
        next.add(k)
        selItems.set(k, it)
      }
    }
    anchor = start
    syncSelection(next)
  }

  function clearSelection() {
    selItems = new Map()
    anchor = -1
    syncSelection(new Set())
  }

  async function selectAll() {
    await selectRange(0, Math.min(total, maxSelection) - 1)
  }

  // --- Markieren ---

  function patchItems(keys, change) {
    const set = new Set(keys)
    items = items.map((it) => (it && set.has(photoKey(it)) ? applyMark(it, change) : it))
    for (const k of keys) if (selItems.has(k)) selItems.set(k, applyMark(selItems.get(k), change))
    if (detail && set.has(photoKey(detail))) detail = applyMark(detail, change)
  }

  async function mark(list, change) {
    // Drehen gilt nur für Fotos, Videos einer gemischten Auswahl bleiben, wie sie sind.
    if ('rotate' in change || 'rotation' in change) list = list.filter(canRotate)
    if (!list.length) return
    try {
      await markPhotos(list, change)
      patchItems(list.map(photoKey), change)
      loadFacets()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Ausblenden bzw. wieder einblenden: der Eintrag verlässt die gerade gezeigte Liste. Im Betrachter
  // rückt das nächste Foto nach.
  async function setHidden(list, hidden) {
    if (!list.length) return
    try {
      await markPhotos(list, { hidden })
    } catch (err) {
      error = errorText(err)
      return
    }
    clearSelection()
    await reloadWithout(list)
  }

  // Neu laden, nachdem Einträge die Liste verlassen haben: das Raster bleibt, wo es war, im Betrachter
  // rückt das nächste Foto nach (beim letzten das vorige, ohne weiteres schließt er).
  async function reloadWithout(list) {
    const { index, dy } = grid?.topRow() ?? { index: 0, dy: 0 }
    const top = topAfter(items, index, new Set(list.map(photoKey)))
    await load(true, viewerIndex >= 0 ? viewerIndex : top.index)
    if (viewerIndex >= total) viewerIndex = total - 1
    await tick()
    const i = top.key ? items.findIndex((x) => x && photoKey(x) === top.key) : -1
    grid?.scrollToItem(i >= 0 ? i : Math.min(top.index, total - 1), dy)
  }

  // Löschen in den Papierkorb, mit allem, was zu den Fotos gehört (das bestimmt der Server).
  const canDelete = (list) => list.some((i) => i.canDelete)
  let deleting = false
  async function removePhotos(list) {
    if (deleting || offline.active || !canDelete(list)) return
    deleting = true
    error = ''
    try {
      const plan = await previewPhotoDelete(list)
      const kept = errorList({ result: plan }, t)
      if (!plan.photos) {
        error = t('photos.delete.failed', { list: kept })
        return
      }
      const name = list.find((i) => !plan.errors.some((e) => e.path === i.path))?.name || list[0].name
      const q = deleteQuestion(plan, name, t, kept)
      if (!(await askConfirm(q.message, { details: q.details, danger: true, okLabel: t('files.delete') }))) return
      const res = await runFileOp(deletePath, { items: refs(list) })
      const next = new Set(selected)
      for (const i of list) next.delete(photoKey(i))
      syncSelection(next)
      anchor = -1
      await reloadWithout(list)
      // Erst danach: ein gelungenes Laden räumt die Meldung weg.
      if (res?.errors?.length && !res.inCard) error = t('photos.delete.failed', { list: errorList({ result: res }, t) })
    } catch (err) {
      error = errorText(err)
    } finally {
      deleting = false
    }
  }

  const hideLabel = () => t(s.hidden ? 'photos.unhide' : 'photos.hide')

  // Drehen nur der Anzeige (privat, die Datei bleibt unverändert): rechts 90, links -90 Grad.
  const rotate = (list, step) => mark(list, { rotate: step })

  function toggleFav(index) {
    const it = items[index]
    if (it) mark([it], { favorite: !it.fav })
  }

  function favSelection() {
    const allFav = selectedList.every((i) => i.fav)
    mark(selectedList, { favorite: !allFav })
  }

  async function applyKeywords(ch) {
    kwDialog = false
    try {
      await bulkPhotoKeywords(selectedList, ch)
    } catch (err) {
      error = errorText(err)
    }
    const keep = new Set(selected)
    await load(true)
    selected = keep
    // Stichwörter der gewählten Einträge neu aus der geladenen Liste.
    for (const it of items) if (it && keep.has(photoKey(it))) selItems.set(photoKey(it), it)
  }

  async function download(list) {
    if (list.length === 1 && !hasCompanion(list[0])) {
      location.href = fileUrl(list[0].area, list[0].path, true)
      return
    }
    try {
      const res = await photoZip(list)
      location.href = res.url
    } catch (err) {
      error = errorText(err)
    }
  }

  function shareLink(list) {
    const refs = shareRefs(list)
    if (!refs.length) return
    if (refs.length === 1) sharing = { area: refs[0].area, path: refs[0].path, name: refs[0].path.split('/').pop() }
    else sharing = { items: refs, name: t('share.setTitle', { n: refs.length }) }
  }

  async function sendToApps(list) {
    const refs = shareRefs(list)
    if (refs.length > MAX_SEND) {
      error = t('photos.sendTooMany', { n: MAX_SEND })
      return
    }
    sending = true
    try {
      await sendFiles(refs, (r) => fileUrl(r.area, r.path))
    } catch {
      error = t('photos.sendFailed')
    } finally {
      sending = false
    }
  }

  // Aus dem Betrachter heraus schließt der zuerst, damit sein Eintrag im Verlauf weg ist.
  async function showInFolder(it) {
    if (viewerIndex >= 0) {
      viewerIndex = -1
      await tick()
    }
    revealInFolder(it.area, it.path)
  }

  // --- Tasten ---

  function onkey(e) {
    const el = e.target
    if (el?.tagName === 'INPUT' || el?.tagName === 'TEXTAREA' || el?.isContentEditable) return
    if (document.querySelector('[role="dialog"]:not(.viewer), [role="menu"]')) return
    const target = viewerIndex >= 0 ? (items[viewerIndex] ? [items[viewerIndex]] : []) : selectedList
    if (target.length) {
      const change = markKey(e, target.every((i) => i.fav))
      if (change) {
        e.preventDefault()
        mark(target, change)
        return
      }
    }
    if (viewerIndex >= 0) return
    if (e.key === 'Escape' && selecting) clearSelection()
    else if (e.key === 'Delete' && !e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && canDelete(selectedList)) {
      e.preventDefault()
      removePhotos(selectedList)
    }
    else if ((e.ctrlKey || e.metaKey) && e.key === 'a' && rootsSet && total) {
      e.preventDefault()
      selectAll()
    }
  }

  // --- Betrachter ---

  let viewerItems = $derived(items.map((it) => (it ? { area: it.area, path: it.path, name: it.name, size: it.size, mtime: it.mtime, canDelete: !!it.canDelete, live: it.live ? fileUrl(it.area, it.live) : '', rotation: it.rotation || 0 } : { area: 0, path: '', name: '', size: 0, mtime: 0 })))

  async function openViewer(index) {
    await ensure(index, index)
    viewerIndex = index
  }

  async function onViewerIndex(i) {
    viewerIndex = i
    ensure(Math.max(0, i - 5), i + 20)
  }

  function closeViewer() {
    const i = viewerIndex
    viewerIndex = -1
    grid?.reveal(i)
    if (reloadLater) reloadQuietly()
  }

  // Angaben des Fotos im Betrachter (Kamera, Datum) für die Leiste darunter.
  let viewerInfo = $state('')
  $effect(() => {
    const it = viewerIndex >= 0 ? items[viewerIndex] : null
    viewerInfo = ''
    if (!it) return
    const key = photoKey(it)
    getPhotoItem(it.area, it.path)
      .then((d) => {
        if (viewerIndex < 0 || !items[viewerIndex] || photoKey(items[viewerIndex]) !== key) return
        const parts = [takenText(it.taken, lang)]
        if (d.camera) parts.push(d.camera)
        if (d.lens) parts.push(d.lens)
        const tech = [d.aperture ? 'f/' + d.aperture : '', d.exposure ? d.exposure + ' s' : '', d.iso ? 'ISO ' + d.iso : '', d.focal ? d.focal + ' mm' : ''].filter(Boolean).join(' · ')
        if (tech) parts.push(tech)
        if (tileBadge(it)) parts.push(tileBadge(it))
        if (d.keywords?.length) parts.push(d.keywords.map((k) => k.name).join(', '))
        viewerInfo = parts.join(' · ')
      })
      .catch(() => {})
  })

  // Details im Betrachter (Knopf i): alle Angaben des Fotos über /photos/item.
  const viewerDetails = (f) => getPhotoItem(f.area, f.path).then((d) => photoDetails(d, d.item?.taken ? takenText(d.item.taken, lang) : ''))

  // --- Menüs ---

  function tileMenu(e, index) {
    const it = items[index]
    if (!it) return
    const k = photoKey(it)
    if (!selected.has(k)) {
      selItems = new Map([[k, it]])
      syncSelection(new Set([k]))
      anchor = index
    }
    const list = selectedList.length ? selectedList : [it]
    const one = list.length === 1
    const entries = []
    if (one) entries.push({ icon: 'eye', label: t('photos.open'), action: () => openViewer(index) })
    entries.push({ icon: list.every((i) => i.fav) ? 'heart-fill' : 'heart', label: t('photos.favorite'), action: favSelection })
    entries.push({ icon: 'tag', label: t('photos.kw.title'), action: () => (kwDialog = true) })
    if (list.some(canRotate)) {
      entries.push({ icon: 'rotate-right', label: t('photos.rotateRight') + '  R', action: () => rotate(list, 90) })
      entries.push({ icon: 'rotate-left', label: t('photos.rotateLeft') + '  ' + t('photos.rotateLeftKey'), action: () => rotate(list, -90) })
    }
    entries.push({ icon: s.hidden ? 'eye' : 'eye-slash', label: hideLabel(), action: () => setHidden(list, !s.hidden) })
    entries.push({ icon: 'download', label: t('files.download'), action: () => download(list) })
    if (one) entries.push({ icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(it) })
    if (canDelete(list)) entries.push({ divider: true }, { icon: 'trash', label: t('files.delete'), danger: true, action: () => removePhotos(list) })
    ctx = { x: e?.clientX ?? null, y: e?.clientY ?? null, title: one ? it.name : t('files.selected', { n: list.length }), items: entries }
  }

  function keywordMenu(e, k) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: k.name,
      items: [
        { icon: 'edit', label: t('photos.kw.rename'), action: () => renameKeyword(k) },
        { icon: 'trash', label: t('photos.kw.delete'), danger: true, action: () => removeKeyword(k) },
      ],
    }
  }

  async function renameKeyword(k) {
    const name = await askText(t('photos.kw.rename'), k.name)
    if (!name?.trim() || name.trim() === k.name) return
    try {
      await renamePhotoKeyword(k.id, name.trim())
      loadFacets()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeKeyword(k) {
    if (!(await askConfirm(t('photos.kw.confirmDelete', { name: k.name }), { danger: true, okLabel: t('photos.kw.delete') }))) return
    try {
      await deletePhotoKeyword(k.id)
      if (s.keyword === k.id) go({ ...s, keyword: 0 })
      else load(true)
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Leiste ---

  $effect(() => {
    setHeaderActions('photos', selected.size > 0 && !rootsPage ? selActions : null)
    return () => setHeaderActions('photos', null)
  })

  let filtersOn = $derived(activeFilters(s).length > 0)
  let tree = $derived(folderTree(folders))
  let openFolders = $state(new Set())

  function filterItems() {
    const f = facets || {}
    const out = []
    if (filtersOn || s.q) out.push({ icon: 'close', label: t('photos.filter.clear'), action: resetFilters }, { divider: true })
    out.push({ icon: 'heart', label: t('photos.filter.fav'), active: s.fav, action: () => setFilter({ fav: !s.fav }) })
    out.push({ section: t('photos.filter.date') })
    out.push({ icon: 'history', label: t('photos.discover.today'), active: s.today, action: () => setFilter({ today: !s.today }) })
    for (const [y] of (f.years || []).slice(0, 12)) {
      const on = s.from === `${y}-01-01` && s.to === `${y}-12-31`
      out.push({ icon: 'calendar', label: y, active: on, action: () => setFilter(on ? { from: '', to: '' } : { from: `${y}-01-01`, to: `${y}-12-31` }) })
    }
    out.push({ icon: 'calendar', label: t('photos.filter.range'), active: !!(s.from || s.to) && !(s.from?.endsWith('-01-01') && s.to?.endsWith('-12-31') && s.from.slice(0, 4) === s.to.slice(0, 4)), action: () => (rangeDialog = { from: s.from, to: s.to }) })
    out.push({ section: t('photos.filter.kind') })
    for (const k of ['photo', 'raw', 'video']) {
      if (!f.kinds || f.kinds[k]) out.push({ icon: k === 'video' ? 'video' : 'image', label: t('photos.kind.' + k), active: s.kind === k, action: () => setFilter({ kind: s.kind === k ? '' : k }) })
    }
    out.push({ section: t('photos.filter.rating') })
    for (const n of [1, 2, 3, 4, 5]) out.push({ icon: 'star', label: t('photos.filter.minRating', { n }), active: s.minRating === n, action: () => setFilter({ minRating: s.minRating === n ? 0 : n }) })
    out.push({ section: t('photos.label') })
    out.push({ icon: 'palette', label: t('photos.filter.anyLabel'), active: s.label === 'any', action: () => setFilter({ label: s.label === 'any' ? '' : 'any' }) })
    for (const l of photoLabels) out.push({ icon: 'drop', label: t('photos.label.' + l.id), active: s.label === l.hex, action: () => setFilter({ label: s.label === l.hex ? '' : l.hex }) })
    if (f.cameras?.length) {
      out.push({ section: t('photos.filter.camera') })
      for (const [c, n] of f.cameras.slice(0, 40)) out.push({ icon: 'camera', label: `${c} (${n})`, active: s.camera === c, action: () => setFilter({ camera: s.camera === c ? '' : c }) })
      out.push({ icon: 'camera', label: t('photos.noCamera'), active: s.camera === '-', action: () => setFilter({ camera: s.camera === '-' ? '' : '-' }) })
    }
    if (f.types?.length) {
      out.push({ section: t('photos.filter.type') })
      for (const [x, n] of f.types) out.push({ icon: 'file', label: `${x} (${n})`, active: s.type === x, action: () => setFilter({ type: s.type === x ? '' : x }) })
    }
    if (s.folderArea) out.push({ section: t('photos.view.folder') }, { icon: 'folder', label: t('photos.filter.sub'), active: s.sub, action: () => setFilter({ sub: !s.sub }) })
    return out
  }

  let title = $derived.by(() => {
    if (s.keyword > 0) return facets?.keywords?.find((k) => k.id === s.keyword)?.name || t('photos.kw.title')
    if (s.keyword === -1) return t('photos.kw.untagged')
    if (s.folderArea) {
      const f = folders.find((x) => x.area === s.folderArea && x.path === s.folder)
      return f ? folderLabel(f) : t('photos.view.folder')
    }
    if (s.hidden) return t('photos.discover.hidden')
    if (s.today) return t('photos.discover.today') + ', ' + new Intl.DateTimeFormat(lang, { day: 'numeric', month: 'long' }).format(new Date())
    if (s.fav) return t('photos.discover.fav')
    if (s.minRating) return t('photos.discover.rated')
    if (s.label) return s.label === 'any' ? t('photos.discover.labeled') : t('photos.label.' + (labelOf(s.label)?.id || ''))
    return t('photos.view.' + s.group)
  })

  function discover(patch) {
    go({ ...clearFilters(s), ...patch })
  }

  let here = $derived(activeFilters(s))

  // Wirksame Filter für die Zeile über dem Raster.
  let filterChips = $derived.by(() => {
    const out = []
    const add = (on, icon, label, patch) => on && out.push({ icon, label, clear: () => setFilter(patch) })
    if (s.q.trim()) out.push({ icon: 'search', label: t('bookmarks.searchFor', { q: s.q.trim() }), clear: () => (setSearchText(''), setFilter({ q: '' })) })
    add(s.hidden, 'eye-slash', t('photos.discover.hidden'), { hidden: false })
    add(s.today, 'history', t('photos.discover.today'), { today: false })
    add(s.fav, 'heart', t('photos.filter.fav'), { fav: false })
    const year = s.from.slice(0, 4)
    const whole = year && s.from === `${year}-01-01` && s.to === `${year}-12-31`
    add(s.from || s.to, 'calendar', whole ? year : [s.from && t('photos.filter.from') + ' ' + formatDocDate(s.from), s.to && t('photos.filter.to') + ' ' + formatDocDate(s.to)].filter(Boolean).join(' '), { from: '', to: '' })
    add(s.kind, s.kind === 'video' ? 'video' : 'image', t('photos.kind.' + s.kind), { kind: '' })
    add(s.minRating, 'star', t('photos.filter.minRating', { n: s.minRating }), { minRating: 0 })
    add(s.label, 'palette', s.label === 'any' ? t('photos.filter.anyLabel') : t('photos.label.' + (labelOf(s.label)?.id || '')), { label: '' })
    add(s.keyword, 'tag', s.keyword === -1 ? t('photos.kw.untagged') : facets?.keywords?.find((k) => k.id === s.keyword)?.name || t('photos.kw.title'), { keyword: 0 })
    add(s.camera, 'camera', s.camera === '-' ? t('photos.noCamera') : s.camera, { camera: '' })
    add(s.type, 'file', s.type, { type: '' })
    const f = folders.find((x) => x.area === s.folderArea && x.path === s.folder)
    add(s.folderArea, 'folder', f ? folderLabel(f) : s.folder.split('/').pop() || t('photos.view.folder'), { folderArea: 0, folder: '', sub: true })
    return out
  })
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer fitPhone>
  {#snippet sidebar()}
    <nav class="side">
      <div class="section">{t('photos.view')}</div>
      {#each photoGroups as g (g)}
        <button class="item" class:here={s.group === g && !rootsPage} onclick={() => setGroup(g)}>
          <Icon name={{ day: 'calendar', month: 'calendar', year: 'calendar', camera: 'camera', type: 'file', folder: 'folder' }[g]} size={18} /><span>{t('photos.view.' + g)}</span>
        </button>
        {#if g === 'folder' && s.group === 'folder' && !rootsPage}
          {#snippet node(n, depth)}
            <div class="tree-row" style:padding-left={12 + depth * 14 + 'px'}>
              {#if n.children.length}
                <button class="twist" aria-label={t('photos.expand')} onclick={() => { const o = new Set(openFolders); o.has(n.key) ? o.delete(n.key) : o.add(n.key); openFolders = o }}><Icon name={openFolders.has(n.key) ? 'chevron-down' : 'chevron-right'} size={14} /></button>
              {:else}<span class="twist"></span>{/if}
              <button class="item sub" class:here={s.folderArea === n.area && s.folder === n.path} onclick={() => discover({ folderArea: n.area, folder: n.path })}>
                <span>{n.name}</span><span class="count">{n.total}</span>
              </button>
            </div>
            {#if openFolders.has(n.key)}{#each n.children as c (c.key)}{@render node(c, depth + 1)}{/each}{/if}
          {/snippet}
          {#each tree as n (n.key)}{@render node(n, 0)}{/each}
        {/if}
      {/each}
      <div class="section">{t('photos.discover')}</div>
      <button class="item" class:here={!here.length && !rootsPage} onclick={() => discover({})}><Icon name="image" size={18} /><span>{t('photos.discover.all')}</span><span class="count">{facets?.total ?? ''}</span></button>
      <button class="item" class:here={s.today && here.length === 1} onclick={() => discover({ today: true })}><Icon name="history" size={18} /><span>{t('photos.discover.today')}</span><span class="count">{facets?.today ?? ''}</span></button>
      <button class="item" class:here={s.fav && here.length === 1} onclick={() => discover({ fav: true })}><Icon name="heart" size={18} /><span>{t('photos.discover.fav')}</span><span class="count">{facets?.favorites ?? ''}</span></button>
      <button class="item" class:here={s.minRating === 1 && here.length === 1} onclick={() => discover({ minRating: 1 })}><Icon name="star" size={18} /><span>{t('photos.discover.rated')}</span><span class="count">{facets?.rated ?? ''}</span></button>
      <button class="item" class:here={s.label === 'any' && here.length === 1} onclick={() => discover({ label: 'any' })}><Icon name="palette" size={18} /><span>{t('photos.discover.labeled')}</span><span class="count">{facets?.labeled ?? ''}</span></button>
      <button class="item" class:here={s.hidden && here.length === 1} onclick={() => discover({ hidden: true })}><Icon name="eye-slash" size={18} /><span>{t('photos.discover.hidden')}</span><span class="count">{facets?.hidden ?? ''}</span></button>
      <div class="section">{t('photos.kw.title')}</div>
      {#each facets?.keywords || [] as k (k.id)}
        <button class="item" class:here={s.keyword === k.id} oncontextmenu={(e) => keywordMenu(e, k)} onclick={() => discover({ keyword: s.keyword === k.id ? 0 : k.id })}>
          <Icon name="tag" size={18} /><span>{k.name}</span><span class="count">{k.count}</span>
        </button>
      {:else}
        <p class="dim small pad">{t('photos.kw.sidebarNone')}</p>
      {/each}
      {#if facets?.keywords?.length}
        <button class="item" class:here={s.keyword === -1} onclick={() => discover({ keyword: s.keyword === -1 ? 0 : -1 })}><Icon name="tag" size={18} /><span class="dim">{t('photos.kw.untagged')}</span><span class="count">{facets.untagged}</span></button>
      {/if}
      <div class="section">{t('photos.tools')}</div>
      <button class="item" class:here={rootsPage} onclick={() => ((drawer = false), navigate('/photos?tab=roots', { keep: true }))}><Icon name="folder" size={18} /><span>{t('photos.roots.title')}</span></button>
    </nav>
  {/snippet}

  {#if rootsPage}
    <RootsPage kind="photos" isAdmin={!!me?.isAdmin} load={getPhotoRoots} store={putPhotoRoots} title={t('photos.roots.title')} hint={t('photos.roots.hint')} none={t('photos.roots.none')} onchange={() => load()} />
  {:else}
    {#snippet tools()}
      <ToolMenu icon="filter" label={t('photos.filter')} highlight={filtersOn} items={filterItems()} />
      <SortMenu fields={photoSorts.map((id) => ({ id, label: t('photos.sort.' + id) }))} key={s.sort} desc={s.desc} onpick={pickSort} />
      <ToolMenu
        icon="grid"
        label={t('files.view')}
        items={[
          ...photoGroups.map((g) => ({ label: t('photos.view.' + g), active: s.group === g, action: () => setGroup(g) })),
          { divider: true },
          { icon: 'file', label: t('photos.showType'), active: showType, action: toggleType },
          { divider: true },
          { icon: 'zoom-in', label: t('photos.zoomIn'), action: () => setZoom(zoom * 1.25) },
          { icon: 'zoom-out', label: t('photos.zoomOut'), action: () => setZoom(zoom / 1.25) },
          { label: t('photos.zoomReset'), action: () => setZoom(1) },
        ]}
      />
      <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={() => load(true)}><Icon name="refresh" size={18} /></button>
    {/snippet}
    {#snippet info()}
      {#if rootsSet && !loading}<span class="dim count-info">{(total === 1 ? t('photos.countOne') : t('photos.count', { n: total }))}</span>{/if}
    {/snippet}
    <PageBar icon="image" {title} info={info} tools={rootsSet ? tools : null} />
    {#if rootsSet}<FilterBar items={filterChips} onclear={resetFilters} />{/if}

    {#if error}<p class="error">{error} <button class="plain" onclick={() => (error = '')} aria-label={t('files.close')}><Icon name="close" size={14} /></button></p>{/if}
    {#if rootsSet && meta && meta.pending > 0}
      <div class="progress card">
        <span>{t('photos.reading', { n: meta.read, total: meta.total })}</span>
        <span class="bar"><span style:width={(meta.total ? (meta.read / meta.total) * 100 : 0) + '%'}></span></span>
      </div>
    {/if}

    <div class="body">
      {#if !rootsSet}
        <div class="noroots card">
          <Icon name="image" size={32} />
          <h2>{t('photos.roots.emptyTitle')}</h2>
          <p class="dim">{t('photos.roots.emptyText')}</p>
          <button class="accent" onclick={() => navigate('/photos?tab=roots', { keep: true })}>{t('photos.roots.pick')}</button>
        </div>
      {:else if loading && !items.length}
        <p class="dim">{t('app.loading')}</p>
      {:else if !total}
        <div class="empty card">
          <Icon name="image" size={44} />
          <p>{s.hidden && here.length === 1 && !s.q ? t('photos.hiddenNone') : s.today && here.length === 1 && !s.q ? t('photos.todayNone') : library ? t('photos.noneFiltered') : t('photos.none')}</p>
          {#if filtersOn || s.q}<button onclick={resetFilters}>{t('photos.filter.clear')}</button>{/if}
        </div>
      {:else}
        <PhotoGrid
          bind:this={grid}
          {groups}
          {items}
          group={s.group}
          {selected}
          {selecting}
          {zoom}
          {showType}
          {lang}
          onneed={(a, b) => ensure(a, b)}
          onopen={openViewer}
          paused={viewerIndex >= 0}
          ontoggle={toggle}
          {onrange}
          ongroup={toggleGroup}
          onfav={toggleFav}
          onmenu={tileMenu}
          onzoom={setZoom}
        />
      {/if}
    </div>
  {/if}
</AppFrame>

{#snippet selActions()}
  <SelectionBar label={t('files.selected', { n: selected.size })} onclear={clearSelection}>
    {#if selectedList.length === 1}
      <button data-prio="1" title={t('photos.open')} onclick={() => { const i = items.findIndex((x) => x && photoKey(x) === photoKey(selectedList[0])); if (i >= 0) openViewer(i) }}><Icon name="eye" size={16} /><span class="lbl">{t('photos.open')}</span></button>
    {/if}
    <button data-prio="1" data-write title={t('photos.favorite')} onclick={favSelection}><Icon name={selectedList.length && selectedList.every((i) => i.fav) ? 'heart-fill' : 'heart'} size={16} /><span class="lbl">{t('photos.favorite')}</span></button>
    <span class="selmenu" data-write>
      <Menu items={[0, 1, 2, 3, 4, 5].map((n) => ({ icon: n ? 'star' : 'close', label: n ? (n === 1 ? t('photos.starsOne') : t('photos.stars', { n })) : t('photos.noStars'), action: () => mark(selectedList, { rating: n }) }))} label={t('photos.rating')}>
        {#snippet trigger()}<span class="mtrig" title={t('photos.rating') + ' (0-5)'}><Icon name="star" size={16} /><span class="lbl">{t('photos.rating')}</span></span>{/snippet}
      </Menu>
    </span>
    <span class="selmenu" data-write>
      <Menu items={[{ icon: 'close', label: t('photos.noLabel'), action: () => mark(selectedList, { label: '' }) }, ...photoLabels.map((l, i) => ({ icon: 'drop', label: t('photos.label.' + l.id) + '  Alt+' + (i + 1), action: () => mark(selectedList, { label: l.hex }) }))]} label={t('photos.label')}>
        {#snippet trigger()}<span class="mtrig" title={t('photos.label')}><Icon name="palette" size={16} /><span class="lbl">{t('photos.label')}</span></span>{/snippet}
      </Menu>
    </span>
    <button data-prio="2" data-write title={t('photos.kw.title')} onclick={() => (kwDialog = true)}><Icon name="tag" size={16} /><span class="lbl">{t('photos.kw.title')}</span></button>
    {#if selectedList.some(canRotate)}
      <button data-prio="2" data-write title={t('photos.rotateRight') + ' (R)'} onclick={() => rotate(selectedList, 90)}><Icon name="rotate-right" size={16} /><span class="lbl">{t('photos.rotate')}</span></button>
      <button data-prio="5" data-write title={t('photos.rotateLeft') + ' (' + t('photos.rotateLeftKey') + ')'} aria-label={t('photos.rotateLeft')} onclick={() => rotate(selectedList, -90)}><Icon name="rotate-left" size={16} /></button>
    {/if}
    <button data-prio="2" data-write title={hideLabel()} onclick={() => setHidden(selectedList, !s.hidden)}><Icon name={s.hidden ? 'eye' : 'eye-slash'} size={16} /><span class="lbl">{hideLabel()}</span></button>
    {#if canShareLinks()}<button data-prio="2" title={t('share.action')} onclick={() => shareLink(selectedList)}><Icon name="share" size={16} /><span class="lbl">{t('share.action')}</span></button>{/if}
    {#if canSend}<button data-prio="2" disabled={sending} title={t('photos.sendHint')} onclick={() => sendToApps(selectedList)}><Icon name="send" size={16} /><span class="lbl">{t('photos.send')}</span></button>{/if}
    <button data-prio="3" title={t('files.download')} onclick={() => download(selectedList)}><Icon name="download" size={16} /><span class="lbl">{t('files.download')}</span></button>
    {#if selectedList.length === 1}
      <button data-prio="4" title={t('files.showInFolder')} onclick={() => showInFolder(selectedList[0])}><Icon name="folder" size={16} /><span class="lbl">{t('files.showInFolder')}</span></button>
    {/if}
    {#if canDelete(selectedList)}
      <button data-prio="3" data-write class="danger-text" title={t('files.delete')} onclick={() => removePhotos(selectedList)}><Icon name="trash" size={16} /><span class="lbl">{t('files.delete')}</span></button>
    {/if}
    <span class="sep"></span>
    <button data-prio="6" title={t('select.all')} onclick={selectAll}><Icon name="check-square" size={16} /><span class="lbl">{t('select.all')}</span></button>
  </SelectionBar>
{/snippet}

{#if sharing}
  <ShareDialog area={sharing.area || 0} path={sharing.path || ''} items={sharing.items || null} name={sharing.name} onclose={() => (sharing = null)} />
{/if}

{#if kwDialog && selectedList.length}
  <KeywordDialog items={selectedList} keywords={facets?.keywords || []} onapply={applyKeywords} onclose={() => (kwDialog = false)} />
{/if}

{#if rangeDialog}
  <Dialog title={t('photos.filter.range')} onclose={() => (rangeDialog = null)}>
    <div class="range">
      <label>{t('photos.filter.from')}<input type="date" bind:value={rangeDialog.from} /></label>
      <label>{t('photos.filter.to')}<input type="date" bind:value={rangeDialog.to} /></label>
    </div>
    {#snippet actions()}
      <button onclick={() => ((rangeDialog = null), setFilter({ from: '', to: '' }))}>{t('photos.filter.noRange')}</button>
      <button class="accent" onclick={() => { const r = rangeDialog; rangeDialog = null; setFilter({ from: r.from || '', to: r.to || '' }) }}>{t('docbulk.apply')}</button>
    {/snippet}
  </Dialog>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if viewerIndex >= 0}
  {#snippet viewerFoot(file)}
    {@const it = items[viewerIndex]}
    {#if error}<p class="verror" role="alert">{error} <button class="vbtn" onclick={() => (error = '')} aria-label={t('files.close')}><Icon name="close" size={14} /></button></p>{/if}
    {#if it && file?.path === it.path}
      <div class="vfootrow">
        <MarksBar item={it} info={viewerInfo || takenText(it.taken, lang) + ' · ' + formatBytes(it.size)} onchange={(c) => mark([it], c)} />
        <span class="vshare">
          {#if canRotate(it)}
            <button class="vbtn" data-write title={t('photos.rotateLeft') + ' (' + t('photos.rotateLeftKey') + ')'} aria-label={t('photos.rotateLeft')} onclick={() => rotate([it], -90)}><Icon name="rotate-left" size={18} /></button>
            <button class="vbtn" data-write title={t('photos.rotateRight') + ' (R)'} aria-label={t('photos.rotateRight')} onclick={() => rotate([it], 90)}><Icon name="rotate-right" size={18} /></button>
          {/if}
          <button class="vbtn" data-write title={hideLabel()} aria-label={hideLabel()} onclick={() => setHidden([it], !s.hidden)}><Icon name={s.hidden ? 'eye' : 'eye-slash'} size={18} /></button>
          <button class="vbtn" title={t('files.showInFolder')} aria-label={t('files.showInFolder')} onclick={() => showInFolder(it)}><Icon name="folder" size={18} /></button>
          {#if canShareLinks()}<button class="vbtn" title={t('share.action')} aria-label={t('share.action')} onclick={() => shareLink([it])}><Icon name="share" size={18} /></button>{/if}
          {#if canSend}<button class="vbtn" disabled={sending} title={t('photos.sendHint')} aria-label={t('photos.sendHint')} onclick={() => sendToApps([it])}><Icon name="send" size={18} /></button>{/if}
        </span>
      </div>
    {/if}
  {/snippet}
  <Viewer items={viewerItems} index={viewerIndex} onclose={closeViewer} onindex={onViewerIndex} footer={viewerFoot} details={viewerDetails} canEdit ondelete={() => items[viewerIndex] && removePhotos([items[viewerIndex]])} />
{/if}

<style>
  .vfootrow {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .vfootrow > :global(:first-child) {
    flex: 1;
    min-width: 0;
  }

  .vshare {
    display: flex;
    gap: 2px;
  }

  .vbtn {
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 8px;
    background: none;
    color: #e7ecf0;
  }

  .verror {
    display: flex;
    align-items: center;
    gap: 4px;
    margin: 0 0 4px;
    color: #ffb4a8;
    font-size: 0.9rem;
  }

  .vbtn:hover {
    background: rgb(255 255 255 / 0.1);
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
    min-width: 0;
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

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .tree-row {
    display: flex;
    align-items: center;
    min-width: 0;
  }

  .tree-row .item {
    flex: 1;
    padding: 6px 10px;
  }

  .twist {
    display: inline-flex;
    flex: none;
    width: 22px;
    padding: 2px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .pad {
    margin: 4px 12px;
  }

  .small {
    font-size: 0.82rem;
  }

  .body {
    display: flex;
    flex-direction: column;
    height: var(--page-fill);
    min-height: 0;
  }

  .body > :global(.wrap) {
    flex: 1;
  }

  .count-info {
    margin-left: 8px;
    font-size: 0.85rem;
    white-space: nowrap;
  }

  .progress {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 8px;
    padding: 8px 12px;
    font-size: 0.85rem;
  }

  .progress .bar {
    flex: 1;
    height: 4px;
    border-radius: 2px;
    background: var(--surface-2);
    overflow: hidden;
  }

  .progress .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
  }

  .noroots,
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    max-width: 520px;
    margin: 40px auto;
    padding: 28px;
    text-align: center;
  }

  .empty {
    color: var(--text-dim);
  }

  .selmenu {
    display: contents;
  }

  .mtrig {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .range {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
  }

  .range label {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  @media (max-width: 900px) {
    .body {
      flex: 1 1 0;
      height: auto;
      min-height: 240px;
    }
  }
</style>
