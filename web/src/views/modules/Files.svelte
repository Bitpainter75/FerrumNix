<script>
  // Die Ablage. Aufbau angelehnt an gängige Cloud-Oberflächen: links Ordnerbaum und Filter,
  // oben "Neu" und die Suche, in der Mitte Ordner als Kacheln und Dateien als Karten mit
  // Vorschau (oder als Liste), rechts auf Wunsch die Details. Die Adresse
  // /m/files/<Bereich>/<Pfad> bzw. /m/files/kind/<Art> hält den Ort fest.
  import SortMenu from '../SortMenu.svelte'
  import { offline, isMarked, mark, unmark } from '../../lib/offlinestore.svelte.js'
  import { onMount, tick, untrack } from 'svelte'
  import { onDestroy } from 'svelte'
  import FolderTabs from '../files/FolderTabs.svelte'
  import { clearSearchField, globalSearch, setSearchText, focusSearch, takeSubmittedSearch } from '../../lib/searchstore.svelte.js'
  import { hasUnsaved, mayLeave } from '../../lib/leaveguard.js'
  import { keepSection, openSection } from '../../lib/sectionmemory.svelte.js'
  import { slotOfRoute } from '../../lib/sectionmemory.js'
  import FilterBar from '../FilterBar.svelte'
  import { setPageStatus } from '../../lib/statusbar.svelte.js'
  import { loadTabs, saveTabs, initialTabs, addTab, closeTab, activateTab, updateActive, pruneTabs, activeTab } from '../../lib/foldertabs.js'
  import AppFrame from '../AppFrame.svelte'
  import { jumpKeys, navIndex, navKeys, rangeKeys, revealItem } from '../../lib/gridnav.js'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import Dialog from '../files/Dialog.svelte'
  import Viewer from '../files/Viewer.svelte'
  import AclDialog from '../files/AclDialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import TrashPage from '../files/TrashPage.svelte'
  import ComparePage from '../files/ComparePage.svelte'
  import VersionsPage from '../files/VersionsPage.svelte'
  import { versionsRoute, mayHaveVersions } from '../../lib/versions.js'
  import { compareRoute, comparePair, dualComparePair } from '../../lib/compare.js'
  import ToolMenu from '../ToolMenu.svelte'
  import FileSidebar from '../files/FileSidebar.svelte'
  import ItemGrid from '../files/ItemGrid.svelte'
  import ItemList from '../files/ItemList.svelte'
  import Details from '../files/Details.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import Editor from '../files/Editor.svelte'
  import ShareDialog from '../files/ShareDialog.svelte'
  import { canShareLinks } from '../../lib/shares.js'
  import SharesList from '../files/SharesList.svelte'
  import DocsView from '../docs/DocsView.svelte'
  import DocDetails from '../docs/DocDetails.svelte'
  import ManagePage from '../docs/ManagePage.svelte'
  import { parseSearch, addToken, removeToken } from '../../lib/docsearch.js'
  import BookmarkIcon from '../bookmarks/BookmarkIcon.svelte'
  import { listBookmarks, hostOf, linkHref } from '../../lib/bookmarks.js'
  import { fileKind, filterKinds } from '../../lib/files.js'
  import { coarsePointer, longpress, onEmpty } from '../files/press.js'
  import { dragSelection, keepsSelection } from '../../lib/dragselect.js'
  import SelectionBar from '../SelectionBar.svelte'
  import { setHeaderActions } from '../../lib/headerbar.svelte.js'
  import HeaderSlot from '../HeaderSlot.svelte'
  import { startDrag, currentDrag, endDrag, finePointer } from '../files/dnd.js'
  import { iconFor } from '../files/icons.js'
  import { get, post } from '../../lib/api.js'
  import { formatDateTime } from '../../lib/format.js'
  import { fileDetails } from '../../lib/photoinfo.js'
  import { docData, ensureDocData } from '../../lib/docstore.svelte.js'
  import { docViewerItem, docEditKind, bulkDocs, getDocById } from '../../lib/docs.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { arrival, navigate, route } from '../../lib/router.svelte.js'
  import { loadPref, savePref } from '../../lib/theme.js'
  import { viewKeyFor, resolveViewPref, cachedPrefs, loadPrefs, rememberPref, forgetPrefs } from '../../lib/viewprefs.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { uploadFile, relativeName, filesFromDrop } from '../../lib/upload.js'
  import ConflictDialog from '../files/ConflictDialog.svelte'
  import { runFileOp, setProgressLift } from '../../lib/progress.svelte.js'
  import { startUploads, uploadedEvent } from '../../lib/uploads.svelte.js'
  import PdfEditor from '../files/PdfEditor.svelte'
  import ImageEditor from '../files/ImageEditor.svelte'
  import { isEditableImage } from '../../lib/imageedit.js'
  import PdfMergeDialog from '../files/PdfMergeDialog.svelte'
  import FilePane from '../files/FilePane.svelte'
  import RemotePane from '../files/RemotePane.svelte'
  import SourcePicker from '../files/SourcePicker.svelte'
  import * as remote from '../../lib/remotejob.svelte.js'
  import { cleanRemoteInput, remoteBase } from '../../lib/remote.js'
  import { fkeys, keyAction, cleanTargetPath, loadDualState, saveDualState, tabSwitches, marksAfterLoad, placedItems } from '../../lib/dualpane.js'
  import { menuKeys } from '../../lib/filemenu.js'
  import { isAudioName, isTagEditable, musicActionLink, audioFilesOf, folderTracks, albumOrder } from '../../lib/music.js'
  import { playList, enqueue } from '../../lib/player.svelte.js'
  import { calendarLink } from '../../lib/calendar.js'
  import { nav, ensureNav } from '../../lib/navstate.svelte.js'
  import { inboxNav } from '../../lib/appnav.js'
  import { deployPath } from '../../lib/deploy.js'
  import { pdfTools, isPdf } from '../../lib/pdf.js'
  import { officeTools, officeKindOf, officeExt, officeIcon, withExt, diagramName, newOffice, openOffice, opensInOffice } from '../../lib/office.js'
  import { archiveSupported, archiveBaseName, extractArchive, createArchive } from '../../lib/archive.js'
  import { findConflicts, resolveConflicts, uploadItem, uploadParams, moveErrors } from '../../lib/conflicts.js'
  import { askConflict } from '../../lib/conflicts.svelte.js'
  import { wikiData, refreshWikis } from '../../lib/wikistore.svelte.js'
  import { createWiki, wikiRoute } from '../../lib/wiki.js'
  import {
    parentPath,
    baseName,
    isWithin,
    crumbs,
    entryPointFor,
    routeFor,
    docsRoute,
    homeInbox,
    manageRoute,
    trashRoute,
    parseRest,
    fileUrl,
    zipUrl,
    downloadUrlFor,
    canDropInto,
    snippetParts,
    sortEntries,
    Level,
  } from '../../lib/files.js'

  let { me, onLogout, rest } = $props()

  let areas = $state([])
  let entries = $state([])
  // Ort, von dem entries stammt (während der nächste Ordner lädt noch der vorige).
  let listed = $state.raw({ area: 0, path: '' })
  let kindHits = $state([])
  let level = $state(0)
  let loading = $state(false)
  let error = $state('')
  let selected = $state(new Set())
  let anchor = null

  // Ansicht und Sortierung gelten je Ordner (lib/viewprefs.js); die bisher im Browser gemerkte
  // Wahl ist die Vorgabe für Ordner ohne eigenen Eintrag.
  const viewDefault = { view: loadPref('view', 'grid'), sort: loadPref('sortBy', 'name'), desc: loadPref('sortDesc', false) }
  let view = $state(viewDefault.view)
  let sortBy = $state(viewDefault.sort)
  let sortDesc = $state(viewDefault.desc)
  let showDetails = $state(loadPref('details', false))
  // Detailleiste der Sicht Dokumente: eigener Schalter (Vorgabe am Rechner an, auf schmalen
  // Fenstern aus, dort ist sie ein Blatt von unten) und die Auswahl, die DocsView meldet.
  const sheetQuery = '(max-width: 1100px)'
  const sheetAtStart = typeof matchMedia !== 'undefined' && matchMedia(sheetQuery).matches
  let docSheet = $state(sheetAtStart)
  let showDocDetails = $state(loadPref('docDetails', !sheetAtStart))
  let docSel = $state(null)
  // Werkzeuge der Sicht Dokumente in der Leiste (am Rechner ab 1100 px, DocsView ontools). Der
  // Besitzer steht außerhalb von $state (sonst ein Proxy, der Vergleich schlüge fehl).
  let docsTools = $state(null)
  let docsToolsOwner = null
  function setDocsTools(owner, snippet) {
    if (snippet) {
      docsToolsOwner = owner
      docsTools = snippet
    } else if (docsToolsOwner === owner) {
      docsToolsOwner = null
      docsTools = null
    }
  }
  // Als Blatt erscheint die Leiste nur mit Auswahl, sonst verdeckte sie die Liste ohne Inhalt.
  let docDetailsShown = $derived(!!loc.docs && !hits && !!docSel?.enabled && showDocDetails && (!docSheet || docSel.docs.length > 0))

  function toggleDocDetails() {
    showDocDetails = !showDocDetails
    savePref('docDetails', showDocDetails)
  }

  // Gespeicherter Stand aus der Detailleiste: die Liste ersetzt den Eintrag (DocsView).
  function docUpdated(d) {
    window.dispatchEvent(new CustomEvent('fnx-doc-updated', { detail: d }))
  }

  let query = $state('')
  let hits = $state(null)
  // Filter nach Art in der Suche (image, video, audio, document), leer heißt alle.
  let searchKind = $state('')
  const searchKindIcons = { image: 'image', video: 'video', audio: 'audio', document: 'file-text' }
  let bookmarkHits = $state([])
  let searchTimer
  // Eine wiedergeholte Suche läuft noch: bis dahin steht weder der Ordner noch "Nichts gefunden" da.
  let finding = $state(false)
  // Das Suchfeld sitzt im Rahmen (SearchField); die Ablage übernimmt bei jeder Eingabe das Wort.
  let seenInput = untrack(() => globalSearch.seq)
  $effect(() => {
    const n = globalSearch.seq
    if (n === seenInput) return
    seenInput = n
    untrack(() => {
      takeSubmittedSearch()
      takeSearchInput()
    })
  })
  // Die Treffer treten an die Stelle der offenen Seite: hat sie ungespeicherte Eingaben (Vergleich,
  // Versionen), erst fragen. Wer bleibt, bekommt das Feld wieder leer.
  let askingSearch = false
  async function takeSearchInput() {
    if (askingSearch) return
    if (hits === null && globalSearch.query.trim() && hasUnsaved()) {
      askingSearch = true
      const ok = await mayLeave()
      askingSearch = false
      if (!ok) {
        setSearchText('')
        return
      }
    }
    query = globalSearch.query
    onSearchInput()
  }

  // Suche und Art wie beim letzten Verlassen (lib/sectionmemory.js), getrennt für Dateien, Dokumente
  // und Eingang. Der zuletzt offene Ordner gehört nicht dazu.
  let slot = $derived(slotOfRoute(route.current) || 'files')
  function startFind(find, kind = '') {
    clearTimeout(searchTimer)
    if (!find.trim()) {
      if (query || hits) clearFind()
      return
    }
    query = find
    searchKind = kind
    setSearchText(find)
    hits = []
    finding = true
    // Filterwörter (tag:Name) brauchen die Listen der Sicht Dokumente.
    ensureDocData().then(search).finally(() => (finding = false))
  }
  function clearFind() {
    clearTimeout(searchTimer)
    query = ''
    searchKind = ''
    hits = null
    bookmarkHits = []
    setSearchText('')
  }
  let seenArrival = untrack(() => arrival.current.seq)
  let seenSlot = untrack(() => slot)
  untrack(() => {
    const kept = openSection(slot)
    const asked = takeSubmittedSearch()
    startFind(asked ?? kept?.find ?? '', asked === null ? kept?.findKind : '')
  })
  // Erst nach dem Abmelden des vorigen Bereichs, der das Feld dabei leert.
  onMount(() => setSearchText(query))
  $effect(() => {
    const a = arrival.current
    const here = slot
    untrack(() => {
      const moved = here !== seenSlot
      if (!moved && a.seq === seenArrival) return
      seenArrival = a.seq
      seenSlot = here
      // Innerhalb der Ablage zurück: die Suche bleibt, wie sie ist.
      if (!moved && (a.kind === 'pop' || a.kind === 'keep')) return
      const kept = openSection(here)
      startFind(kept?.find || '', kept?.findKind)
    })
  })
  keepSection(() => slot, () => ({ path: slot === 'files' ? '/' : '', state: { find: query.trim() ? query : '', findKind: searchKind } }))
  onMount(() => clearSearchField)

  // Art und Filterwörter stehen als eigene Knöpfe unter der Zeile.
  let findChips = $derived(hits !== null && query.trim() ? [{ icon: 'search', label: t('bookmarks.searchFor', { q: query.trim() }), clear: clearFind }] : [])

  let dragging = $state(false)
  let viewer = $state(null)
  let editor = $state(null)
  let pendingOpen = null
  let pendingSelect = null // Datei, die nach dem Laden ausgewählt wird (Im Ordner zeigen)
  let pendingEdit = false
  let dialog = $state(null)
  let ctx = $state(null)
  let drawer = $state(false)
  let treeVersion = $state(0)
  let fileInput = $state()
  let folderInput = $state()

  let loc = $derived(parseRest(rest))
  let area = $derived(areas.find((a) => a.id === loc.area))
  let dir = $derived(loc.path)
  let entry = $derived(entryPointFor(area, dir))

  // Eintrag "Eingang" der Navigation: weiter zum persönlichen Eingang, sobald die Eingänge da sind.
  $effect(() => {
    const target = loc.myInbox && docData.loaded ? homeInbox(docData.inboxes) : null
    if (target) untrack(() => navigate(docsRoute(target.id), { replace: true }))
  })
  // Wer ihn nutzt, wechselt zwischen mehreren Eingängen gleich am Titel (auf dem Handy liegt die
  // Leiste mit den Eingängen in der Schublade).
  let inboxItems = $derived(
    nav.layout.inbox || nav.layout.bottom.includes(inboxNav)
      ? docData.inboxes.map((i) => ({ icon: i.shared ? 'users' : 'folder-up', label: i.name + (i.count ? ` (${i.count})` : ''), active: i.id === loc.inbox, action: () => navigate(docsRoute(i.id)) }))
      : [],
  )
  let inFolder = $derived(!loc.kind && !loc.shares && !loc.docs && !loc.trash && !loc.compare && !loc.versions)
  // Seiten der Ablage ohne Ordner: Papierkorb (eines Bereichs, ohne Angabe der eigene) und
  // Bereiche (nur Administratoren). Ihre Werkzeuge stehen in der Leiste, der Inhalt in
  // TrashPage bzw. AreaAdminPanel.
  let pageOnly = $derived(!!(loc.shares || loc.trash || loc.compare || loc.versions))
  // Papierkorb: ein gewählter Bereich, sonst (null) alle Bereiche zusammen.
  let trashArea = $derived(loc.trash && loc.trashArea ? (areas.find((a) => a.id === loc.trashArea) ?? null) : null)
  let trashPage = $state()
  let trashCount = $state(0)
  let canWrite = $derived(inFolder && level >= Level.write)
  let canManage = $derived(inFolder && level >= Level.manage)

  function areaLabel(a) {
    if (!a) return ''
    if (a.own) return t('files.myFiles')
    if (a.kind === 'personal') return t('files.sharedBy', { name: a.ownerName })
    return a.name
  }

  // Einheitliche Einträge für Raster, Liste, Details und Betrachter.
  let items = $derived(
    loc.kind
      ? kindHits.map((h) => ({
          key: h.areaId + ':' + h.path,
          name: h.name,
          isDir: false,
          size: h.size,
          mtime: h.mtime,
          area: h.areaId,
          path: h.path,
          place: [areaLabel(areas.find((a) => a.id === h.areaId)) || h.areaName, parentPath(h.path)].filter(Boolean).join(' / '),
        }))
      : placedItems(sortEntries(entries, sortBy, sortDesc), listed),
  )
  let fileItems = $derived(items.filter((i) => !i.isDir))
  let selectedItems = $derived(items.filter((i) => selected.has(i.key)))
  let detailItem = $derived(selectedItems.length === 1 ? selectedItems[0] : null)

  async function loadAreas() {
    areas = await get('/m/files/areas').catch((err) => {
      error = errorText(err)
      return []
    })
  }

  onMount(loadAreas)

  // PDF-Werkzeuge gibt es nur, wenn der Server qpdf hat.
  let pdfOk = $state(false)
  onMount(() => pdfTools().then((r) => (pdfOk = !!r.available)))
  // Office-Editor (eigene Seite /office/edit): welche Arten der Server bearbeiten kann.
  let officeOk = $state({ sheet: false, doc: false })
  onMount(() => officeTools().then((r) => (officeOk = r)))
  const canOffice = (name) => !!officeOk[officeKindOf(name)]
  // opensOffice: Doppelklick öffnet gleich den Editor; Diagramme als Bild zeigt erst der
  // Betrachter (mit Knopf zum Bearbeiten).
  const opensOffice = (name) => canOffice(name) && opensInOffice(officeKindOf(name))

  // --- Zwei Fenster (Norton Commander) ---

  // Zustand je Browser: an oder aus, Ort beider Hälften, aktive Hälfte, Detailleiste. Auf schmalen
  // Bildschirmen (Handy) gibt es die Ansicht nicht; der gemerkte Zustand gilt dort nicht.
  let dual = $state(loadDualState())
  let narrow = $state(typeof matchMedia !== 'undefined' && matchMedia('(max-width: 900px)').matches)
  let paneRefs = $state([null, null])
  let paneTokens = $state([0, 0])
  let paneCursors = $state([null, null])
  let paneWants = $state.raw([null, null]) // Datei, die eine Hälfte auswählen soll {area, path, name}

  // Der Office-Editor (Ebene über der App) hat gespeichert: Ansicht neu laden (neue Datei bei
  // alten Formaten, Größe und Zeit).
  onMount(() => {
    const onchanged = () => (dualShown ? refreshPanes() : load())
    window.addEventListener('fnx-files-changed', onchanged)
    return () => window.removeEventListener('fnx-files-changed', onchanged)
  })

  onMount(() => {
    if (typeof matchMedia === 'undefined') return
    const mq = matchMedia('(max-width: 900px)')
    const on = () => (narrow = mq.matches)
    mq.addEventListener('change', on)
    const sq = matchMedia(sheetQuery)
    const onSheet = () => (docSheet = sq.matches)
    sq.addEventListener('change', onSheet)
    return () => {
      mq.removeEventListener('change', on)
      sq.removeEventListener('change', onSheet)
    }
  })

  let dualShown = $derived(dual.on && !narrow && inFolder && hits === null && areas.length > 0)

  function setDual(patch) {
    dual = { ...dual, ...patch }
    saveDualState(dual)
  }

  // --- Reiter für offene Ordner (nur Gestaltung "Werkbank") ---

  // Zustand je Browser (lib/foldertabs.js). Nur in Ordneransichten der einfachen Ansicht, nicht
  // in Suche, Dokumenten, Freigaben, der Zwei-Fenster-Ansicht und auf schmalen Bildschirmen.
  let folderTabs = $state(loadTabs())
  // Die Statusanzeige (Shell) sitzt hier über der Tastenleiste.
  $effect(() => {
    setProgressLift(dualShown)
    return () => setProgressLift(false)
  })
  let tabsShown = $derived(inFolder && hits === null && !dualShown && !narrow && !!area)

  function setTabs(s) {
    folderTabs = s
    saveTabs(s)
  }

  // Der aktive Reiter folgt der Navigation; Reiter verschwundener Bereiche fallen weg.
  $effect(() => {
    if (!tabsShown) return
    const here = { area: loc.area, path: dir }
    const ids = areas.map((a) => a.id)
    untrack(() => {
      const s = updateActive(pruneTabs(folderTabs, ids) ?? initialTabs(here), here)
      if (s !== folderTabs) setTabs(s)
    })
  })

  function tabTitle(tab) {
    return tab.path ? baseName(tab.path) : areaLabel(areas.find((a) => a.id === tab.area)) || '?'
  }

  function tabHint(tab) {
    return [areaLabel(areas.find((a) => a.id === tab.area)), tab.path].filter(Boolean).join(' / ')
  }

  function tabActivate(id) {
    const s = activateTab(folderTabs, id)
    if (s === folderTabs) return
    setTabs(s)
    const tab = activeTab(s)
    go(tab.area, tab.path)
  }

  function tabClose(id) {
    const wasActive = folderTabs.active === id
    const s = closeTab(folderTabs, id)
    if (s === folderTabs) return
    setTabs(s)
    if (wasActive) {
      const tab = activeTab(s)
      go(tab.area, tab.path)
    }
  }

  // Mittelklick auf einen Ordner: neuer Reiter im Hintergrund.
  function tabAux(e, it) {
    if (!it.isDir) return
    e.preventDefault()
    openInTab(it, false)
  }

  function tabAdd() {
    setTabs(addTab(folderTabs, { area: loc.area, path: dir }))
  }

  // Einen Ordner in einem neuen Reiter öffnen: im Hintergrund (Mittelklick, Strg+Klick) oder
  // gleich dorthin (Kontextmenü). Bei voller Leiste geschieht nichts.
  function openInTab(it, activate) {
    const s = addTab(folderTabs, { area: it.area, path: it.path }, activate)
    if (s === folderTabs) return
    setTabs(s)
    if (activate) go(it.area, it.path)
  }

  // --- Statusleiste (zeigt nur der Rahmen der Werkbank, gesetzt wird sie immer) ---

  $effect(() => {
    if (hits !== null) setPageStatus([{ text: t('files.status.hits', { n: hits.length + bookmarkHits.length }) }])
    else if (inFolder && area) {
      const list = [{ text: items.length === 1 ? t('files.status.itemOne') : t('files.status.items', { n: items.length }) }]
      if (selected.size) list.push({ text: t('files.status.selected', { n: selected.size }), tone: 'accent' })
      setPageStatus(list)
    } else setPageStatus([])
  })

  onDestroy(() => setPageStatus([]))

  // validLoc: ein gemerkter Ort zählt nur, wenn es den Bereich (noch) gibt.
  function validLoc(l) {
    if (l && areas.some((a) => a.id === l.area)) return l
    return { area: loc.area, path: dir }
  }

  // Einschalten: die linke Hälfte zeigt den aktuellen Ordner, die rechte ihren gemerkten Ort.
  function toggleDual() {
    if (dual.on) {
      setDual({ on: false })
      return
    }
    setDual({ on: true, active: 0, panes: [{ area: loc.area, path: dir }, validLoc(dual.panes[1])] })
  }

  function locatePane(i, areaId, path) {
    const panes = [...dual.panes]
    panes[i] = { area: areaId, path }
    setDual({ panes, active: i })
    drawer = false
  }

  function refreshPanes() {
    paneTokens = [paneTokens[0] + 1, paneTokens[1] + 1]
    treeVersion++
  }

  let activeLoc = $derived(dualShown ? validLoc(dual.panes[dual.active]) : null)

  // --- Verbindung in der rechten Hälfte (nur Administratoren, lib/remotejob.svelte.js) ---

  // Die rechte Hälfte zeigt statt der Ablage einen Ordner auf einem SFTP-Server.
  let remoteShown = $derived(dualShown && !!me?.isAdmin && !!dual.remote)
  let remoteActive = $derived(remoteShown && dual.active === 1)
  let dualDetail = $derived(dualShown && !remoteActive ? paneCursors[dual.active] : null)

  // setRemote wechselt die Quelle der rechten Hälfte: eine Verbindung ("c12", "t3") oder null.
  function setRemote(ref) {
    setDual({ remote: ref ? { ref, path: '' } : null, active: 1 })
  }

  function locateRemote(ref, path) {
    setDual({ remote: { ref, path }, active: 1 })
  }

  // Nach einer Übertragung: beide Hälften neu laden (Fehler nennt die Statusanzeige).
  function remoteDone() {
    refreshPanes()
  }

  async function remoteCall(fn) {
    try {
      return await fn()
    } catch (err) {
      error = remote.remoteErrorText(err, t)
      return null
    }
  }

  // F5 und F6 zwischen Ablage und Server, mit Rückfrage zum Ziel wie in der Ablage.
  async function remoteTransfer(copy) {
    const src = activePane()
    const list = src?.getTargets() ?? []
    if (!list.length) return
    // Die Verbindung kommt aus der gezeigten Liste, nicht aus der Auswahl: die kann während der
    // Rückfrage oder solange ein anderer Server noch antwortet schon eine andere sein.
    const { ref, path: remoteDir } = paneRefs[1]?.place() ?? {}
    if (!ref) return
    if (remoteActive) {
      const to = validLoc(dual.panes[0])
      if (!paneRefs[0]?.canWrite()) {
        error = t('files.dual.noWrite')
        return
      }
      const label = areaLabel(areas.find((a) => a.id === to.area))
      const text = await askText(t(copy ? 'files.dual.copyTo' : 'files.dual.moveTo', { n: list.length, area: label }), '/' + to.path)
      if (text === null || text === undefined) return
      const target = cleanTargetPath(text)
      if (target === null) {
        error = t('files.dual.badPath')
        return
      }
      if (await remoteCall(() => remote.download(ref, list, to.area, target, !copy, remoteDone))) src.clearMarks()
      return
    }
    if (!copy && !src.canWrite()) {
      error = t('files.dual.noWrite')
      return
    }
    const from = validLoc(dual.panes[0])
    const here = remoteDir || '/'
    const text = await askText(t(copy ? 'remote.copyTo' : 'remote.moveTo', { n: list.length }), here)
    if (text === null || text === undefined) return
    const target = cleanRemoteInput(text)
    if (target === null) {
      error = t('files.dual.badPath')
      return
    }
    if (await remoteCall(() => remote.upload(ref, from.area, list, target, !copy, remoteDone))) src.clearMarks()
  }

  // Ziehen: auf die Verbindung (hochladen oder innerhalb des Servers verschieben) und von ihr in
  // die Ablage (herunterladen). Zwischen Ablage und Server wird beim Ziehen immer kopiert.
  async function remoteDropOnRemote(drag, toPath) {
    const ref = paneRefs[1]?.place()?.ref
    if (!ref) return
    if (drag.remote) {
      const msg = await remoteCall(() => remote.moveWithin(drag.remote, drag.paths, toPath))
      if (msg) error = msg
      refreshPanes()
      return
    }
    const items = drag.items || drag.paths.map((p) => ({ name: remoteBase(p), path: p, isDir: false, size: 0, mtime: 0 }))
    await remoteCall(() => remote.upload(ref, drag.area, items, toPath, false, remoteDone))
  }

  function remoteMenu(it) {
    const pane = paneRefs[1]
    const list = pane?.getTargets() ?? [it]
    const multi = list.length > 1 && list.some((x) => x.key === it.key)
    const out = []
    if (it.isDir && !multi) out.push({ icon: 'folder', label: t('files.open'), action: () => locateRemote(it.remote, it.path) })
    out.push({ icon: 'copy', label: t('files.dual.copyOther'), action: () => remoteTransfer(true) })
    out.push({ icon: 'move', label: t('files.dual.moveOther'), action: () => remoteTransfer(false) })
    if (!multi) out.push({ icon: 'edit', label: t('files.rename'), action: () => dualRename() })
    out.push({ icon: 'folder-plus', label: t('files.newFolder'), action: () => dualMkdir() })
    out.push({ divider: true })
    out.push({ icon: 'trash', label: t('files.delete'), danger: true, action: () => dualDelete() })
    return out
  }

  function activePane() {
    return paneRefs[dual.active]
  }

  // Ort, auf den eine Aktion wirkt: der Ordner der einfachen Ansicht oder einer Hälfte, mit dessen
  // Rechten und dem, was danach neu geladen wird. So nutzen beide Ansichten dieselben Aktionen und
  // dasselbe Kontextmenü.
  function simplePlace() {
    return { area: loc.area, dir, canWrite, canManage, after: refresh, side: null }
  }

  function panePlace(side) {
    const l = validLoc(dual.panes[side])
    const pane = paneRefs[side]
    return { area: l.area, dir: l.path, canWrite: !!pane?.canWrite(), canManage: !!pane?.canManage(), after: refreshPanes, side }
  }

  // Wo "Neu" und Hochladen hinwirken: in der Zwei-Fenster-Ansicht die aktive Hälfte.
  function currentPlace() {
    return dualShown ? panePlace(dual.active) : simplePlace()
  }

  // Kopieren (F5) und Verschieben (F6) in die andere Hälfte, mit Rückfrage wie im Commander: das
  // Ziel ist der Ordner der anderen Hälfte und lässt sich ändern; belegte Namen klärt der
  // Konfliktdialog in transfer.
  async function dualTransfer(copy) {
    if (remoteShown) return remoteTransfer(copy)
    const src = activePane()
    const list = src?.getTargets() ?? []
    if (!list.length) return
    if (!copy && !src.canWrite()) {
      error = t('files.dual.noWrite')
      return
    }
    const from = validLoc(dual.panes[dual.active])
    const to = validLoc(dual.panes[1 - dual.active])
    const label = areaLabel(areas.find((a) => a.id === to.area))
    const text = await askText(t(copy ? 'files.dual.copyTo' : 'files.dual.moveTo', { n: list.length, area: label }), '/' + to.path)
    if (text === null || text === undefined) return
    const target = cleanTargetPath(text)
    if (target === null) {
      error = t('files.dual.badPath')
      return
    }
    await transfer(from.area, list.map((i) => i.path), to.area, target, copy, refreshPanes)
    src.clearMarks()
  }

  async function dualRename() {
    const src = activePane()
    if (remoteActive) {
      const it = src?.getCursorItem()
      if (it && (await remoteCall(() => remote.rename(it.remote, it)))) refreshPanes()
      return
    }
    const it = src?.getCursorItem()
    if (!it || !src.canWrite()) return
    const name = await askText(t('files.rename'), it.name)
    if (!name?.trim() || name === it.name) return
    try {
      await post('/m/files/rename', { area: it.area, path: it.path, name: name.trim() })
    } catch (err) {
      error = errorText(err)
    }
    refreshPanes()
  }

  async function dualMkdir() {
    const src = activePane()
    if (remoteActive) {
      const { ref, path } = src?.place() ?? {}
      if (ref && (await remoteCall(() => remote.mkdir(ref, path)))) refreshPanes()
      return
    }
    if (!src?.canWrite()) return
    const here = validLoc(dual.panes[dual.active])
    const name = await askText(t('files.newFolder'), '')
    if (!name?.trim()) return
    try {
      await post('/m/files/mkdir', { area: here.area, path: here.path, name: name.trim() })
    } catch (err) {
      error = errorText(err)
    }
    refreshPanes()
  }

  async function dualDelete() {
    const src = activePane()
    const list = src?.getTargets() ?? []
    if (remoteActive) {
      if (!list.length) return
      const msg = await remoteCall(() => remote.remove(list[0].remote, list, src.place().name))
      if (msg) error = msg
      if (msg !== null) src.clearMarks()
      refreshPanes()
      return
    }
    if (!list.length || !src.canWrite()) return
    await remove(list, panePlace(dual.active))
  }

  function dualOpenFile(it, files) {
    // Tabellen (und weitere Office-Arten) öffnen gleich im Editor statt im Betrachter, der für
    // sie keine Vorschau hat; ohne Schreibrecht zeigt der Editor die Datei nur zum Lesen.
    if (opensOffice(it.name)) {
      openOffice(it.area, it.path)
      return
    }
    if (isAudioName(it.name)) {
      playAudioFrom(it, files)
      return
    }
    const i = files.findIndex((f) => f.key === it.key)
    viewer = { items: files, index: Math.max(0, i) }
  }

  function dualView() {
    const src = activePane()
    const it = src?.getCursorItem()
    if (!it) return
    if (remoteActive) {
      if (it.isDir) src.openCursor()
      return
    }
    if (it.isDir) src.openCursor()
    else dualOpenFile(it, src.getFileItems())
  }

  function dualEdit() {
    const src = activePane()
    const it = src?.getCursorItem()
    if (!it) return
    if (remoteActive) return dualView()
    if (editable(it) && src.canWrite()) editor = { area: it.area, path: it.path }
    else dualView()
  }

  function dualDrop(drag, toArea, toPath, copy) {
    if (drag.remote) {
      remoteCall(() => remote.download(drag.remote, drag.items, toArea, toPath, false, remoteDone))
      return
    }
    if (!canDropInto(drag, toArea, toPath)) return
    transfer(drag.area, drag.paths, toArea, toPath, copy, refreshPanes)
  }

  function dualContext(e, it, side) {
    setDual({ active: side })
    ctx = { x: e.clientX ?? null, y: e.clientY ?? null, item: it, dual: side, remote: side === 1 && remoteShown }
  }

  // Kontextmenü einer Hälfte: dasselbe wie in der einfachen Ansicht (menuItems), mit Ort, Rechten
  // und Markierungen dieser Hälfte; dazu Kopieren und Verschieben in die andere Hälfte.
  function dualMenu(it, side) {
    const pane = paneRefs[side]
    const list = pane?.getTargets() ?? [it]
    const multi = list.length > 1 && list.some((x) => x.key === it.key)
    return menuItems(it, multi ? list : [it], multi, panePlace(side), {
      open: () => (it.isDir ? locatePane(side, it.area, it.path) : dualOpenFile(it, pane.getFileItems())),
      details: () => setDual({ details: true }),
      dual: true,
      compare: remoteShown ? null : dualPair(side, it),
    })
  }

  // Vergleichen: zwei Einträge derselben Art, auch aus verschiedenen Bereichen (lib/compare.js).
  function openCompare(pair) {
    const [a, b] = pair
    navigate(compareRoute({ area: a.area, path: a.path }, { area: b.area, path: b.path }))
  }

  // In der Zwei-Fenster-Ansicht: zwei Einträge einer Hälfte oder je einer aus beiden (der Eintrag
  // unter dem Kontextmenü zählt für seine Hälfte, wenn dort nichts markiert ist).
  function dualPair(side, it = null) {
    const lists = [0, 1].map((s) => {
      const l = paneRefs[s]?.getTargets() ?? []
      if (s === side && it && !l.some((x) => x.key === it.key)) return [it]
      return l
    })
    return dualComparePair(lists, side)
  }

  function dualCompare() {
    if (remoteShown) {
      error = t('compare.noRemote')
      return
    }
    const pair = dualPair(dual.active)
    if (pair) openCompare(pair)
    else error = t('compare.pick')
  }

  function runDual(action, shift = false) {
    const pane = activePane()
    switch (action) {
      case 'switch':
        setDual({ active: 1 - dual.active })
        break
      // Pfeile nach der Lage auf dem Bildschirm: im Raster Hoch und Runter zur Kachel darüber bzw.
      // darunter, Links und Rechts zur vorigen bzw. nächsten; in der Liste wie Hoch und Runter.
      case 'down':
        pane?.moveKey('ArrowDown', shift)
        break
      case 'up':
        pane?.moveKey('ArrowUp', shift)
        break
      case 'left':
        pane?.moveKey('ArrowLeft', shift)
        break
      case 'right':
        pane?.moveKey('ArrowRight', shift)
        break
      // Bild auf und ab um so viele Zeilen bzw. Reihen, wie in der Hälfte zu sehen sind.
      case 'pagedown':
        pane?.moveKey('PageDown', shift)
        break
      case 'pageup':
        pane?.moveKey('PageUp', shift)
        break
      case 'first':
        pane?.move(-Infinity, shift)
        break
      case 'last':
        pane?.move(Infinity, shift)
        break
      case 'open':
        pane?.openCursor()
        break
      case 'parent':
        pane?.goParent()
        break
      case 'mark':
        pane?.markCursor()
        break
      case 'rename':
        dualRename()
        break
      case 'view':
        dualView()
        break
      case 'edit':
        dualEdit()
        break
      case 'copy':
        dualTransfer(true)
        break
      case 'move':
        dualTransfer(false)
        break
      case 'mkdir':
        dualMkdir()
        break
      case 'delete':
        dualDelete()
        break
    }
  }

  // Tastatur der Zwei-Fenster-Ansicht. Nicht, wenn ein Feld, ein Dialog (auch Rückfragen und der
  // Konfliktdialog) oder ein Menü den Fokus hat. F-Tasten des Browsers (F5 neu laden, F3 suchen)
  // werden hier abgefangen.
  function dualKey(e) {
    const el = e.target
    const tag = el?.tagName
    if (dialog || viewer || editor || ctx || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el?.isContentEditable) return
    if (typeof document !== 'undefined' && document.querySelector('[role="dialog"]')) return
    if (e.key === 'Escape') {
      activePane()?.clearMarks()
      return
    }
    if (e.key === '/') {
      e.preventDefault()
      focusSearch()
      return
    }
    const action = keyAction(e)
    if (!action) return
    // Tab wechselt die Hälfte nur aus einer Hälfte heraus; auf Knöpfen gilt Tab wie üblich.
    if (action === 'switch' && !tabSwitches(document.activeElement)) return
    e.preventDefault()
    runDual(action, e.shiftKey)
  }

  // Nach Bearbeiten, Teilen oder Zusammenführen: Liste neu laden und die erste neue Datei wählen.
  // keep: der Editor bleibt offen (Auswahl, Teile oder Bilder daneben gespeichert).
  function pdfDone(paths, keep = false) {
    const wasDoc = !!dialog?.item?.docId
    if (!keep) dialog = null
    if (wasDoc) window.dispatchEvent(new Event('fnx-docs-changed'))
    refresh()
    if (dualShown) refreshPanes()
    if (paths?.length === 1) selected = new Set([baseName(paths[0])])
  }

  // Ort aus der Adresse: Schnellfilter laden, Ordner laden oder zum eigenen Bereich springen.
  $effect(() => {
    const l = loc
    if (areas.length === 0) return
    if (l.shares || l.docs || l.trash || l.compare || l.versions) {
      loading = false
      return
    }
    if (l.kind) {
      untrack(() => loadKind(l.kind))
      return
    }
    if (!l.area || !areas.some((a) => a.id === l.area)) {
      const own = areas.find((a) => a.own) ?? areas[0]
      navigate(routeFor(own.id, own.entryPoints[0]), { replace: true })
      return
    }
    untrack(() => {
      if (l.select) {
        selectFromAddress(l)
        return
      }
      if (l.open) pendingOpen = l.open
      load()
    })
  })

  // Im Ordner zeigen (lib/reveal.js): die Datei vormerken und die Abfrage gleich aus der Adresse
  // nehmen, damit Neuladen und Zurück sie nicht noch einmal auswählen; der Wechsel der Adresse lädt
  // dann den Ordner. In der Zwei-Fenster-Ansicht zeigt ihn die aktive Hälfte (nie der Server).
  function selectFromAddress(l) {
    viewer = null
    hits = null
    query = ''
    setSearchText('')
    drawer = false
    selected = new Set()
    if (dual.on && !narrow) {
      const side = dual.active === 1 && me?.isAdmin && dual.remote ? 0 : dual.active
      paneWants = paneWants.map((w, i) => (i === side ? { area: l.area, path: l.path, name: l.select } : w))
      locatePane(side, l.area, l.path)
      paneTokens[side]++
    } else pendingSelect = l.select
    navigate(routeFor(l.area, l.path), { replace: true })
  }

  // revealEntry wählt einen Eintrag des offenen Ordners aus und rollt ihn in die Mitte. Erst muss die
  // Ansicht des Ordners feststehen (Raster oder Liste, Sortierung), sonst stimmt die Lage nicht.
  async function revealEntry(name) {
    const k = viewKey
    const id = viewKeyId
    if (!cachedPrefs(k.area)) {
      await loadPrefs(k.area)
      if (viewKeyId !== id) return
      applyViewPref(k)
    }
    if (!entries.some((e) => e.name === name)) return
    selected = new Set([name])
    anchor = name
    navKey = name
    await tick()
    const el = document.querySelector(`[data-nav-key="${CSS.escape(name)}"]`)
    el?.focus({ preventScroll: true })
    el?.scrollIntoView({ block: 'center' })
  }

  async function load() {
    const wanted = pendingSelect
    pendingSelect = null
    const a = loc.area
    const p = loc.path
    // Inzwischen woanders: die Antwort gehört nicht mehr hierher.
    const gone = () => a !== loc.area || p !== loc.path
    // Anderer Bereich: nichts vom vorigen stehen lassen.
    if (listed.area !== a) {
      listed = { area: a, path: p }
      entries = []
      level = 0
      selected = new Set()
    }
    loading = true
    try {
      const q = new URLSearchParams({ area: String(a), path: p })
      const res = await get(`/m/files/list?${q}`)
      if (gone()) return
      const same = listed.path === p
      listed = { area: a, path: p }
      entries = res.entries
      level = res.level
      error = ''
      selected = marksAfterLoad(selected, new Set(res.entries.map((e) => e.name)), same)
      if (pendingOpen) {
        const name = pendingOpen
        const edit = pendingEdit
        pendingOpen = null
        pendingEdit = false
        const i = fileItems.findIndex((f) => f.name === name)
        if (i >= 0 && edit) editor = { area: fileItems[i].area, path: fileItems[i].path }
        else if (i >= 0 && opensOffice(name)) openOffice(fileItems[i].area, fileItems[i].path)
        else if (i >= 0) viewer = { items: fileItems, index: i }
      }
    } catch (err) {
      if (gone()) return
      listed = { area: a, path: p }
      entries = []
      level = 0
      error = errorText(err)
    } finally {
      if (!gone()) loading = false
    }
    if (wanted) await revealEntry(wanted)
  }

  async function loadKind(kind) {
    loading = true
    selected = new Set()
    try {
      kindHits = await get(`/m/files/bykind?kind=${kind}&limit=300`)
      error = ''
    } catch (err) {
      kindHits = []
      error = errorText(err)
    } finally {
      loading = false
    }
  }

  function refresh() {
    treeVersion++
    if (loc.kind) loadKind(loc.kind)
    else if (inFolder) load()
  }

  function go(areaId, path) {
    viewer = null
    hits = null
    query = ''
    setSearchText('')
    drawer = false
    selected = new Set()
    navigate(routeFor(areaId, path))
  }

  // Eine Seite (Markdown) öffnen, die irgendwo in der Ablage liegt: in ihren Ordner wechseln
  // und sie dort im Betrachter oder Editor zeigen.
  function openPath(areaId, path, edit = false) {
    editor = null
    viewer = null
    const parent = parentPath(path)
    pendingOpen = baseName(path)
    pendingEdit = edit
    if (areaId === loc.area && parent === dir) load()
    else go(areaId, parent)
  }

  function editable(it) {
    const k = fileKind(it.name)
    return !it.isDir && (k === 'markdown' || k === 'text')
  }

  // Ein Dokument aus der Ansicht Dokumente im Betrachter zeigen; blättern geht durch die Liste.
  // Dokumente mit Nummer kommen über die Wege der Sicht Dokumente (docViewerItem), weil ein Recht
  // nur an einer Kategorie kein Recht am Ordner gibt.
  // openDocById zeigt ein Dokument über seine Nummer im Betrachter (Meine Freigaben).
  async function openDocById(id) {
    try {
      const d = await getDocById(id)
      openDoc(d, [d])
    } catch (err) {
      error = errorText(err)
    }
  }

  // editDocFile öffnet PDF- bzw. Bildeditor für die Datei eines Dokuments; gespeichert wird über
  // das Recht am Dokument (asDoc), nicht über das Ordnerrecht.
  function editDocFile(d) {
    const kind = docEditKind(d, pdfOk)
    if (kind) dialog = { kind, item: docViewerItem(d) }
  }

  function openDoc(doc, list) {
    const viewItems = list.map(docViewerItem)
    const i = viewItems.findIndex((x) => x.area === doc.areaId && x.path === doc.path)
    viewer = { items: viewItems, index: Math.max(0, i) }
  }

  // Schlüssel der Ansicht für die aktuelle Seite: Ordner, Schnellfilter, Suche, Freigaben.
  let viewKey = $derived(viewKeyFor(loc, hits !== null))
  let viewKeyId = $derived(viewKey.area + '|' + viewKey.path)

  function applyViewPref(k) {
    const p = resolveViewPref(cachedPrefs(k.area), k.area, k.path, viewDefault)
    view = p.view
    sortBy = p.sort
    sortDesc = p.desc
  }

  // Beim Wechsel der Seite die gültige Ansicht setzen; die Einträge eines Bereichs werden einmal
  // geladen und danach aus dem Speicher aufgelöst.
  $effect(() => {
    const id = viewKeyId
    const k = untrack(() => viewKey)
    untrack(() => {
      if (cachedPrefs(k.area)) applyViewPref(k)
      else {
        applyViewPref(k)
        loadPrefs(k.area).then(() => {
          if (viewKeyId === id) applyViewPref(k)
        })
      }
    })
  })

  function storeViewPref() {
    rememberPref(viewKey.area, viewKey.path, { view, sort: sortBy, desc: sortDesc })
  }

  function setView(v) {
    view = v
    storeViewPref()
  }

  function setSort(by) {
    if (sortBy === by) sortDesc = !sortDesc
    else {
      sortBy = by
      sortDesc = by !== 'name'
    }
    storeViewPref()
  }

  // "Für Unterordner übernehmen": die Ansicht dieses Ordners gilt dann für alles darunter.
  async function viewForSubfolders() {
    storeViewPref()
    await forgetPrefs(viewKey.area, viewKey.path, 'below')
  }

  // "Auf Vorgabe zurücksetzen": Einträge dieses Ordners und darunter entfernen.
  async function viewReset() {
    const k = viewKey
    await forgetPrefs(k.area, k.path, 'all')
    applyViewPref(k)
  }

  function toggleDetails() {
    showDetails = !showDetails
    savePref('details', showDetails)
  }

  // --- Auswahl und Öffnen ---

  // Audiodateien spielen über die Player-Leiste statt im Betrachter: alle Audiodateien der Liste,
  // ab der geöffneten.
  // Die Reihenfolge ist die des Albums (Tracknummer), nicht die Sortierung der Ansicht.
  async function playAudioFrom(it, list) {
    const audio = list.filter((f) => !f.isDir && isAudioName(f.name) && parentPath(f.path) === parentPath(it.path))
    const files = audio.map((f) => audioFilesOf([{ name: f.name, size: f.size, mtime: f.mtime }], f.area, parentPath(f.path))[0])
    const tracks = await albumOrder(it.area, parentPath(it.path), files)
    playList(tracks, Math.max(0, tracks.findIndex((t) => t.path === it.path)))
  }

  async function playFolder(it, add = false) {
    try {
      const tracks = await folderTracks(it.area, it.path)
      if (!tracks.length) {
        error = t('music.noAudioInFolder')
        return
      }
      if (add) enqueue(tracks)
      else playList(tracks, 0)
    } catch (err) {
      error = errorText(err)
    }
  }

  function open(it) {
    if (it.isDir) {
      go(it.area, it.path)
      return
    }
    if (opensOffice(it.name)) {
      openOffice(it.area, it.path)
      return
    }
    if (isAudioName(it.name)) {
      playAudioFrom(it, fileItems)
      return
    }
    const i = fileItems.findIndex((f) => f.key === it.key)
    viewer = { items: fileItems, index: Math.max(0, i) }
  }

  // Aktionen zur Auswahl in der Kopfleiste (nicht in Suche, Freigaben und Dokumenten; die
  // Dokumente setzen ihre eigenen).
  let showSelActions = $derived(selected.size > 0 && !hits && !pageOnly && !loc.docs)
  $effect(() => {
    setHeaderActions('files', showSelActions ? selActions : null)
    return () => setHeaderActions('files', null)
  })

  function clickItem(e, it) {
    navKey = it.key
    // Werkbank: Strg+Klick auf einen Ordner öffnet ihn in einem neuen Reiter.
    if (tabsShown && it.isDir && (e.ctrlKey || e.metaKey) && !e.shiftKey) {
      openInTab(it, false)
      return
    }
    // Finger: ein Tipp öffnet, außer es läuft gerade eine Auswahl.
    if (coarsePointer() && selected.size === 0) {
      open(it)
      return
    }
    const s = new Set(selected)
    if (e.shiftKey && anchor !== null) {
      const keys = items.map((i) => i.key)
      const a = keys.indexOf(anchor)
      const b = keys.indexOf(it.key)
      if (a >= 0 && b >= 0) for (const k of keys.slice(Math.min(a, b), Math.max(a, b) + 1)) s.add(k)
    } else if (e.ctrlKey || e.metaKey || coarsePointer()) {
      s.has(it.key) ? s.delete(it.key) : s.add(it.key)
      anchor = it.key
    } else {
      s.clear()
      s.add(it.key)
      anchor = it.key
    }
    selected = s
  }

  function contextItem(e, it) {
    e.preventDefault()
    if (!selected.has(it.key)) {
      selected = new Set([it.key])
      anchor = it.key
    }
    ctx = { x: e.clientX, y: e.clientY, item: it }
  }

  function longpressItem(it) {
    if (!selected.has(it.key)) selected = new Set([...selected, it.key])
    ctx = { x: null, y: null, item: it }
  }

  function moreItem(e, it) {
    if (!selected.has(it.key)) selected = new Set([it.key])
    const r = e.currentTarget.getBoundingClientRect()
    ctx = coarsePointer() ? { x: null, y: null, item: it } : { x: r.left, y: r.bottom + 4, item: it }
  }

  function backgroundClick(e) {
    if (e.target === e.currentTarget && !keepsSelection(e)) selected = new Set()
  }

  // Rechtsklick oder langes Drücken auf die freie Fläche eines Ordners (einfache Ansicht oder eine
  // Hälfte): anlegen und hochladen wie über "Neu", dazu was den offenen Ordner betrifft. In Suche,
  // Dokumenten, Freigaben und Papierkorb bleibt das Menü des Browsers.
  function backgroundContext(e, side = null) {
    if (side === null && (!inFolder || hits || !area)) return false
    e?.preventDefault()
    if (side !== null) setDual({ active: side })
    else selected = new Set()
    ctx = { x: !e || coarsePointer() ? null : e.clientX, y: !e || coarsePointer() ? null : e.clientY, background: true, item: { name: '' } }
  }

  function backgroundMenu() {
    if (remoteActive) {
      return [
        { icon: 'folder-plus', label: t('files.newFolder'), action: dualMkdir },
        { divider: true },
        { icon: 'refresh', label: t('files.refresh'), action: refreshPanes },
      ]
    }
    const p = currentPlace()
    const out = p.canWrite ? [...newItems, { divider: true }] : []
    if (!dualShown && items.length) out.push({ icon: 'check-square', label: t('select.all'), action: selectAll })
    if (p.canManage) out.push({ icon: 'lock', label: t('files.rights'), action: () => (dialog = { kind: 'acl', path: p.dir, area: areas.find((a) => a.id === p.area) }) })
    out.push({ icon: 'refresh', label: t('files.refresh'), action: p.after })
    return out
  }

  // --- Auswahl ---

  // Kästchen eines Eintrags: schaltet nur diesen um, öffnet nie.
  function toggleItem(it) {
    const s = new Set(selected)
    s.has(it.key) ? s.delete(it.key) : s.add(it.key)
    selected = s
    anchor = it.key
  }

  function selectAll() {
    selected = new Set(items.map((i) => i.key))
  }

  function invertSelection() {
    selected = new Set(items.filter((i) => !selected.has(i.key)).map((i) => i.key))
  }

  function toggleAll() {
    if (items.length > 0 && items.every((i) => selected.has(i.key))) selected = new Set()
    else selectAll()
  }

  // Herunterladen der Auswahl: eine Datei direkt, sonst alles als eine ZIP-Datei. In den
  // Schnellfiltern liegen die Einträge in verschiedenen Ordnern, dort geht nur eine einzelne Datei.
  let canDownloadSelection = $derived(
    inFolder ? selectedItems.length > 0 : selectedItems.length === 1 && !selectedItems[0].isDir,
  )

  function downloadSelection() {
    const list = selectedItems
    if (list.length === 0) return
    location.href = inFolder ? downloadUrlFor(loc.area, dir, list) : fileUrl(list[0].area, list[0].path, true)
  }

  // --- Ziehen und Ablegen ---

  let dropCrumb = $state(null)

  // transfer verschiebt oder kopiert Einträge in einen Ordner. Vorher fragt es den Server nach
  // belegten Namen und lässt im Konfliktdialog entscheiden; Abbrechen tut gar nichts.
  // after: was danach neu geladen wird (Vorgabe die einfache Ansicht, in der Zwei-Fenster-Ansicht
  // beide Hälften).
  async function transfer(fromArea, paths, toArea, toPath, copy, after = refresh) {
    let resolutions = {}
    try {
      const conflicts = await findConflicts(toArea, toPath, paths.map((p) => ({ area: fromArea, path: p })))
      if (conflicts.length) {
        const res = await resolveConflicts(conflicts, (c, i, n) => askConflict(c, i, n))
        if (!res) return
        resolutions = res
      }
    } catch (err) {
      error = errorText(err)
      return
    }
    // Lange Aktionen laufen im Hintergrund mit Fortschritt in der Statusanzeige (ProgressCard);
    // das Versprechen erfüllt sich erst mit ihrem Ende.
    selected = new Set()
    const res = await runFileOp('/m/files/move', { area: fromArea, paths, toArea, toPath, copy, resolutions }).catch((err) => {
      error = errorText(err)
      return null
    })
    const msg = res?.inCard ? '' : moveErrors(res, baseName, t)
    if (msg) error = msg
    after()
  }

  // Gezogene Einträge in einen Ordner verschieben, mit STRG (am Mac Befehlstaste) kopieren.
  async function dropOnto(e, toArea, toPath) {
    const drag = currentDrag(e)
    endDrag()
    if (!drag || !canDropInto(drag, toArea, toPath)) return
    await transfer(drag.area, drag.paths, toArea, toPath, e.ctrlKey || e.metaKey)
  }

  // Für Raster und Liste: gezogen wird ein nicht ausgewählter Eintrag allein, sonst die Auswahl.
  let itemDnd = $derived(
    inFolder
      ? {
          draggable: finePointer(),
          start: (e, it) => {
            // Strg+Klick mit leichtem Verrutschen: dazuwählen (lib/dragselect.js).
            const next = dragSelection(e, selected, it.key)
            if (next && next !== selected) {
              selected = next
              anchor = it.key
            }
            const list = next ? items.filter((i) => next.has(i.key)) : [it]
            startDrag(e, { area: loc.area, paths: list.map((i) => i.path) })
          },
          accepts: (e, it) => canDropInto(currentDrag(e), it.area, it.path),
          drop: (e, it) => dropOnto(e, it.area, it.path),
          end: endDrag,
        }
      : null,
  )

  // Für den Ordnerbaum links.
  const treeDrop = {
    accepts: (e, areaId, path) => canDropInto(currentDrag(e), areaId, path),
    drop: (e, areaId, path) => dropOnto(e, areaId, path),
  }

  function crumbDragover(e, path) {
    if (!canDropInto(currentDrag(e), loc.area, path)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    dropCrumb = path
  }

  function crumbDrop(e, path) {
    if (dropCrumb !== path) return
    e.preventDefault()
    dropCrumb = null
    dropOnto(e, loc.area, path)
  }

  // Papierkorb als Seite, zuerst über alle Bereiche: gelöschte Dateien und Dokumente liegen im
  // Papierkorb ihres Bereichs, nicht im eigenen; eingrenzen lässt er sich in der Leiste.
  function openTrash() {
    viewer = null
    hits = null
    drawer = false
    selected = new Set()
    navigate(trashRoute())
  }

  // --- Suche ---

  function onSearchInput() {
    clearTimeout(searchTimer)
    if (!query.trim()) {
      hits = null
      searchKind = ''
      return
    }
    searchTimer = setTimeout(search, 300)
  }

  // Filterwörter im Suchfeld (tag:Name, von:Name) aus der Sicht Dokumente; als Chips über den
  // Treffern, entfernbar. Berechnet aus der Eingabe, ohne eigenen Zustand.
  let searchParsed = $derived(parseSearch(query, docData.tags, docData.correspondents))

  function setSearch(text) {
    query = text
    setSearchText(text)
    onSearchInput()
  }

  async function search() {
    const input = query
    const parsed = parseSearch(input, docData.tags, docData.correspondents)
    const q = parsed.q
    const filtered = parsed.tags.length > 0 || parsed.correspondent > 0
    if (!q && !filtered && !searchKind) {
      hits = parsed.unknown.length ? [] : null
      bookmarkHits = []
      return
    }
    // Lesezeichen gehören zur gemeinsamen Suche; fehlt das Modul oder scheitert es, bleibt die
    // Gruppe einfach weg. Mit Filtern der Sicht Dokumente passen Lesezeichen nie.
    const marks = q && !filtered && !searchKind ? listBookmarks({ q, limit: 5 }).then((r) => r.items, () => []) : Promise.resolve([])
    const params = new URLSearchParams({ q })
    for (const id of parsed.tags) params.append('tag', String(id))
    if (parsed.correspondent) params.set('correspondent', String(parsed.correspondent))
    if (searchKind) params.set('kind', searchKind)
    try {
      const found = await get(`/m/files/search?${params}`)
      const bm = await marks
      if (input !== query) return
      bookmarkHits = bm
      hits = found
    } catch (err) {
      error = errorText(err)
    }
  }

  function toggleSearchKind(k) {
    searchKind = searchKind === k ? '' : k
    search()
  }

  function openHit(h) {
    if (h.isDir) {
      go(h.areaId, h.path)
      return
    }
    pendingOpen = baseName(h.path)
    go(h.areaId, parentPath(h.path))
  }

  // Kontextmenü eines Treffers: öffnen oder im Ordner auswählen.
  function hitContext(e, h) {
    e?.preventDefault?.()
    ctx = { x: e && !coarsePointer() ? e.clientX : null, y: e && !coarsePointer() ? e.clientY : null, item: { name: h.name }, hit: h }
  }

  function hitMenu(h) {
    return [
      { icon: h.isDir ? 'folder' : iconFor(h.name), label: t('files.open'), action: () => openHit(h) },
      { icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(h.areaId, h.path) },
    ]
  }

  // --- Wiki ---

  // markWiki markiert einen Ordner als Wiki; der Anzeigename ist frei wählbar (Vorgabe Ordnername).
  async function markWiki(it) {
    const alias = await askText(t('wiki.alias'), it.name)
    if (alias === null || alias === undefined) return
    try {
      const wk = await createWiki(it.area, it.path, alias.trim() || it.name)
      await refreshWikis()
      navigate(wikiRoute(wk.id))
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Hochladen ---

  // Ablauf und Liste liegen in lib/uploads.svelte.js, damit Hochladen und Anzeige den Wechsel in
  // einen anderen Bereich überstehen. Hier nur das Auffrischen (gebündelt) nach fertigen Dateien,
  // auch nach solchen, die vor dem Verlassen der Ablage begonnen wurden.
  let refreshTimer
  let gone = false // Seite verlassen
  function refreshSoon(fn) {
    clearTimeout(refreshTimer)
    refreshTimer = setTimeout(fn, 400)
  }
  onMount(() => {
    const onuploaded = (e) => {
      if (dualShown) refreshSoon(refreshPanes)
      else if (e.detail.area === loc.area && e.detail.dir === dir) refreshSoon(refresh)
    }
    window.addEventListener(uploadedEvent, onuploaded)
    return () => {
      window.removeEventListener(uploadedEvent, onuploaded)
      clearTimeout(refreshTimer)
      gone = true
    }
  })

  // upload lädt Dateien in einen Ordner (Vorgabe: der Ort von "Neu", in der Zwei-Fenster-Ansicht
  // die aktive Hälfte); after lädt danach neu.
  async function upload(list, place = currentPlace()) {
    const target = { area: place.area, dir: place.dir }
    // Konflikte vor dem Start klären; übersprungene Dateien kommen gar nicht erst in die Liste.
    const all = [...list].map((file) => ({ file, name: relativeName(file) }))
    let resolutions = {}
    try {
      const conflicts = await findConflicts(target.area, target.dir, all.map((x) => uploadItem(x.file, x.name)))
      if (conflicts.length) {
        const byName = new Map(all.map((x) => [x.name, x.file]))
        const res = await resolveConflicts(conflicts, (c, i, n) => askConflict(c, i, n, byName.get(c.key)))
        if (!res) return
        resolutions = res
      }
    } catch (err) {
      error = errorText(err)
      return
    }
    const chosen = []
    for (const x of all) {
      const params = uploadParams(resolutions[x.name])
      if (params) chosen.push({ ...x, params })
    }
    if (!chosen.length) return
    // Aus dem Ordnerbaum: danach den Ordner dort aufklappen (nur solange die Ablage offen ist).
    const onfile = place.side === 'tree' ? () => !gone && treeUploaded(place.after) : undefined
    await startUploads(target, chosen, onfile)
  }

  let treeTimer
  function treeUploaded(after) {
    clearTimeout(treeTimer)
    treeTimer = setTimeout(() => !gone && after(), 400)
  }

  // Ziel der nächsten Dateiauswahl; ohne Angabe der Ort von "Neu". Bei jedem Öffnen neu gesetzt,
  // weil ein Abbrechen der Auswahl nicht gemeldet wird.
  let pickPlace = null
  function startPick(input, place = null) {
    pickPlace = place
    input?.click()
  }

  function pick(e) {
    if (e.currentTarget.files?.length) upload(e.currentTarget.files, pickPlace ?? currentPlace())
    e.currentTarget.value = ''
  }

  function dragover(e) {
    // In der Zwei-Fenster-Ansicht nehmen die Hälften die Dateien selbst an.
    if (dualShown || !canWrite || !e.dataTransfer?.types?.includes('Files')) return
    e.preventDefault()
    dragging = true
  }

  async function drop(e) {
    if (dualShown || !canWrite) return
    e.preventDefault()
    dragging = false
    const list = await filesFromDrop(e.dataTransfer)
    if (list.length) upload(list)
  }

  // Dateien aus dem System auf eine Hälfte gezogen: in deren Ordner bzw. den Ordner unter dem Zeiger.
  async function paneUpload(side, dataTransfer, to) {
    setDual({ active: side })
    const list = await filesFromDrop(dataTransfer)
    if (!list.length) return
    const p = panePlace(side)
    upload(list, { ...p, area: to.area, dir: to.path })
  }

  // --- Aktionen ---

  let nameValue = $state('')

  function askName(kind, current = '', place = currentPlace(), item = null) {
    nameValue = current || (kind === 'newfile' ? t('files.newNoteName') : kind === 'newsheet' ? t('office.newSheetName') : kind === 'newdoc' ? t('office.newDocName') : kind === 'newslide' ? t('office.newSlideName') : kind === 'newdiagram' ? t('office.newDiagramName') : '')
    dialog = { kind, current, place, item }
  }

  async function submitName(e) {
    e.preventDefault()
    const d = dialog
    const p = d.place ?? simplePlace()
    dialog = null
    let renamed
    try {
      if (d.kind === 'mkdir') await post('/m/files/mkdir', { area: p.area, path: p.dir, name: nameValue })
      else if (d.kind === 'newfile') {
        const name = /\.[a-z0-9]+$/i.test(nameValue) ? nameValue : nameValue + '.md'
        const res = await uploadFile({ area: p.area, dir: p.dir, name, file: new Blob([''], { type: 'text/markdown' }) })
        // Neue Seite gleich zum Schreiben öffnen.
        editor = { area: p.area, path: res.path, canWrite: true }
      } else if (d.kind === 'newsheet' || d.kind === 'newslide') {
        // Leere Tabelle bzw. Präsentation (Vorlage in der Sprache der Oberfläche) auf dem Server
        // anlegen und gleich im Editor öffnen.
        const ext = d.kind === 'newsheet' ? officeExt.sheet : officeExt.slide
        const res = await newOffice(p.area, p.dir, withExt(nameValue, ext), currentLanguage() === 'de' ? 'de' : 'en')
        openOffice(p.area, res.path)
        return
      } else if (d.kind === 'newdiagram') {
        // Leeres Diagramm (als .drawio) anlegen und gleich im Diagramm-Editor öffnen.
        const res = await newOffice(p.area, p.dir, diagramName(nameValue))
        openOffice(p.area, res.path)
        return
      } else if (d.kind === 'newdoc') {
        // Leeres Textdokument (Sprache und Papierformat nach der Oberfläche) und gleich öffnen.
        const res = await newOffice(p.area, p.dir, withExt(nameValue, officeExt.doc), currentLanguage() === 'de' ? 'de' : 'en')
        openOffice(p.area, res.path)
        return
      } else renamed = (await post('/m/files/rename', { area: d.item.area, path: d.item.path, name: nameValue })).path
      p.after(renamed)
    } catch (err) {
      error = errorText(err)
    }
  }

  // Details im Betrachter (Knopf i) für Bilder und Videos der Ablage: Abmessungen und
  // Aufnahmedaten aus /info, wie die Detailleiste.
  const viewerDetails = (f) =>
    get(`/m/files/info?${new URLSearchParams({ area: String(f.area), path: f.path })}`).then((info) =>
      fileDetails(info, f, info?.exif?.dateTaken ? formatDateTime(info.exif.dateTaken) : '', areaLabel(areas.find((a) => a.id === f.area)) || ''),
    )

  // deleteFromViewer löscht die angezeigte Datei bzw. das Dokument aus dem Betrachter heraus (mit
  // Rückfrage) und zeigt danach den nächsten Eintrag; ohne weiteren schließt der Betrachter.
  async function deleteFromViewer(f) {
    if (!f.docId && !canWrite) return
    if (!(await askConfirm(t('files.deleteOne', { name: f.name }), { danger: true, okLabel: t('files.delete') }))) return
    try {
      if (f.docId) {
        const res = await bulkDocs([f.docId], 'delete')
        if (res?.errors?.length) throw { code: res.errors[0].error }
        window.dispatchEvent(new CustomEvent('fnx-docs-changed'))
      } else {
        const res = await post('/m/files/delete', { area: f.area, paths: [f.path] })
        if (res?.errors?.length) throw { code: res.errors[0].error || 'internal' }
        refresh()
        if (dualShown) refreshPanes()
      }
    } catch (err) {
      error = errorText(err)
      return
    }
    if (!viewer) return
    const items = viewer.items.filter((x) => x !== f)
    viewer = items.length ? { items, index: Math.min(viewer.index, items.length - 1) } : null
  }

  async function remove(list, place = simplePlace()) {
    const msg = list.length === 1 ? t('files.deleteOne', { name: list[0].name }) : t('files.deleteMany', { n: list.length })
    if (!(await askConfirm(msg, { danger: true, okLabel: t('files.delete') }))) return
    selected = new Set()
    if (place.side !== null) paneRefs[place.side]?.clearMarks()
    const res = await runFileOp('/m/files/delete', { area: place.area, paths: list.map((i) => i.path) }).catch((err) => {
      error = errorText(err)
      return null
    })
    if (res?.errors?.length && !res.inCard) error = t('files.someFailed', { n: res.errors.length })
    place.after()
  }

  async function moveTo(list, copy, toArea, toPath, place = simplePlace()) {
    dialog = null
    await transfer(place.area, list.map((i) => i.path), toArea, toPath, copy, place.after)
  }

  // --- Archive ---

  // extractHere entpackt ein Archiv in einen neuen Ordner daneben.
  async function extractHere(it, place = simplePlace()) {
    try {
      const res = await extractArchive(it.area, it.path)
      place.after()
      if (res.skipped?.length) error = t('archive.skipped', { n: res.skipped.length })
    } catch (err) {
      error = errorText(err)
    }
  }

  // saveZip legt die Auswahl als ZIP im aktuellen Ordner ab; der Name wird abgefragt.
  async function saveZip(list, place = simplePlace()) {
    if (!list.length) return
    const suggestion = list.length === 1 ? archiveBaseName(list[0].name).replace(/\.[^.]+$/, '') || list[0].name : baseName(place.dir) || t('archive.defaultName')
    const name = await askText(t('archive.zipName'), suggestion)
    if (!name?.trim()) return
    try {
      await createArchive(place.area, list.map((i) => i.path), place.dir, name)
      place.after()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Offline lesen: Datei oder Ordner (mit Unterordnern) auf diesem Gerät speichern.
  function offlineItemOf(it) {
    return { kind: it.isDir ? 'folder' : 'file', area: it.area, path: it.path, name: it.name, mtime: it.mtime, size: it.size }
  }

  async function toggleOffline(it) {
    const item = offlineItemOf(it)
    if (isMarked(item)) return unmark(item)
    if (it.isDir && !(await askConfirm(t('offline.confirmFolder', { name: it.name })))) return
    if (!(await mark(item))) error = t('offline.failed')
  }

  // Einträge des Kontextmenüs der einfachen Ansicht, je nach Auswahl und Rechten.
  function menuFor(it) {
    const multi = selectedItems.length > 1 && selected.has(it.key)
    const list = multi ? selectedItems : [it]
    return menuItems(it, list, multi, simplePlace(), { open: () => open(it), details: () => openDetails(it), kind: loc.kind, compare: multi && inFolder ? comparePair(list) : null })
  }

  // "Auf Server übertragen" nur für Administratoren, wenn der Server das Modul meldet.
  let canDeploy = $derived(!!me?.isAdmin && !!nav.modules?.includes('deploy'))
  $effect(() => {
    if (me?.isAdmin) ensureNav()
  })

  // menuItems baut das Kontextmenü für einen Ort (einfache Ansicht oder Hälfte). Welche Einträge
  // erscheinen, entscheidet menuKeys (lib/filemenu.js); hier stehen nur die Aktionen dazu.
  function menuItems(it, list, multi, place, o) {
    const wk = it.isDir ? wikiData.list.find((w) => w.areaId === it.area && w.path === it.path) : null
    const keys = menuKeys({
      multi,
      isDir: it.isDir,
      editable: editable(it),
      office: !it.isDir && canOffice(it.name),
      canWrite: place.canWrite,
      canManage: place.canManage,
      sharesEnabled: canShareLinks(),
      pdfOk,
      isPdf: isPdf(it.name),
      isImage: !it.isDir && isEditableImage(it.name),
      allPdf: list.length > 1 && list.every((x) => !x.isDir && isPdf(x.name)),
      isArchive: archiveSupported(it.name),
      offline: offline.supported,
      create: !!o.inside,
      root: !!o.root,
      wiki: wk ? 'open' : place.canManage ? 'mark' : '',
      kind: o.kind,
      dual: !!o.dual,
      isAudio: !it.isDir && isAudioName(it.name),
      tagEditable: !it.isDir && isTagEditable(it.name),
      tabs: tabsShown && !o.dual && !o.kind,
      deploy: canDeploy,
      compare: !!o.compare,
      versions: !it.isDir && mayHaveVersions(it.name),
      sections: nav.sections,
    })
    const areaObj = areas.find((a) => a.id === place.area)
    const entries = {
      open: { icon: it.isDir ? 'folder' : 'file', label: t('files.open'), action: o.open },
      newTab: { icon: 'layers', label: t('files.tabs.openNew'), action: () => openInTab(it, true) },
      edit: { icon: 'pen', label: t('editor.edit'), action: () => (editor = { area: it.area, path: it.path }) },
      office: { icon: officeIcon[officeKindOf(it.name)] || 'file', label: place.canWrite ? t('office.edit') : t(officeKindOf(it.name) === 'doc' ? 'office.viewDoc' : 'office.view'), action: () => openOffice(it.area, it.path) },
      play: { icon: 'play', label: t('music.play'), action: () => playAudioFrom(it, list.length > 1 ? list : fileItems) },
      queue: { icon: 'queue-music', label: t('music.addQueue'), action: () => enqueue(audioFilesOf([{ name: it.name, size: it.size, mtime: it.mtime }], it.area, parentPath(it.path))) },
      playFolder: { icon: 'play', label: t('music.playFolder'), action: () => playFolder(it) },
      queueFolder: { icon: 'queue-music', label: t('music.addQueue'), action: () => playFolder(it, true) },
      musicTags: { icon: 'tag', label: t('music.menu.tags'), action: () => navigate(musicActionLink('tags', it)) },
      musicConvert: { icon: 'convert', label: it.isDir ? t('music.menu.convertAlbum') : t('music.menu.convert'), action: () => navigate(musicActionLink('convert', it)) },
      download: { icon: 'download', label: t('files.download'), href: fileUrl(it.area, it.path, true) },
      downloadZip: { icon: 'archive', label: t('files.downloadZip'), href: zipUrl(it.area, it.path) },
      showInFolder: { icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(it.area, it.path) },
      newFolder: { icon: 'folder-plus', label: t('files.newFolder'), action: () => askName('mkdir', '', o.inside) },
      newNote: { icon: 'file-plus', label: t('files.newNote'), action: () => askName('newfile', '', o.inside) },
      uploadFiles: { icon: 'upload', label: t('files.uploadFiles'), action: () => startPick(fileInput, o.inside) },
      uploadFolder: { icon: 'folder-up', label: t('files.uploadFolder'), action: () => startPick(folderInput, o.inside) },
      rename: { icon: 'edit', label: t('files.rename'), action: () => askName('rename', it.name, place, it) },
      copyOther: { icon: 'copy', label: t('files.dual.copyOther'), action: () => dualTransfer(true) },
      moveOther: { icon: 'move', label: t('files.dual.moveOther'), action: () => dualTransfer(false) },
      move: { icon: 'move', label: t('files.move'), action: () => (dialog = { kind: 'move', list, copy: false, place }) },
      copy: { icon: 'copy', label: t('files.copy'), action: () => (dialog = { kind: 'move', list, copy: true, place }) },
      share: { icon: 'share', label: t('share.action'), action: () => (dialog = { kind: 'share', item: it }) },
      rights: { icon: 'lock', label: t('files.rights'), action: () => (dialog = { kind: 'acl', path: it.path, area: areaObj }) },
      openWiki: { icon: 'book', label: t('wiki.openWiki'), action: () => wk && navigate(wikiRoute(wk.id)) },
      markWiki: { icon: 'book', label: t('wiki.mark'), action: () => markWiki(it) },
      pdfEdit: { icon: 'pages', label: t('pdf.edit'), action: () => (dialog = { kind: 'pdf', item: it }) },
      imageEdit: { icon: 'crop', label: t('image.edit'), action: () => (dialog = { kind: 'image', item: it }) },
      pdfMerge: { icon: 'merge', label: t('pdf.merge'), action: () => (dialog = { kind: 'pdfmerge', list, place }) },
      extract: { icon: 'folder-up', label: t('archive.extractHere'), action: () => extractHere(it, place) },
      saveZip: { icon: 'archive', label: t('archive.saveZip'), action: () => saveZip(list, place) },
      deploy: { icon: 'deploy', label: t('deploy.menu'), action: () => navigate(deployPath(it.area, it.path)) },
      event: { icon: 'calendar', label: t('calendar.fromDocument'), action: () => navigate(calendarLink({ doc: { area: it.area, path: it.path } })) },
      offline: { icon: 'download', label: isMarked(offlineItemOf(it)) ? t('offline.unmark') : t('offline.mark'), action: () => toggleOffline(it) },
      compare: { icon: 'diff', label: t('compare.action'), action: () => o.compare && openCompare(o.compare) },
      versions: { icon: 'history', label: t('versions.title'), action: () => navigate(versionsRoute(it.area, it.path)) },
      details: { icon: 'info', label: t('files.details'), action: o.details },
      delete: { icon: 'trash', label: t('files.delete'), danger: true, action: () => remove(list, place) },
    }
    return keys.map((k) => (k === '-' ? { divider: true } : entries[k]))
  }

  // --- Kontextmenü im Ordnerbaum links ---

  // Dasselbe Menü wie für einen Ordner in der Liste, dazu Anlegen und Hochladen in diesen Ordner.
  // Die Rechte kennt der Baum nicht: vor dem Öffnen nennt sie der Server für den Ordner selbst und
  // für seinen Elternordner (dort braucht es Umbenennen, Verschieben und Löschen).
  let treeReveal = $state(null)
  let treeCtxSeq = 0

  async function treeContext(e, node) {
    e?.preventDefault()
    const at = !e || coarsePointer() ? { x: null, y: null } : { x: e.clientX, y: e.clientY }
    const seq = ++treeCtxSeq
    const info = (path) => get(`/m/files/info?${new URLSearchParams({ area: String(node.area), path })}`)
    // Über dem Einstieg (Wurzel oder geteilter Ordner) hat das Konto keine Rechte.
    const entryPoint = !node.path || !!areas.find((x) => x.id === node.area)?.entryPoints.includes(node.path)
    const [own, parent] = await Promise.all([
      info(node.path).catch((err) => err),
      entryPoint ? null : info(parentPath(node.path)).catch(() => null),
    ])
    if (seq !== treeCtxSeq) return
    if (own instanceof Error && own.status === 404) {
      // Inzwischen weg (etwa auf dem NAS gelöscht): den Baum auffrischen statt ein Menü zu zeigen.
      error = errorText(own)
      treeVersion++
      return
    }
    const item = { key: 'tree', name: node.name, isDir: true, size: 0, mtime: own.mtime ?? 0, area: node.area, path: node.path }
    ctx = { ...at, item, tree: true, level: own.level ?? Level.read, parentLevel: parent?.level ?? Level.none }
  }

  function treeMenu(c) {
    const it = c.item
    const after = (renamed) => treeChanged(it, renamed)
    const place = { area: it.area, dir: parentPath(it.path), canWrite: c.parentLevel >= Level.write, canManage: c.level >= Level.manage, after, side: 'tree' }
    const insideDone = () => {
      treeReveal = { area: it.area, path: it.path }
      after()
    }
    const inside = c.level >= Level.write ? { ...place, dir: it.path, after: insideDone } : null
    return menuItems(it, [it], false, place, {
      open: () => (dualShown ? locatePane(dual.active, it.area, it.path) : go(it.area, it.path)),
      details: () => openTreeDetails(it),
      inside,
      root: !it.path,
    })
  }

  // Nach einer Aktion auf einem Ordner des Baums: gibt es ihn dort nicht mehr und stand man in ihm,
  // geht es am neuen Ort (umbenannt) bzw. im Elternordner weiter statt mit "nicht gefunden".
  async function treeChanged(it, renamed) {
    const within = (l) => l.area === it.area && isWithin(l.path, it.path)
    const open = dualShown ? dual.panes.some(within) : inFolder && within({ area: loc.area, path: dir })
    let gone = renamed !== undefined && renamed !== it.path
    if (open && !gone) {
      const q = new URLSearchParams({ area: String(it.area), path: it.path })
      gone = await get(`/m/files/info?${q}`).then(() => false, (err) => err.status === 404)
    }
    const moved = (p) => (renamed !== undefined ? renamed + p.slice(it.path.length) : parentPath(it.path))
    if (dualShown) {
      if (open && gone) setDual({ panes: dual.panes.map((l) => (within(l) ? { area: l.area, path: moved(l.path) } : l)) })
      refreshPanes()
    } else if (open && gone && inFolder && within({ area: loc.area, path: dir })) {
      treeVersion++
      navigate(routeFor(it.area, moved(dir)), { replace: true })
    } else refresh()
  }

  // Details zu einem Ordner des Baums, der in der Liste nicht steht: gilt, bis man dort etwas wählt
  // oder den Ordner wechselt.
  let treeDetail = $state(null)
  let detailPlace = $derived(dualShown ? JSON.stringify([dual.active, dual.panes, paneCursors[dual.active]?.key ?? '']) : JSON.stringify([loc.area, dir, [...selected]]))
  let treeDetailItem = $derived(treeDetail && treeDetail.at === detailPlace ? treeDetail.item : null)

  function openTreeDetails(it) {
    drawer = false
    if (dualShown) {
      setDual({ details: true })
      treeDetail = { item: it, at: detailPlace }
      return
    }
    showDetails = true
    savePref('details', true)
    selected = new Set()
    // Suche, Dokumente, Papierkorb usw. haben diese Leiste nicht: dann in den Ordner wechseln.
    if (!inFolder || hits) {
      go(it.area, it.path)
      treeDetail = { item: it, at: JSON.stringify([it.area, it.path, []]) }
    } else treeDetail = { item: it, at: detailPlace }
  }

  function openDetails(it) {
    selected = new Set([it.key])
    showDetails = true
    savePref('details', true)
  }

  // Tastatur: Entf löscht, Eingabe öffnet, STRG+A wählt alles, ESC hebt die Auswahl auf,
  // "/" springt in die Suche. Nicht, wenn gerade ein Feld oder Dialog den Fokus hat.
  // Pfeiltasten in Liste und Raster: der Zeiger (zuletzt gewählter Eintrag) wandert, der Eintrag
  // wird gewählt und bekommt den Fokus. Im Raster gehen Hoch und Runter zur Kachel darüber bzw.
  // darunter (nach Lage auf dem Bildschirm), Links und Rechts zur vorigen bzw. nächsten. Umschalt
  // wählt den Bereich vom Ausgangspunkt bis hier, Strg bewegt nur den Fokus. Bild auf und ab gehen
  // um so viele Zeilen bzw. Reihen, wie zu sehen sind. Pos1, Ende und Bild nur, wenn schon etwas
  // gewählt ist (sonst rollen sie die Seite wie gewohnt).
  let navKey = null
  function arrowNav(e) {
    if (!navKeys.includes(e.key) || e.altKey) return false
    if ((e.key === 'PageUp' || e.key === 'PageDown') && (e.ctrlKey || e.metaKey)) return false
    if (loc.docs || pageOnly || typeof document === 'undefined') return false
    const els = [...document.querySelectorAll('[data-nav-key]')]
    if (!els.length) return false
    const keys = els.map((el) => el.dataset.navKey)
    const curKey = keys.includes(document.activeElement?.dataset?.navKey) ? document.activeElement.dataset.navKey : keys.includes(navKey) ? navKey : keys.includes(anchor) && selected.has(anchor) ? anchor : null
    if (jumpKeys.includes(e.key) && curKey === null) return false
    const j = navIndex(els, keys.indexOf(curKey), e.key)
    const key = keys[j]
    navKey = key
    if (e.shiftKey) {
      if (!keys.includes(anchor)) anchor = curKey ?? key
      selected = new Set(rangeKeys(keys, anchor, key))
    } else if (!(e.ctrlKey || e.metaKey)) {
      selected = new Set([key])
      anchor = key
    }
    els[j].focus({ preventScroll: true })
    revealItem(els, j)
    return true
  }

  function onkey(e) {
    if (dualShown) {
      dualKey(e)
      return
    }
    const tag = e.target?.tagName
    if (dialog || viewer || editor || ctx || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
    if (e.key === '/') {
      e.preventDefault()
      focusSearch()
    } else if (e.key === 'Escape') selected = new Set()
    else if ((e.key === 'a' || e.key === 'A') && (e.ctrlKey || e.metaKey) && !hits && !pageOnly && !loc.docs) {
      e.preventDefault()
      selectAll()
    } else if (arrowNav(e)) e.preventDefault()
    else if (e.key === 'Delete' && canWrite && selectedItems.length) remove(selectedItems)
    else if (e.key === 'Enter' && selectedItems.length === 1) open(selectedItems[0])
    else if (e.key === 'F2' && !e.ctrlKey && !e.metaKey && !e.altKey && canWrite && selectedItems.length === 1 && !hits && !pageOnly && !loc.docs && !loc.kind) {
      // F2 benennt wie in der Zwei-Fenster-Ansicht um, nur im offenen Ordner (nicht in Suchtreffern).
      e.preventDefault()
      askName('rename', selectedItems[0].name, simplePlace(), selectedItems[0])
    }
  }

  let newItems = $derived([
    { icon: 'upload', label: t('files.uploadFiles'), action: () => startPick(fileInput) },
    { icon: 'folder-up', label: t('files.uploadFolder'), action: () => startPick(folderInput) },
    { divider: true },
    { icon: 'folder-plus', label: t('files.newFolder'), action: () => askName('mkdir') },
    { icon: 'file-plus', label: t('files.newNote'), action: () => askName('newfile') },
    ...(officeOk.doc ? [{ icon: 'file-text', label: t('office.newDoc'), action: () => askName('newdoc') }] : []),
    ...(officeOk.sheet ? [{ icon: 'table', label: t('office.newSheet'), action: () => askName('newsheet') }] : []),
    ...(officeOk.slide ? [{ icon: 'presentation', label: t('office.newSlide'), action: () => askName('newslide') }] : []),
    ...(officeOk.drawio ? [{ icon: 'diagram', label: t('office.newDiagram'), action: () => askName('newdiagram') }] : []),
    // Den offenen Ordner (auch die Wurzel eines Bereichs) als Wiki markieren oder öffnen.
    ...(inFolder && loc.area && !dualShown
      ? (() => {
          const wk = wikiData.list.find((w) => w.areaId === loc.area && w.path === dir)
          if (wk) return [{ divider: true }, { icon: 'book', label: t('wiki.openWiki'), action: () => navigate(wikiRoute(wk.id)) }]
          if (canManage) return [{ divider: true }, { icon: 'book', label: t('wiki.markHere'), action: () => markWiki({ area: loc.area, path: dir, name: dir ? dir.split('/').pop() : areaLabel(areas.find((a) => a.id === loc.area)) || '' }) }]
          return []
        })()
      : []),
  ])

  let sortFields = $derived(['name', 'mtime', 'size'].map((by) => ({ id: by, label: t('files.sortBy.' + by) })))
  let sortExtra = $derived([
    ...(inFolder && !hits ? [{ icon: 'folder', label: t('files.viewApplyBelow'), action: viewForSubfolders }] : []),
    { icon: 'refresh', label: t('files.viewReset'), action: viewReset },
  ])
</script>

<svelte:window onkeydown={onkey} />

<input type="file" multiple hidden bind:this={fileInput} onchange={pick} />
<input type="file" webkitdirectory hidden bind:this={folderInput} onchange={pick} />

{#snippet sourceHead()}<SourcePicker current={null} onchange={setRemote} />{/snippet}

<AppFrame {me} {onLogout} bind:drawer fitDesk={dualShown || !!loc.compare || !!loc.versions}>
  {#snippet sidebar()}
    <FileSidebar
      {areas}
      current={activeLoc ?? { area: loc.area, path: dir }}
      kind={loc.kind}
      version={treeVersion}
      isAdmin={me.isAdmin}
      trashActive={!!loc.trash}
      onnavigate={(a, p) => (dualShown ? locatePane(dual.active, a, p) : go(a, p))}
      sharesActive={!!loc.shares}
      docs={loc.docs ? { inbox: loc.inbox, view: loc.view, tag: loc.tag ?? null, correspondent: loc.correspondent ?? null, type: loc.type ?? null, manage: loc.manage ?? null } : null}
      ondocs={(inbox, view, filter) => { viewer = null; hits = null; drawer = false; selected = new Set(); navigate(docsRoute(inbox, view, filter)) }}
      onmanage={(k) => { viewer = null; hits = null; drawer = false; selected = new Set(); navigate(manageRoute(k)) }}
      onshares={() => { viewer = null; hits = null; drawer = false; navigate('/m/files/shares') }}
      ontrash={() => openTrash()}
      dropTarget={treeDrop}
      oncontext={treeContext}
      reveal={treeReveal}
    />
  {/snippet}


  <div class="layout" class:dual-on={dualShown} role="region" ondragover={dragover} ondragleave={() => (dragging = false)} ondrop={drop}>
    <div class="main-col">
      {#if dualShown}
        <HeaderSlot>
        <div class="bar dual-bar">
          {#if canWrite || remoteActive}
          <span class="new-desktop" data-write>
            <Menu items={remoteActive ? [{ icon: 'folder-plus', label: t('files.newFolder'), action: dualMkdir }] : newItems} label={t('files.new')}>
              {#snippet trigger()}<span class="new-btn"><Icon name="plus" size={20} /><span>{t('files.new')}</span></span>{/snippet}
            </Menu>
          </span>
        {/if}
          <span class="dual-title"><Icon name="columns" size={18} />{t('files.dual.title')}</span>
          <span class="grow"></span>
          <div class="tool-group card">
            <button title={t('files.refresh')} onclick={refreshPanes}><Icon name="refresh" size={18} /></button>
            <button title={t('files.details')} class:on={dual.details} onclick={() => setDual({ details: !dual.details })}><Icon name="info" size={18} /></button>
            <button title={t('files.dual.off')} class="on" onclick={toggleDual}><Icon name="columns" size={18} /><span class="lbl">{t('files.dual.off')}</span></button>
          </div>
        </div>
        </HeaderSlot>
        {#if error}
          <p class="error">{error} <button class="plain" onclick={() => (error = '')}><Icon name="close" size={14} /></button></p>
        {/if}
        <div class="dual">
          {#each [0, 1] as side (side)}
            {@const l = validLoc(dual.panes[side])}
            {#if side === 1 && remoteShown}
              <RemotePane
                bind:this={paneRefs[1]}
                ref={dual.remote.ref}
                path={dual.remote.path}
                active={dual.active === 1}
                token={paneTokens[1]}
                onactivate={() => dual.active !== 1 && setDual({ active: 1 })}
                onlocate={locateRemote}
                onsource={setRemote}
                oncontext={(e, it) => dualContext(e, it, 1)}
                onbackground={(e) => backgroundContext(e, 1)}
                ondropitems={remoteDropOnRemote}
              />
            {:else}
            <FilePane
              bind:this={paneRefs[side]}
              area={l.area}
              path={l.path}
              {areas}
              active={dual.active === side}
              token={paneTokens[side]}
              want={paneWants[side]}
              {areaLabel}
              onactivate={() => dual.active !== side && setDual({ active: side })}
              onlocate={(a, p) => locatePane(side, a, p)}
              onopenfile={dualOpenFile}
              oncontext={(e, it) => dualContext(e, it, side)}
              onbackground={(e) => backgroundContext(e, side)}
              ondropitems={dualDrop}
              onuploadfiles={(dt, to) => paneUpload(side, dt, to)}
              oncursor={(it) => (paneCursors[side] = it)}
              head={side === 1 && me?.isAdmin ? sourceHead : undefined}
            />
            {/if}
          {/each}
        </div>
        <div class="fkeys card" role="toolbar" aria-label={t('files.dual.keys')}>
          {#each fkeys as k (k.key)}
            <button onclick={() => runDual(k.action)}><kbd>{k.key.slice(1)}</kbd>{t('files.dual.key.' + k.action)}</button>
          {/each}
          <button onclick={() => runDual('switch')}><kbd>Tab</kbd>{t('files.dual.key.switch')}</button>
          <button onclick={dualCompare}><Icon name="diff" size={15} />{t('compare.action')}</button>
        </div>
      {:else if loc.manage && !hits}
        <ManagePage kind={loc.manage} grant={loc.grant ?? 0} {me} {areas} />
      {:else if loc.compare && !hits}
        {#if areas.length}
          <ComparePage left={loc.compare.left} right={loc.compare.right} {areas} {areaLabel} onchanged={() => treeVersion++} />
        {/if}
      {:else if loc.versions && !hits}
        {#if areas.length}
          <!-- ?. : beim Verlassen der Seite kann loc schon ohne versions sein, bevor der Zweig weg ist. -->
          <VersionsPage area={loc.versions?.area} path={loc.versions?.path} left={loc.versions?.left} right={loc.versions?.right} {areas} {areaLabel} />
        {/if}
      {:else}
      <HeaderSlot>
      <!-- Dateien aus dem System auf die Leiste gezogen: wie auf die Liste (die Leiste steht am
           Rechner in der Kopfleiste, außerhalb von .layout). -->
      <div class="bar" role="region" ondragover={dragover} ondragleave={() => (dragging = false)} ondrop={drop}>
        {#if canWrite}
          <span class="new-desktop" data-write>
            <Menu items={newItems} label={t('files.new')}>
              {#snippet trigger()}<span class="new-btn"><Icon name="plus" size={20} /><span>{t('files.new')}</span></span>{/snippet}
            </Menu>
          </span>
        {/if}
        <div class="crumbs card">
          {#if loc.docs && !hits}
            <span class="crumb-ico"><Icon name={loc.inbox ? 'folder-up' : 'file-text'} size={18} /></span>
            {#if inboxItems.length > 1 && (loc.inbox || loc.myInbox)}
              <Menu items={inboxItems} label={t('docs.manageInboxes')} header={t('docs.manageInboxes')}>
                {#snippet trigger()}<strong class="inbox-pick">{docData.inboxes.find((i) => i.id === loc.inbox)?.name ?? t('docs.inbox')}<Icon name="chevron-down" size={16} /></strong>{/snippet}
              </Menu>
            {:else}<strong>{loc.myInbox ? t('docs.inbox') : loc.inbox ? (docData.inboxes.find((i) => i.id === loc.inbox)?.name ?? t('docs.inbox')) : loc.view ? (docData.views.find((v) => v.id === loc.view)?.name ?? t('docviews.view')) : loc.tag ? (docData.tags.find((x) => x.id === loc.tag)?.name ?? t('docs.all')) : loc.correspondent ? (docData.correspondents.find((x) => x.id === loc.correspondent)?.name ?? t('docs.all')) : loc.type ? (docData.types.find((x) => x.id === loc.type)?.name ?? t('docs.all')) : t('docs.all')}</strong>{/if}
          {:else if loc.shares}
            <span class="crumb-ico"><Icon name="share" size={18} /></span>
            <strong>{t('share.mine')}</strong>
          {:else if loc.trash && !hits}
            <span class="crumb-ico"><Icon name="trash" size={18} /></span>
            <strong>{t('files.trash')}</strong>
          {:else if loc.kind}
            <span class="crumb-ico"><Icon name="search" size={18} /></span>
            <strong>{t('files.kind.filter.' + loc.kind)}</strong>
          {:else if hits}
            <span class="crumb-ico"><Icon name="search" size={18} /></span>
            <strong>{finding ? t('app.loading') : t('files.results', { n: hits.length + bookmarkHits.length })}</strong>
          {:else}
            <span class="crumb-ico"><Icon name={area?.own ? 'home' : area?.kind === 'mount' ? 'hdd' : area?.kind === 'personal' ? 'share' : 'folder'} size={18} /></span>
            <button
              class="crumb"
              class:drop={dropCrumb === entry}
              disabled={entry !== '' || dir === ''}
              onclick={() => go(loc.area, entry)}
              ondragover={(e) => crumbDragover(e, entry)}
              ondragleave={() => (dropCrumb = null)}
              ondrop={(e) => crumbDrop(e, entry)}>{areaLabel(area)}</button
            >
            {#each crumbs(dir, entry) as c (c.path)}
              <Icon name="chevron-right" size={14} />
              <button
                class="crumb"
                class:drop={dropCrumb === c.path}
                disabled={!c.reachable || c.path === dir}
                onclick={() => go(loc.area, c.path)}
                ondragover={(e) => c.reachable && crumbDragover(e, c.path)}
                ondragleave={() => (dropCrumb = null)}
                ondrop={(e) => crumbDrop(e, c.path)}>{c.name}</button
              >
            {/each}
          {/if}
        </div>
        {#if loc.docs && !hits}
          {@render docsTools?.()}
        {:else if loc.trash && !hits}
        <div class="tool-group card">
          {#if areas.length > 1}
            <ToolMenu icon="layers" label={trashArea ? areaLabel(trashArea) : t('files.trashAllAreas')} items={[{ label: t('files.trashAllAreas'), active: !trashArea, action: () => navigate(trashRoute()) }, ...areas.map((a) => ({ label: areaLabel(a), active: a.id === trashArea?.id, action: () => navigate(trashRoute(a.id)) }))]} />
          {/if}
          <button title={t('files.refresh')} onclick={() => trashPage?.load()}><Icon name="refresh" size={18} /></button>
          <button class="danger-text" title={t('files.trashEmptyAll')} disabled={!trashCount} data-write onclick={() => trashPage?.emptyAll()}><Icon name="trash" size={18} /><span class="lbl">{t('files.trashEmptyAll')}</span></button>
        </div>
        {:else}
        <div class="tool-group card">
          <button title={t('files.refresh')} onclick={refresh}><Icon name="refresh" size={18} /></button>
          {#if canManage}<button title={t('files.rights')} onclick={() => (dialog = { kind: 'acl', path: dir })}><Icon name="lock" size={18} /></button>{/if}
          <button title={t('files.details')} class:on={showDetails} onclick={toggleDetails}><Icon name="info" size={18} /></button>
          {#if inFolder && !hits && !narrow}<button class="dual-toggle" title={t('files.dual.on')} onclick={toggleDual}><Icon name="columns" size={18} /></button>{/if}
        </div>
        <div class="tool-group card">
          <button title={t('files.view')} onclick={() => setView(view === 'grid' ? 'list' : 'grid')}>
            <Icon name={view === 'grid' ? 'list' : 'grid'} size={18} /><span class="lbl">{t('files.view')}</span>
          </button>
          {#if !loc.kind}
            <SortMenu fields={sortFields} key={sortBy} desc={sortDesc} onpick={setSort} extra={sortExtra} />
          {/if}
        </div>
        {/if}
      </div>
      </HeaderSlot>

      {#if error}
        <p class="error">{error} <button class="plain" onclick={() => (error = '')}><Icon name="close" size={14} /></button></p>
      {/if}

      {#if tabsShown && folderTabs}
        <FolderTabs model={folderTabs} titleOf={tabTitle} hintOf={tabHint} onactivate={tabActivate} onclose={tabClose} onadd={tabAdd} />
      {/if}

      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <div class="pane card" class:loading role="presentation" onclick={backgroundClick} oncontextmenu={(e) => onEmpty(e) && backgroundContext(e)} use:longpress={(e) => (onEmpty(e) ? backgroundContext(null) : false)}>
        {#if loc.myInbox && !hits}
          {#if docData.loaded && !homeInbox(docData.inboxes)}
            <div class="empty dim">
              <Icon name="inbox-in" size={44} />
              <p>{t('docs.inboxNone')}</p>
              <button onclick={() => navigate(docsRoute())}><Icon name="file-text" size={16} /> {t('docs.all')}</button>
            </div>
          {/if}
        {:else if loc.docs && !hits}
          <DocsView {me} {areas} inbox={loc.inbox} view={loc.view} presetTag={loc.tag ?? null} presetCorrespondent={loc.correspondent ?? null} presetType={loc.type ?? null} onopen={openDoc} ongoto={go} onview={(id) => navigate(docsRoute(null, id))} onselection={(s) => (docSel = s)} detailsOn={showDocDetails} ontoggledetails={toggleDocDetails} ontools={setDocsTools} oneditdoc={editDocFile} editKind={(d) => docEditKind(d, pdfOk)} />
        {:else if loc.shares && !hits}
          <SharesList onopen={go} onopendoc={openDocById} />
        {:else if loc.trash && !hits}
          {#if areas.length}
            <TrashPage bind:this={trashPage} bind:count={trashCount} area={trashArea} {areas} {areaLabel} onchange={() => treeVersion++} ongo={go} />
          {/if}
        {:else if hits}
          <FilterBar items={findChips} onclear={clearFind} />
          <div class="search-chips">
            {#each filterKinds as k (k)}
              <button class="schip kind" class:on={searchKind === k} aria-pressed={searchKind === k} onclick={() => toggleSearchKind(k)}>
                <Icon name={searchKindIcons[k]} size={14} />{t('files.kind.filter.' + k)}
              </button>
            {/each}
            <span class="chip-sep"></span>
            {#each searchParsed.tokens as tok (tok.raw)}
              <span class="schip" class:unknown={!tok.id} title={tok.id ? '' : t('docs.searchUnknown')}>
                <Icon name={tok.kind === 'tag' ? 'tag' : 'users'} size={14} />{tok.name}
                <button class="plain" aria-label={t('docs.searchRemoveFilter')} onclick={() => setSearch(removeToken(query, tok.raw))}><Icon name="close" size={12} /></button>
              </span>
            {/each}
            {#if docData.tags.length}
              <Menu items={docData.tags.map((x) => ({ label: x.name, action: () => setSearch(addToken(query, 'tag', x.name)) }))} label={t('docs.searchAddTag')}>
                {#snippet trigger()}<span class="schip add"><Icon name="plus" size={14} />{t('docs.tags')}</span>{/snippet}
              </Menu>
            {/if}
            {#if docData.correspondents.length}
              <Menu items={docData.correspondents.map((x) => ({ label: x.name, action: () => setSearch(addToken(query, 'correspondent', x.name)) }))} label={t('docs.searchAddCorrespondent')}>
                {#snippet trigger()}<span class="schip add"><Icon name="plus" size={14} />{t('docs.correspondent')}</span>{/snippet}
              </Menu>
            {/if}
          </div>
          {#if bookmarkHits.length}
            <div class="hit-group dim">{t('bookmarks.title')}</div>
            {#each bookmarkHits as b (b.id)}
              <a class="hit" href={linkHref(b.url)} target="_blank" rel="noopener noreferrer">
                <BookmarkIcon bookmark={b} size={20} />
                <span class="hit-text">
                  <strong>{b.title || hostOf(b.url)}</strong>
                  <span class="dim small">{hostOf(b.url)}{b.tags?.length ? ' / ' + b.tags.join(', ') : ''}</span>
                </span>
              </a>
            {/each}
            {#if hits.length}<div class="hit-group dim">{t('module.files')}</div>{/if}
          {/if}
          {#each hits as h (h.areaId + ':' + h.path)}
            <button class="hit" onclick={() => openHit(h)} oncontextmenu={(e) => hitContext(e, h)} use:longpress={() => hitContext(null, h)}>
              <Icon name={h.isDir ? 'folder' : iconFor(h.name)} size={20} />
              <span class="hit-text">
                <strong>{h.name}</strong>
                <span class="dim small">{areaLabel(areas.find((a) => a.id === h.areaId)) || h.areaName}{parentPath(h.path) ? ' / ' + parentPath(h.path) : ''}</span>
                {#if h.snippet}
                  <span class="snippet">{#each snippetParts(h.snippet) as part}{#if part.mark}<mark>{part.text}</mark>{:else}{part.text}{/if}{/each}</span>
                {/if}
              </span>
            </button>
          {:else}
            {#if finding}<p class="dim empty-text">{t('app.loading')}</p>
            {:else if !bookmarkHits.length}<p class="dim empty-text">{t('files.noResults')}</p>{/if}
          {/each}
        {:else if items.length === 0}
          {#if !loading}
            <div class="empty dim">
              <Icon name={loc.kind ? 'search' : 'folder'} size={44} />
              <p>{loc.kind ? t('files.kindEmpty') : canWrite ? t('files.emptyDrop') : t('files.empty')}</p>
            </div>
          {/if}
        {:else if view === 'grid'}
          <ItemGrid {items} {selected} showPlace={!!loc.kind} onclick={clickItem} ondblclick={open} oncontext={contextItem} onlongpress={longpressItem} ontoggle={toggleItem} dnd={itemDnd} onaux={tabsShown ? tabAux : null} />
        {:else}
          <ItemList {items} {selected} showPlace={!!loc.kind} onclick={clickItem} ondblclick={open} oncontext={contextItem} onlongpress={longpressItem} onmore={moreItem} ontoggle={toggleItem} ontoggleall={toggleAll} dnd={itemDnd} onaux={tabsShown ? tabAux : null} />
        {/if}
      </div>
      {/if}
    </div>

    {#if dualShown}
      {#if dual.details}
        <Details isAdmin={me.isAdmin} item={treeDetailItem ?? dualDetail} areaName={areaLabel(areas.find((a) => a.id === (treeDetailItem ?? dualDetail)?.area))} onclose={() => setDual({ details: false })} />
      {/if}
    {:else if showDetails && !hits && !loc.docs && !pageOnly}
      <Details isAdmin={me.isAdmin} item={treeDetailItem ?? detailItem} areaName={areaLabel(areas.find((a) => a.id === (treeDetailItem ?? detailItem)?.area))} onclose={toggleDetails} />
    {:else if docDetailsShown}
      <DocDetails
        docs={docSel.docs}
        onbulk={docSel.bulk}
        onfilemany={docSel.file}
        preview={docSheet || !docSel.tiles}
        {areas}
        isAdmin={me.isAdmin}
        onclose={toggleDocDetails}
        onopen={(d) => openDoc(d, docSel.list.some((x) => x.id === d.id) ? docSel.list : [d])}
        onchanged={docUpdated}
        onfiled={(id, doc) => window.dispatchEvent(new CustomEvent('fnx-doc-filed', { detail: { id, doc } }))}
        editKind={(d) => docEditKind(d, pdfOk)}
        onedit={editDocFile}
      />
    {/if}

    {#if dragging}<div class="drop-hint"><Icon name="upload" size={40} /><p>{t('files.dropHere')}</p></div>{/if}
  </div>
</AppFrame>

{#if canWrite}
  <div class="fab" data-write>
    <Menu items={newItems} align="right" label={t('files.new')}>
      {#snippet trigger()}<span class="fab-btn"><Icon name="plus" size={26} /></span>{/snippet}
    </Menu>
  </div>
{/if}

<ConflictDialog />

{#if viewer}
  <Viewer
    items={viewer.items}
    index={viewer.index}
    canEdit={canWrite}
    onclose={() => (viewer = null)}
    onindex={(i) => (viewer = { ...viewer, index: i })}
    onedit={(f) => { viewer = null; editor = { area: f.area, path: f.path } }}
    onoffice={(f) => openOffice(f.area, f.path)}
    officeok={officeOk}
    onopenpath={(a, p) => openPath(a, p)}
    canPdf={pdfOk && canWrite}
    onpdfedit={(f) => { viewer = null; dialog = { kind: 'pdf', item: f } }}
    canImage={canWrite}
    pdfok={pdfOk}
    onimageedit={(f) => { viewer = null; dialog = { kind: 'image', item: f } }}
    onextracted={() => refresh()}
    ondelete={deleteFromViewer}
    details={viewerDetails}
  />
{/if}

{#if editor}
  {#key editor.area + ':' + editor.path}
    <Editor
      area={editor.area}
      path={editor.path}
      canWrite={editor.canWrite ?? canWrite}
      onclose={() => { editor = null; refresh(); if (dualShown) refreshPanes() }}
      onsaved={() => {}}
      onopenpath={(a, p) => openPath(a, p, true)}
      onversions={() => { const e = editor; editor = null; navigate(versionsRoute(e.area, e.path)) }}
    />
  {/key}
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.x === null ? ctx.item.name : ''} items={ctx.background ? backgroundMenu() : ctx.hit ? hitMenu(ctx.hit) : ctx.tree ? treeMenu(ctx) : ctx.remote ? remoteMenu(ctx.item) : ctx.dual !== undefined ? dualMenu(ctx.item, ctx.dual) : menuFor(ctx.item)} onclose={() => (ctx = null)} />
{/if}

{#if ['mkdir', 'rename', 'newfile', 'newsheet', 'newdoc', 'newslide', 'newdiagram'].includes(dialog?.kind)}
  <Dialog title={dialog.kind === 'mkdir' ? t('files.newFolder') : dialog.kind === 'newfile' ? t('files.newNote') : dialog.kind === 'newsheet' ? t('office.newSheet') : dialog.kind === 'newdoc' ? t('office.newDoc') : dialog.kind === 'newslide' ? t('office.newSlide') : dialog.kind === 'newdiagram' ? t('office.newDiagram') : t('files.rename')} onclose={() => (dialog = null)}>
    <form id="name-form" onsubmit={submitName}>
      <!-- svelte-ignore a11y_autofocus -->
      <input bind:value={nameValue} autofocus required maxlength="255" />
    </form>
    {#snippet actions()}
      <button onclick={() => (dialog = null)}>{t('files.cancel')}</button>
      <button class="accent" form="name-form">{t('files.ok')}</button>
    {/snippet}
  </Dialog>
{:else if dialog?.kind === 'move'}
  <MoveDialog
    {areas}
    startArea={dialog.place?.area ?? loc.area ?? areas.find((a) => a.own)?.id}
    startPath={dialog.place?.dir ?? dir}
    copy={dialog.copy}
    count={dialog.list.length}
    onclose={() => (dialog = null)}
    onconfirm={(toArea, toPath) => moveTo(dialog.list, dialog.copy, toArea, toPath, dialog.place)}
  />
{:else if dialog?.kind === 'share'}
  <ShareDialog area={dialog.item.area} path={dialog.item.path} isDir={dialog.item.isDir} name={dialog.item.name} onclose={() => (dialog = null)} />
{:else if dialog?.kind === 'pdf'}
  <PdfEditor area={dialog.item.area} path={dialog.item.path} name={dialog.item.name} mtime={dialog.item.mtime} doc={dialog.item.docId || 0} onclose={() => (dialog = null)} ondone={(paths) => pdfDone(paths)} onstored={(paths) => pdfDone(paths, true)} />
{:else if dialog?.kind === 'image'}
  <ImageEditor area={dialog.item.area} path={dialog.item.path} name={dialog.item.name} mtime={dialog.item.mtime} doc={dialog.item.docId || 0} onclose={() => (dialog = null)} ondone={pdfDone} />
{:else if dialog?.kind === 'pdfmerge'}
  <PdfMergeDialog area={dialog.place?.area ?? loc.area} dir={dialog.place?.dir ?? dir} items={dialog.list} onclose={() => (dialog = null)} ondone={pdfDone} />
{:else if dialog?.kind === 'acl'}
  <AclDialog area={dialog.area ?? area} path={dialog.path} onclose={() => (dialog = null)} />
{/if}


{#snippet selActions()}
  <SelectionBar label={t('files.selected', { n: selected.size })} onclear={() => (selected = new Set())}>
          {#if selectedItems.length === 1}
            <button data-prio="1" title={t('files.open')} onclick={() => open(selectedItems[0])}><Icon name="eye" size={16} /><span class="lbl">{t('files.open')}</span></button>
          {/if}
          {#if canDownloadSelection}
            <button data-prio="2" title={t('files.download')} onclick={downloadSelection}><Icon name="download" size={16} /><span class="lbl">{t('files.download')}</span></button>
          {/if}
          <!-- Ein Link gilt für genau einen Eintrag (Datei oder Ordner); bei mehreren lieber die
               Einträge in einen Ordner legen und den teilen. -->
          {#if inFolder && canManage && canShareLinks() && selectedItems.length === 1}
            <button data-prio="4" title={t('share.action')} onclick={() => (dialog = { kind: 'share', item: selectedItems[0] })}><Icon name="share" size={16} /><span class="lbl">{t('share.action')}</span></button>
          {/if}
          {#if inFolder && pdfOk && canWrite && selectedItems.length === 1 && !selectedItems[0].isDir && isPdf(selectedItems[0].name)}
            <button data-prio="4" title={t('pdf.edit')} onclick={() => (dialog = { kind: 'pdf', item: selectedItems[0] })}><Icon name="pages" size={16} /><span class="lbl">{t('pdf.edit')}</span></button>
          {/if}
          {#if inFolder && pdfOk && canWrite && selectedItems.length > 1 && selectedItems.every((x) => !x.isDir && isPdf(x.name))}
            <button data-prio="4" title={t('pdf.merge')} onclick={() => (dialog = { kind: 'pdfmerge', list: selectedItems })}><Icon name="merge" size={16} /><span class="lbl">{t('pdf.merge')}</span></button>
          {/if}
          {#if inFolder && comparePair(selectedItems)}
            <button data-prio="4" title={t('compare.action')} onclick={() => openCompare(comparePair(selectedItems))}><Icon name="diff" size={16} /><span class="lbl">{t('compare.action')}</span></button>
          {/if}
          {#if inFolder && canWrite}
            <button data-prio="5" title={t('archive.saveZip')} onclick={() => saveZip(selectedItems)}><Icon name="archive" size={16} /><span class="lbl">{t('archive.saveZip')}</span></button>
          {/if}
          {#if inFolder}
            <button data-prio="3" title={t('files.copy')} onclick={() => (dialog = { kind: 'move', list: selectedItems, copy: true })}><Icon name="copy" size={16} /><span class="lbl">{t('files.copy')}</span></button>
            {#if canWrite}
              <button data-prio="3" title={t('files.move')} onclick={() => (dialog = { kind: 'move', list: selectedItems, copy: false })}><Icon name="move" size={16} /><span class="lbl">{t('files.move')}</span></button>
              <button data-prio="2" title={t('files.delete')} onclick={() => remove(selectedItems)}><Icon name="trash" size={16} /><span class="lbl">{t('files.delete')}</span></button>
            {/if}
          {/if}
          <span class="sep"></span>
          <button data-prio="6" title={t('select.all')} onclick={selectAll}><Icon name="check-square" size={16} /><span class="lbl">{t('select.all')}</span></button>
          <button data-prio="6" title={t('select.invert')} onclick={invertSelection}><Icon name="invert" size={16} /><span class="lbl">{t('select.invert')}</span></button>
  </SelectionBar>
{/snippet}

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
    border-radius: var(--radius);
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
    cursor: pointer;
  }

  kbd {
    padding: 1px 7px;
    border: 1px solid var(--border);
    border-radius: 5px;
    font-family: inherit;
    font-size: 0.8rem;
  }

  /* Die Ablage füllt den Inhalt bis zum unteren Rand (siehe AppFrame .content); die Detailleiste
     richtet sich oben an der Leiste mit Brotkrumen aus. */
  .layout {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
    gap: 14px;
    align-items: stretch;
  }

  .main-col {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
    /* Reiterleiste (Werkbank) sitzt ohne Abstand auf der Liste. */
    --folder-tabs-gap: 10px;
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
    gap: 2px;
    padding: 6px 12px;
    color: var(--text-dim);
  }

  .inbox-pick {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text);
  }

  .crumb-ico {
    display: inline-flex;
    margin-right: 6px;
    color: var(--text);
  }

  .crumb {
    border: none;
    background: none;
    padding: 4px 6px;
    border-radius: 6px;
    color: var(--text);
    font-weight: 600;
  }

  .crumb:not(:disabled):hover {
    background: var(--surface-2);
  }

  .crumb:disabled {
    opacity: 1;
  }

  .crumb.drop {
    outline: 1px dashed var(--accent);
    background: var(--accent-soft);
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
    padding: 6px 18px 18px;
  }

  .pane.loading {
    opacity: 0.6;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 80px 16px;
    text-align: center;
  }

  .empty-text {
    padding: 16px 4px;
  }

  .hit {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    width: 100%;
    border: none;
    border-bottom: 1px solid var(--border);
    border-radius: 0;
    background: none;
    padding: 12px 4px;
    text-align: left;
    color: var(--text);
  }

  a.hit {
    text-decoration: none;
  }

  .hit-group {
    padding: 12px 4px 2px;
    font-size: 0.78rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .hit-text {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 2px;
  }

  .snippet {
    font-size: 0.88rem;
    color: var(--text-dim);
  }

  mark {
    background: none;
    color: var(--accent);
    font-weight: 600;
  }

  .small {
    font-size: 0.8rem;
  }

  .drop-hint {
    position: absolute;
    inset: 0;
    z-index: 5;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    border: 2px dashed var(--accent);
    border-radius: var(--radius-lg);
    background: color-mix(in srgb, var(--bg) 85%, transparent);
    color: var(--accent);
    pointer-events: none;
  }

  .fab {
    display: none;
  }

  .search-chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    padding: 4px 4px 10px;
  }

  .schip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 3px 6px 3px 9px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--surface-2);
    font-size: 0.82rem;
  }

  .schip.kind {
    padding-right: 9px;
    color: var(--text-dim);
  }

  .schip.kind.on {
    border-color: var(--accent);
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .chip-sep {
    width: 1px;
    height: 18px;
    margin: 0 2px;
    background: var(--border);
  }

  .schip.add {
    padding-right: 9px;
    color: var(--text-dim);
    cursor: pointer;
  }

  .schip.unknown {
    border-color: var(--danger, #e74c3c);
    color: var(--danger, #e74c3c);
  }

  .schip .plain {
    display: inline-flex;
    padding: 2px;
    border: none;
    background: none;
    color: inherit;
  }

  /* Zwei Fenster: beide Hälften gleich breit, darunter die Tastenleiste. */
  .dual {
    flex: 1;
    min-height: 240px;
    display: flex;
    gap: 10px;
  }

  /* Am Rechner füllt die Zwei-Fenster-Ansicht genau die verfügbare Höhe (AppFrame fitDesk):
     Brotkrumen-Leiste und Tastenleiste behalten ihre Höhe, die Hälften nehmen den Rest und rollen
     in sich, die Seite selbst rollt nicht. Vorher wuchs die Seite mit der längsten Liste, und die
     Tastenleiste lag erst nach dem Scrollen im Bild. */
  @media (min-width: 901px) {
    .dual-on .main-col,
    .dual-on .dual {
      min-height: 0;
    }

    .dual-on .dual-bar,
    .dual-on .fkeys {
      flex: none;
    }

    /* Detailleiste so hoch wie die Hälften statt eigener Höhe ab der Kopfleiste. */
    .dual-on :global(.details) {
      position: static;
      align-self: stretch;
      height: auto;
    }
  }

  .dual-title {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    padding: 0 4px;
  }

  .dual-bar .grow {
    flex: 1;
  }

  .fkeys {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    padding: 4px;
  }

  .fkeys button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    font-size: 0.85rem;
  }

  .fkeys button:hover {
    background: var(--surface-2);
  }

  .fkeys kbd {
    min-width: 22px;
    text-align: center;
    color: var(--accent);
    border-color: var(--accent);
  }

  @media (max-width: 900px) {
    .dual-toggle {
      display: none;
    }

    .new-desktop,
    kbd,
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
      padding: 4px 10px 90px;
    }

    .fab {
      display: block;
      position: fixed;
      right: 18px;
      /* Über der unteren Leiste und dem Player; --bottom-nav enthält schon den sicheren Rand. */
      bottom: calc(var(--player-space, 0px) + var(--bottom-nav, 0px) + 16px);
      z-index: 30;
    }

    .fab :global(.menu) {
      top: auto;
      bottom: calc(100% + 8px);
    }

    .fab-btn {
      display: grid;
      place-items: center;
      width: 58px;
      height: 58px;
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
