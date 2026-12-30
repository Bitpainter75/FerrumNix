<script>
  import DateInput from '../DateInput.svelte'
  import { imgready } from '../../lib/imgready.js'
  import { nearEnd } from '../../lib/paging.js'
  // Ansicht Dokumente: eine Tabelle über alle Dokumente, die das Konto sehen darf, mit Filtern
  // und Sortierung; im Eingangs-Modus (inbox gesetzt) stattdessen je Dokument eine Karte zum
  // Prüfen und Ablegen. Auf dem Handy werden die Zeilen zu Karten.
  import { onMount, tick, untrack } from 'svelte'
  import SelectBox from '../SelectBox.svelte'
  import SelectDot from '../SelectDot.svelte'
  import { offline, isMarked as offlineMarked, mark as offlineMark, unmark as offlineUnmark } from '../../lib/offlinestore.svelte.js'
  import { offlineView } from '../../lib/offline.js'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import SortMenu from '../SortMenu.svelte'
  import ToolMenu from '../ToolMenu.svelte'
  import { viewport } from '../../lib/viewport.svelte.js'
  import TagChips from './TagChips.svelte'
  import TagPicker from './TagPicker.svelte'
  import InboxCard from './InboxCard.svelte'
  import NoteMark from './NoteMark.svelte'
  import BulkDialog from './BulkDialog.svelte'
  import ShareDialog from '../files/ShareDialog.svelte'
  import { canShareLinks } from '../../lib/shares.js'
  import { canSendMail, mailDocsPath } from '../../lib/docmail.js'
  import { formatDateTime } from '../../lib/format.js'
  import { layoutOf, docsPrefKey, docsSortDefault, tileSizes, tileWidth } from '../../lib/storagepaths.js'
  import { loadPrefs, cachedPrefs, rememberPref } from '../../lib/viewprefs.js'
  import { sectionPrefFrom } from '../../lib/sectionviews.js'
  import { arrivals, dateRanges, rangeDates, hasDocFilters, withoutFilter } from '../../lib/docsearch.js'
  import { arrival, navigate } from '../../lib/router.svelte.js'
  import { forgetSection, keepSection, openSection } from '../../lib/sectionmemory.svelte.js'
  import { createView, updateView, deleteView, viewBody, stateOf, sameState } from '../../lib/docviews.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { listDocs, docTitle, formatDocDate, bulkDocs, docThumbUrl, docThumbSrcset, ocrReasonText, docFileUrl } from '../../lib/docs.js'
  import { docData, skippedTagSuggestions, settleSaves, ensureDocData, reloadInboxes, reloadViews, reloadFacets } from '../../lib/docstore.svelte.js'
  import { emptied } from '../../lib/docbulk.js'
  import { docsRoute, myInboxRoute, parentPath, thumbUrl, thumbSrcset, hasThumb, manageRoute } from '../../lib/files.js'
  import { sizesOf, edgeMax } from '../../lib/srcset.js'
  import { iconFor } from '../files/icons.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import SelectionBar from '../SelectionBar.svelte'
  import { setHeaderActions } from '../../lib/headerbar.svelte.js'
  import { coarsePointer, longpress } from '../files/press.js'
  import { dragSelection } from '../../lib/dragselect.js'
  import { finePointer } from '../files/dnd.js'
  import { startDocDrag, endDocDrag, setDocDropHandler, docDropAction } from '../../lib/docdrag.svelte.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { hasSection, nav } from '../../lib/navstate.svelte.js'
  import { inboxNav } from '../../lib/appnav.js'
  import { calendarLink } from '../../lib/calendar.js'
  import { nextInInbox, skipReasons, skipText } from '../../lib/inboxfiling.js'
  import { jumpKeys, navIndex, navKeys, rangeKeys, revealItem } from '../../lib/gridnav.js'

  // view: Nummer einer gespeicherten Ansicht; onview(id) öffnet eine (null: alle Dokumente).
  // presetTag, presetCorrespondent und presetType kommen aus der linken Leiste (Adresse mit tag=,
  // correspondent= bzw. type=) und setzen beim Öffnen genau diesen Filter.
  // onselection({docs, list, enabled, bulk}) meldet die Auswahl für die Detailleiste (Files.svelte);
  // bulk(mode) öffnet von dort den Dialog der Massenbearbeitung;
  // enabled ist falsch, wo nichts auswählbar ist (Eingang als Karten). details ist die Detailleiste
  // (lib/detailsheet.svelte.js).
  // ontools(besitzer, snippet): am Rechner ab 1100 px stehen die Werkzeuge (Aktualisieren,
  // Details, Ansichten, Darstellung, Sortieren) in der Leiste der Ablage und damit in der
  // Kopfleiste (Files.svelte zeigt das Snippet); darunter stehen sie hier über der Tabelle.
    let { me, areas, inbox = null, view = null, presetTag = null, presetCorrespondent = null, presetType = null, onopen, ongoto, onview, onselection, details, ontools = null, oneditdoc = null, editKind = null } = $props()

  const toolsOwner = {}
  $effect(() => {
    ontools?.(toolsOwner, viewport.wide ? docTools : null)
    return () => ontools?.(toolsOwner, null)
  })

  const pageSize = 200

  let status = $state('')
  let tagFilter = $state([])
  let correspondent = $state(0)
  let docType = $state(0)
  let query = $state('')
  // Zeitraum: '' (alle), thisYear, lastYear, last30 oder custom mit from und to.
  let range = $state('')
  let from = $state('')
  let to = $state('')
  // Nur Dubletten zeigen (Dokumente mit gleichem Inhalt wie ein vorhandenes).
  let duplicates = $state(false)
  // Nur Dokumente mit gescheiterter Texterkennung zeigen.
  let ocrFailed = $state(false)
  // Ankunft im Eingang: '' (alle), today, week, older.
  let arrived = $state('')
  // Darstellung: table oder tiles (Kacheln mit Vorschaubild); Kachelgröße je Browser.
  let layout = $state('table')
  let tileSize = $state(readTileSize())
  let failedThumbs = $state(new Set())
  // Breite der Kacheln für sizes: das Raster dehnt sie bis knapp zur doppelten Mindestbreite.
  let tileSizesAttr = $derived(sizesOf(`min(100vw, ${Math.round(tileWidth(tileSize) * 1.3)}px)`))
  // Massenbearbeitung: ausgewählte Dokumentnummern und der offene Dialog (Art der Aktion).
  let selected = $state(new Set())
  let bulkMode = $state(null)
  // Die Dokumente, für die Dialog oder Rückfrage aufging. Die Auswahl kann inzwischen eine andere sein
  // (Ablegen mehrerer wählt am Ende das nächste Dokument).
  let bulkTargets = $state.raw([])
  function openBulk(mode) {
    bulkTargets = selectedDocs
    bulkMode = mode
  }
  let bulkResult = $state('')
  // svelte-ignore state_referenced_locally
  let sort = $state(docsSortDefault(inbox).sort)
  let desc = $state(true)
  let items = $state([])
  let total = $state(0)
  let loading = $state(true)
  let error = $state('')
  let later = $state(new Set())
  let searchTimer

  let prefKey = $derived(docsPrefKey(inbox))
  let inboxInfo = $derived(inbox ? docData.inboxes.find((i) => i.id === inbox) : null)
  let visible = $derived(inbox ? items.filter((d) => !later.has(d.areaId + ':' + d.path)) : items)
  let correspondentName = $derived(Object.fromEntries(docData.correspondents.map((c) => [c.id, c.name])))
  let typeName = $derived(Object.fromEntries(docData.types.map((x) => [x.id, x.name])))
  // Kurzangabe unter dem Titel (Handy, Kacheln): Korrespondent, Typ, Datum.
  const metaLine = (d) => [correspondentName[d.correspondentId], typeName[d.docTypeId], formatDocDate(d.date)].filter(Boolean).join(', ')

  onMount(() => {
    ensureDocData()
    // Gemerkte Darstellung und Sortierung (viewprefs, Bereich 0, Schlüssel docs bzw.
    // docs:inbox); eine gespeicherte Ansicht bringt ihre eigene mit.
    loadPrefs(0).then((list) => {
      if (!view) applyPref(list, prefKey)
      prefsReady = true
    })
    // Andere Stellen (etwa der Betrachter nach dem Löschen) melden geänderte Dokumente: die
    // Liste neu laden, Filter und Darstellung bleiben (die Auswahl wird geleert).
    const changed = () => load(true)
    window.addEventListener('fnx-docs-changed', changed)
    // Die Detailleiste meldet ein gespeichertes Dokument: nur diesen Eintrag ersetzen, damit
    // Auswahl und Leiste stehen bleiben (ein Neuladen leerte die Auswahl).
    const updated = (e) => patchDoc(e.detail)
    window.addEventListener('fnx-doc-updated', updated)
    const filedHere = (e) => filedFromPanel(e.detail.id, e.detail.doc)
    window.addEventListener('fnx-doc-filed', filedHere)
    // Auf einen Korrespondenten, ein Schlagwort oder einen Typ der linken Leiste gezogene
    // Dokumente (die Auswahl) bekommen ihn über die Massenbearbeitung.
    const offDrop = setDocDropHandler((kind, id) => {
      const a = docDropAction(kind, id)
      if (a && selected.size) runBulk(a.action, a.fields)
    })
    return () => {
      offDrop()
      window.removeEventListener('fnx-docs-changed', changed)
      window.removeEventListener('fnx-doc-updated', updated)
      window.removeEventListener('fnx-doc-filed', filedHere)
    }
  })

  function patchDoc(d) {
    if (!d?.id) return
    const i = items.findIndex((x) => x.id === d.id)
    if (i < 0) return
    items[i] = { ...items[i], ...d }
    reloadFacets()
  }

  // applyPref übernimmt Darstellung und Sortierung des Schlüssels; ein ungültiger Wert (etwa die
  // frühere Platzhalter-Sortierung "name") fällt auf die Vorgabe zurück.
  function applyPref(list, key) {
    const entry = (list || []).find((e) => e.path === key)
    const p = sectionPrefFrom(list, key, docsSortDefault(key === docsPrefKey(true)))
    layout = layoutOf(null, entry)
    untrack(() => {
      if (p.sort !== sort) sort = p.sort
      if (p.desc !== desc) desc = p.desc
    })
  }

  function savePref() {
    if (!view) rememberPref(0, prefKey, { view: layout === 'tiles' ? 'grid' : 'list', sort, desc })
  }

  function readTileSize() {
    try {
      const v = localStorage.getItem('fnx-doc-tiles')
      return v in tileSizes ? v : 'medium'
    } catch {
      return 'medium'
    }
  }

  function setTileSize(v) {
    tileSize = v
    try {
      localStorage.setItem('fnx-doc-tiles', v)
    } catch {
      // ohne Speicher gilt die Wahl nur bis zum Neuladen
    }
  }

  // setLayout schaltet zwischen Tabelle und Kacheln. Ohne gespeicherte Ansicht wird die Wahl
  // gemerkt; in einer Ansicht gilt sie als Änderung, die sich mit "Ansicht aktualisieren"
  // speichern lässt.
  function setLayout(l) {
    layout = l
    savePref()
  }

  let currentView = $derived(view ? docData.views.find((v) => v.id === view) : null)

  // Womit die Liste beginnt, entscheidet begin() einmal je Adresse und je gezieltem Link: mit den
  // gemerkten Filtern (lib/sectionmemory.js), mit denen der gespeicherten Ansicht, mit dem Filter aus
  // der linken Leiste oder ganz ohne. Danach geänderte Filter bleiben stehen (und bieten in einer
  // Ansicht "Ansicht aktualisieren" an). Geladen wird erst, wenn feststeht, was gilt: Ansicht,
  // Sortierung und, bei gemerkten Nummern, die Listen dazu.
  let placed = $state.raw({ key: null, seq: -1 })
  let prefsReady = $state(!!cachedPrefs(0))
  let checkIds = $state(false)
  let placeKey = $derived([inbox || '', view || '', presetTag || '', presetCorrespondent || '', presetType || ''].join(':'))
  let ready = $derived(placed.key === placeKey && (view || prefsReady) && (!checkIds || docData.loaded))

  // setFilters setzt alle Filter; was st nicht nennt, ist leer.
  function setFilters(st = {}) {
    status = st.status || ''
    correspondent = st.correspondent || 0
    docType = st.type || 0
    tagFilter = [...(st.tags || [])]
    query = st.query || ''
    range = st.range || ''
    from = st.from || ''
    to = st.to || ''
    duplicates = !!st.duplicates
    ocrFailed = !!st.ocrFailed
    arrived = st.arrived || ''
  }

  function setOrder(st) {
    sort = st.sort
    desc = st.desc
    layout = st.layout
  }

  function begin(a) {
    const kept = openSection(slot)
    if (view) {
      if (kept?.sort) setOrder(kept)
      else if (currentView) setOrder(stateOf(currentView))
      else return // Ansichten noch nicht geladen, oder es gibt sie nicht mehr (unten)
      setFilters(kept?.sort ? { ...kept, query: kept.q } : stateOf(currentView))
    } else {
      setFilters(kept ? { ...kept, query: kept.q } : { tags: presetTag ? [presetTag] : [], correspondent: presetCorrespondent, type: presetType })
      applyPref(cachedPrefs(0), prefKey)
    }
    checkIds = tagFilter.length > 0 || !!correspondent || !!docType
    placed = { key: placeKey, seq: a.seq }
  }

  let slot = $derived(inbox ? 'inbox' : 'docs')
  $effect(() => {
    const a = arrival.current
    const key = placeKey
    currentView
    untrack(() => {
      const moved = placed.key !== key
      if (a.kind === 'keep' && placed.key !== null) {
        if (!moved) return
        placed = { key, seq: a.seq }
        if (!view) applyPref(cachedPrefs(0), prefKey)
      } else if (moved || (a.kind === 'link' && placed.seq !== a.seq)) begin(a)
    })
  })

  // Was es nicht mehr gibt, fällt weg: ein gelöschtes Schlagwort, ein Korrespondent, ein Typ, die
  // gespeicherte Ansicht selbst und ein Eingang, zu dem die Navigation zurückführte.
  $effect(() => {
    if (!docData.loaded || !checkIds) return
    untrack(() => {
      const has = (list, id) => id === withoutFilter || list.some((x) => x.id === id)
      if (!tagFilter.every((id) => has(docData.tags, id))) tagFilter = tagFilter.filter((id) => has(docData.tags, id))
      if (correspondent && !has(docData.correspondents, correspondent)) correspondent = 0
      if (docType && !has(docData.types, docType)) docType = 0
      checkIds = false
    })
  })
  $effect(() => {
    if (!docData.loaded || offline.active) return
    const gone = view ? !docData.views.some((v) => v.id === view) : inbox && arrival.current.kind === 'menu' && !docData.inboxes.some((i) => i.id === inbox)
    if (!gone) return
    untrack(() => {
      forgetSection(slot)
      navigate(inbox && (nav.layout.inbox || nav.layout.bottom.includes(inboxNav)) ? myInboxRoute : docsRoute(), { replace: true })
    })
  })

  keepSection(() => (placed.key === placeKey ? slot : ''), () => ({
    path: docsRoute(inbox, view, { tag: presetTag, correspondent: presetCorrespondent, type: presetType }),
    state: {
      correspondent,
      type: docType,
      tags: tagFilter,
      q: query,
      ...(inbox ? { arrived } : { status, range, from, to, duplicates, ocrFailed, ...(view ? { sort, desc, layout } : { sort: '', desc: false, layout: '' }) }),
    },
  }))

  let inboxFiltersSet = $derived(!!correspondent || !!docType || tagFilter.length > 0 || !!query.trim() || !!arrived)
  let filtersSet = $derived(hasDocFilters({ status, correspondent, type: docType, tags: tagFilter, query, range, from, to, duplicates, ocrFailed }))

  // clearFilters setzt alle Filter auf einmal zurück. Kam der Filter aus der linken Leiste oder aus
  // einer gespeicherten Ansicht, geht es zurück auf die schlichte Adresse.
  function clearFilters() {
    setFilters()
    if (view || presetTag || presetCorrespondent || presetType) navigate('/m/files/docs', { keep: true })
  }

  let tableState = $derived({ status, correspondent, type: docType, tags: tagFilter, query, range, from, to, sort, desc, duplicates, ocrFailed, layout })
  let dirty = $derived(!!currentView && !sameState(currentView, tableState))

  async function saveAsView() {
    const name = await askText(t('docviews.name'), currentView ? currentView.name + ' 2' : '')
    if (!name?.trim()) return
    try {
      const created = await createView({ name: name.trim(), ...viewBody(tableState) })
      await reloadViews()
      navigate(docsRoute(null, created.id), { keep: true })
    } catch (err) {
      error = errorText(err)
    }
  }

  async function updateCurrent() {
    try {
      await updateView(currentView.id, viewBody(tableState))
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function renameCurrent() {
    const name = await askText(t('docviews.name'), currentView.name)
    if (!name?.trim()) return
    try {
      await updateView(currentView.id, { name: name.trim() })
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function deleteCurrent() {
    if (!(await askConfirm(t('docviews.confirmDelete', { name: currentView.name })))) return
    try {
      await deleteView(currentView.id)
      await reloadViews()
      onview?.(null)
    } catch (err) {
      error = errorText(err)
    }
  }

  let viewItems = $derived([
    ...(currentView
      ? [
          { section: currentView.name },
          ...(dirty ? [{ icon: 'check', label: t('docviews.update'), action: updateCurrent }] : []),
          { icon: 'edit', label: t('docviews.rename'), action: renameCurrent },
          { icon: 'trash', label: t('docviews.delete'), danger: true, action: deleteCurrent },
          { divider: true },
        ]
      : []),
    { icon: 'plus', label: currentView ? t('docviews.saveAsNew') : t('docviews.save'), action: saveAsView },
    ...(docData.views.length ? [{ icon: 'sort', label: t('docviews.manage'), action: () => navigate(manageRoute('views')) }] : []),
    ...(currentView && offline.supported
      ? [{ icon: 'download', label: offlineMarked(viewOffline(currentView)) ? t('offline.unmark') : t('offline.markView'), action: toggleViewOffline }]
      : []),
  ])

  // Offline lesen: eine gespeicherte Ansicht samt ihren Dokumenten (bis 200) auf dem Gerät.
  const viewOffline = (v) => ({ kind: 'view', viewId: v.id, name: v.name })
  async function toggleViewOffline() {
    const it = viewOffline(currentView)
    if (offlineMarked(it)) await offlineUnmark(it)
    else await offlineMark(it)
  }

  // Ausgewählte Dokumente offline verfügbar machen.
  async function bulkOffline() {
    for (const d of items.filter((x) => selected.has(x.id))) {
      await offlineMark({ kind: 'doc', area: d.areaId, path: d.path, docId: d.id, mtime: d.mtime, size: d.size, name: d.title || d.path.split('/').pop() })
    }
    selected = new Set()
  }

  // Neu laden, sobald sich Eingang oder ein Filter ändert.
  $effect(() => {
    inbox
    status
    tagFilter
    correspondent
    docType
    range
    from
    to
    sort
    desc
    duplicates
    ocrFailed
    arrived
    placed
    if (ready) untrack(() => load(true))
  })

  // keep: Auswahl nach dem Neuladen behalten (nach dem Zuweisen von Angaben an mehrere
  // Dokumente, Patrick, 2026-12-10), soweit die Dokumente noch in der Liste stehen.
  // Antworten älterer Abfragen gelten nicht mehr (run).
  let run = 0
  async function load(reset, keep = false) {
    const prev = keep ? selected : null
    const n = ++run
    loading = true
    error = ''
    // Die Meldung einer Massenbearbeitung gilt nur bis zum nächsten Laden (Filter, Sortierung).
    if (reset) bulkResult = ''
    try {
      // Im Eingang gelten nur die Filter, die er zeigt (Korrespondent, Typ, Schlagworte, Ankunft, Suche;
      // Patrick, 2026-12-10: etwa erst die Dokumente eines Korrespondenten ablegen).
      const f = inbox
        ? { tag: tagFilter, correspondent, type: docType, q: query.trim(), arrived }
        : { tag: tagFilter, correspondent, type: docType, q: query.trim(), range, from, to, duplicates, ocrFailed }
      const params = {
        status: inbox ? 'inbox' : status,
        inbox: inbox || undefined,
        tag: f.tag || [],
        correspondent: f.correspondent || undefined,
        type: f.type || undefined,
        q: f.q || '',
        range: f.range && f.range !== 'custom' ? f.range : undefined,
        from: f.range === 'custom' && f.from ? f.from : undefined,
        to: f.range === 'custom' && f.to ? f.to : undefined,
        duplicates: f.duplicates ? 1 : undefined,
        ocr: f.ocrFailed ? 'failed' : undefined,
        arrived: f.arrived || undefined,
        sort,
        desc,
        limit: pageSize,
        offset: reset ? 0 : items.length,
      }
      const res = await listDocs(params)
      // Beim Behalten der Auswahl so weit nachladen, wie die Liste schon reichte: sonst fielen
      // gewählte Dokumente hinter der ersten Seite aus der Auswahl.
      let next = res.items
      while (prev?.size && next.length < Math.min(items.length, res.total)) {
        const more = await listDocs({ ...params, offset: next.length })
        if (!more.items.length) break
        next = [...next, ...more.items]
      }
      if (n !== run) return
      items = reset ? next : [...items, ...next]
      total = res.total
      if (reset) {
        later = new Set()
        selected = prev ? new Set(items.filter((d) => prev.has(d.id)).map((d) => d.id)) : new Set()
        // Zahlen der linken Leiste mitziehen (Angaben können sich inzwischen geändert haben).
        reloadFacets()
      }
    } catch (err) {
      // Ohne Netz: eine offline gespeicherte Ansicht zeigt ihren letzten Stand.
      const stored = currentView && reset ? await offlineView(currentView.id).catch(() => null) : null
      if (n !== run) return
      if (stored) {
        items = stored.items || []
        total = stored.total || items.length
        error = ''
      } else {
        error = errorText(err)
        if (reset) items = []
      }
    } finally {
      if (n === run) loading = false
    }
  }

  function onSearch() {
    clearTimeout(searchTimer)
    searchTimer = setTimeout(() => load(true), 300)
  }

  function setSort(key) {
    if (sort === key) desc = !desc
    else {
      sort = key
      desc = key === 'date' || key === 'added'
    }
    savePref()
  }

  function filed(doc) {
    items = items.filter((d) => !(d.path === doc.path && d.areaId === doc.areaId) && d !== doc)
    total = Math.max(0, total - 1)
    reloadInboxes()
    load(true)
  }

  // Aus der Detailleiste abgelegt: das nächste Dokument im Eingang wählen, damit man ihn
  // nacheinander abarbeitet. Ohne Neuladen, so bleiben Filter und Lage der Liste.
  async function filedFromPanel(id, doc) {
    const next = nextInInbox(items, id)
    const gone = !!inbox || status === 'inbox'
    if (gone) {
      items = items.filter((d) => d.id !== id)
      total = Math.max(0, total - 1)
      reloadFacets()
    } else {
      patchDoc({ ...doc, id })
    }
    selected = new Set(next ? [next.id] : gone ? [] : [id])
    anchor = next?.id ?? null
    navId = anchor ?? navId
    bulkResult = ''
    reloadInboxes()
    await showDoc(next)
  }

  async function showDoc(d) {
    await tick()
    if (d) document.querySelector(`[data-doc-key="${d.id}"]`)?.scrollIntoView({ block: 'nearest' })
  }

  // Ausgewählte Dokumente ablegen (Detailleiste und Dialog). Was liegen bleibt, bleibt gewählt und
  // steht mit Grund über der Liste; sonst ist bei offener Detailleiste das nächste an der Reihe.
  async function fileMany(fields, list = selectedDocs) {
    bulkMode = null
    error = ''
    const docs = list.filter((d) => d.status === 'inbox')
    if (!docs.length) return
    await settleSaves()
    let res
    try {
      res = await bulkDocs(docs.map((d) => d.id), 'file', fields)
    } catch (err) {
      // Bei einer großen Auswahl kann ein Teil schon abgelegt sein.
      await load(true, true)
      error = errorText(err)
      return
    }
    const rest = res.errors.filter((e) => e.error !== 'not_in_inbox' && e.error !== 'not_found')
    const left = new Set(rest.map((e) => e.id))
    const done = docs.filter((d) => !left.has(d.id)).map((d) => d.id)
    const gone = !!inbox || status === 'inbox'
    let next = left.size || !details.on ? null : nextInInbox(items, done)
    selected = left.size ? left : new Set(next ? [next.id] : [])
    if (gone) {
      items = items.filter((d) => !done.includes(d.id))
      total = Math.max(0, total - done.length)
    }
    // Ohne festen Filter "Im Eingang" bleiben sie in der Liste und brauchen ihren neuen Stand; war
    // fast alles Geladene dabei, kommt der Rest des Eingangs nach.
    if (!gone || (items.length < total && items.length < 50)) {
      await load(true, true)
      if (gone && details.on && !selected.size) {
        next = items.find((d) => d.id && d.status === 'inbox') || null
        if (next) selected = new Set([next.id])
      }
    }
    anchor = next?.id ?? null
    navId = anchor ?? navId
    const titles = new Map(docs.map((d) => [d.id, docTitle(d)]))
    bulkResult = [t('docbulk.filed', { n: res.done }), ...skipReasons(rest, (id) => titles.get(id)).map((r) => skipText(r, t) + '.')].join(' ')
    reloadFacets()
    reloadViews()
    reloadInboxes()
    await showDoc(next)
  }

  function place(d) {
    const a = areas.find((x) => x.id === d.areaId)
    const name = a?.own ? t('files.myFiles') : a?.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : d.areaName
    const dir = parentPath(d.path)
    return dir ? name + ' / ' + dir : name
  }

  // --- Massenbearbeitung ---

  let allSelected = $derived(items.length > 0 && items.every((d) => selected.has(d.id)))

  function toggle(d) {
    details.picked()
    const next = new Set(selected)
    next.has(d.id) ? next.delete(d.id) : next.add(d.id)
    selected = next
    anchor = d.id
  }

  // Klick wählt aus (Strg/Befehl ergänzt, Umschalt bis hierher), Doppelklick öffnet. Auf
  // Geräten ohne Maus öffnet ein Tipp, solange nichts ausgewählt ist.
  let anchor = null
  let selectedDocs = $derived(items.filter((d) => d.id && selected.has(d.id)))
  // Link teilen (genau ein Dokument mit Recht Bearbeiten) und Per Mail senden (Postfach mit SMTP).
  let sharing = $state(null)
  let canMail = $state(false)
  canSendMail().then((ok) => (canMail = ok))

  function clickDoc(e, d, list) {
    navId = d.id || navId
    if (coarsePointer() && selected.size === 0) {
      onopen?.(d, list)
      return
    }
    if (!d.id) return
    details.picked()
    const next = new Set(selected)
    if (e.shiftKey && anchor !== null) {
      const ids = list.filter((x) => x.id).map((x) => x.id)
      const a = ids.indexOf(anchor)
      const b = ids.indexOf(d.id)
      if (a >= 0 && b >= 0) for (const id of ids.slice(Math.min(a, b), Math.max(a, b) + 1)) next.add(id)
    } else if (e.ctrlKey || e.metaKey || coarsePointer()) {
      next.has(d.id) ? next.delete(d.id) : next.add(d.id)
      anchor = d.id
    } else {
      next.clear()
      next.add(d.id)
      anchor = d.id
    }
    selected = next
  }

  // Pfeiltasten in Tabelle und Kacheln wie in der Ablage (lib/gridnav.js): der Eintrag wird
  // gewählt und bekommt den Fokus, Bild auf und ab gehen um eine Seite, Umschalt wählt einen Bereich, Strg bewegt nur den Fokus, Enter
  // öffnet bei genau einem gewählten Dokument. Nicht in Feldern, Dialogen und Menüs.
  let navId = null
  function docKey(e) {
    const el = e.target
    const tag = el?.tagName
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el?.isContentEditable) return
    if (document.querySelector('[role="dialog"], [role="menu"]')) return
    if (e.key === 'Enter' && selectedDocs.length === 1 && !el?.closest?.('button:not([data-doc-key]), a')) {
      e.preventDefault()
      onopen?.(selectedDocs[0], items)
      return
    }
    if (!navKeys.includes(e.key) || e.altKey) return
    if ((e.key === 'PageUp' || e.key === 'PageDown') && (e.ctrlKey || e.metaKey)) return
    const els = [...document.querySelectorAll('[data-doc-key]')]
    if (!els.length) return
    const ids = els.map((x) => Number(x.dataset.docKey))
    const focused = Number(document.activeElement?.dataset?.docKey)
    const cur = ids.includes(focused) ? focused : ids.includes(navId) ? navId : ids.includes(anchor) && selected.has(anchor) ? anchor : null
    if (jumpKeys.includes(e.key) && cur === null) return
    const j = navIndex(els, ids.indexOf(cur), e.key)
    if (j < 0) return
    e.preventDefault()
    const id = ids[j]
    navId = id
    if (e.shiftKey) {
      if (!ids.includes(anchor)) anchor = cur ?? id
      selected = new Set(rangeKeys(ids, anchor, id))
    } else if (!(e.ctrlKey || e.metaKey)) {
      selected = new Set([id])
      anchor = id
    }
    els[j].focus({ preventScroll: true })
    revealItem(els, j)
  }

  // Auswahl an die Detailleiste melden; ohne Auswahlmöglichkeit (Eingang als Karten) keine Leiste.
  $effect(() => {
    onselection?.({ docs: selectedDocs, list: items, enabled: !inbox || layout === 'tiles', tiles: layout === 'tiles', bulk: openBulk, file: (fields) => fileMany(fields) })
  })
  $effect(() => () => onselection?.(null))

  $effect(() => {
    setHeaderActions('docs', selected.size > 0 ? selActions : null)
    return () => setHeaderActions('docs', null)
  })

  function toggleAll() {
    selected = allSelected ? new Set() : new Set(items.filter((d) => d.id).map((d) => d.id))
  }

  async function runBulk(action, fields = {}, list = selectedDocs) {
    bulkMode = null
    const cleared = action === 'changeTags' && !fields.addTagIds.length ? emptied(list, fields.removeTagIds) : []
    try {
      const res = await bulkDocs(list.map((d) => d.id), action, fields)
      for (const id of cleared) skippedTagSuggestions.add(id)
      let msg = res.errors?.length
        ? t('docbulk.partial', { done: res.done, failed: res.errors.length })
        : t('docbulk.done', { n: res.done })
      // Nachziehen nach Speicherpfad, das nicht ging (etwa ohne Schreibrecht im Ziel).
      if (res.warnings?.length) msg += ' ' + t('storage.refileWarnings', { n: res.warnings.length })
      reloadFacets()
      reloadViews()
      const removes = action === 'delete'
      if (removes || action === 'reprocess' || action === 'recognize') reloadInboxes()
      // Nach dem Zuweisen bleibt die Auswahl, damit weitere Angaben an dieselben Dokumente gehen.
      await load(true, !removes)
      bulkResult = msg
    } catch (err) {
      error = errorText(err)
    }
  }

  // Ziehen (nur mit Maus): ein nicht gewähltes Dokument wird allein gewählt, sonst geht die ganze
  // Auswahl mit.
  // Mit Strg oder Umschalt kommt es zur Auswahl dazu (lib/dragselect.js).
  const canDrag = finePointer()
  function dragDoc(e, d) {
    if (!d.id) {
      e.preventDefault()
      return
    }
    if (!selected.has(d.id)) {
      selected = dragSelection(e, selected, d.id) || new Set([d.id])
      anchor = d.id
    }
    startDocDrag(e, [...selected])
  }

  async function bulkDelete() {
    const list = selectedDocs
    if (!(await askConfirm(t('docbulk.confirmDelete', { n: list.length })))) return
    runBulk('delete', {}, list)
  }

  // Kontextmenü (Rechtsklick, auf dem Handy langes Drücken) mit denselben Aktionen wie
  // Auswahlleiste und Detailleiste. Ein nicht gewähltes Dokument wird zuvor allein gewählt
  // (langes Drücken ergänzt die Auswahl wie in der Ablage).
  let ctx = $state(null)
  function contextDoc(e, d) {
    if (!d.id) return
    e.preventDefault()
    if (!selected.has(d.id)) {
      selected = new Set([d.id])
      anchor = d.id
    }
    ctx = { x: e.clientX, y: e.clientY, doc: d }
  }
  function longpressDoc(d) {
    if (!d.id) return
    if (!selected.has(d.id)) selected = new Set([...selected, d.id])
    ctx = { x: null, y: null, doc: d }
  }
  function ctxItems(d) {
    const one = selectedDocs.length <= 1
    const out = []
    if (one) {
      out.push({ icon: 'eye', label: t('files.open'), action: () => onopen?.(d, items) })
      out.push({ icon: 'download', label: t('files.download'), href: docFileUrl(d.id, true) })
      out.push({ icon: 'folder', label: t('files.showInFolder'), action: () => showInFolder(d.areaId, d.path) })
      if (hasSection('calendar')) out.push({ icon: 'calendar', label: t('calendar.fromDocument'), action: () => navigate(calendarLink({ doc: { area: d.areaId, path: d.path } })) })
      const ek = editKind?.(d)
      if (ek) out.push({ icon: ek === 'pdf' ? 'pages' : 'crop', label: t(ek === 'pdf' ? 'pdf.edit' : 'image.edit'), action: () => oneditdoc?.(d) })
      out.push({ divider: true })
    }
    if (anyInbox) out.push({ icon: 'check', label: t('docbulk.file'), action: () => openBulk('file') })
    out.push({ icon: 'tag', label: t('docbulk.addTags'), action: () => openBulk('changeTags') })
    out.push({ icon: 'users', label: t('docbulk.correspondent'), action: () => openBulk('setCorrespondent') })
    if (docData.types.length) out.push({ icon: 'file', label: t('docbulk.docType'), action: () => openBulk('setDocType') })
    out.push({ icon: 'calendar', label: t('docbulk.date'), action: () => openBulk('setDate') })
    if (docData.storagePaths.length) out.push({ icon: 'folder', label: t('docbulk.storagePath'), action: () => openBulk('setStoragePath') })
    if (anyReprocess) out.push({ icon: 'refresh', label: t('docbulk.reprocess'), action: () => runBulk('reprocess') })
    if (anyWaiting) out.push({ icon: 'scan', label: t('docbulk.recognize'), action: () => runBulk('recognize') })
    out.push({ divider: true })
    if (one && canShareLinks() && (d.level || 0) >= 2) out.push({ icon: 'share', label: t('share.action'), action: () => (sharing = d) })
    if (canMail) out.push({ icon: 'mail', label: t('docmail.send'), action: () => navigate(mailDocsPath(selectedDocs.map((x) => x.id))) })
    if (offline.supported) out.push({ icon: 'download', label: t('offline.mark'), action: bulkOffline })
    out.push({ divider: true })
    out.push({ icon: 'trash', label: t('docbulk.delete'), danger: true, action: bulkDelete })
    return out.filter((it, i, a) => !(it.divider && (i === 0 || a[i - 1].divider)))
  }

  // Ablegen nur, wenn eine Auswahl ein Dokument im Eingang hat, das keine Dublette ist.
  let anyInbox = $derived(items.some((d) => selected.has(d.id) && d.status === 'inbox' && !d.duplicateOf))
  // Erneut verarbeiten: Dokumente im Eingang und abgelegte mit gescheiterter Texterkennung.
  let anyReprocess = $derived(items.some((d) => selected.has(d.id) && (d.status === 'inbox' || d.ocr === 'failed')))
  // Text erkennen: Bilder im Eingang, die mit der Texterkennung warten (cfg.docs.ocrImages).
  let anyWaiting = $derived(items.some((d) => selected.has(d.id) && d.status === 'inbox' && d.ocr === 'waiting'))

  // Kacheln: ein Klick öffnet, das Kästchen wählt aus (wie in der Tabelle).
  function thumbFailed(d) {
    failedThumbs = new Set(failedThumbs).add(d.areaId + ':' + d.path)
  }

  const sortKeys = ['title', 'correspondent', 'date']
  const sortLabel = (id) => (id === 'added' ? t('docdetails.added') : t('docs.col.' + id))
  let sortFields = $derived((inbox ? ['added', 'date', 'title', 'correspondent'] : [...sortKeys, 'added']).map((id) => ({ id, label: sortLabel(id) })))
  // Nach Ankunft sortiert oder gefiltert: ihre Zeit zeigen, sonst versteht man die Reihenfolge nicht.
  let showAdded = $derived(sort === 'added' || (!!inbox && !!arrived))
  const addedText = (d) => (d.addedAt ? formatDateTime(d.addedAt * 1000) : '')

  // Menü Ansicht: Tabelle (im Eingang Karten) oder Kacheln, bei Kacheln dazu die Größe.
  let layoutItems = $derived([
    { icon: 'list', label: inbox ? t('docs.layoutCards') : t('docs.layoutTable'), active: layout === 'table', action: () => setLayout('table') },
    { icon: 'grid', label: t('docs.layoutTiles'), active: layout === 'tiles', action: () => setLayout('tiles') },
    ...(layout === 'tiles'
      ? [{ section: t('docs.tileSize') }, ...Object.keys(tileSizes).map((k) => ({ label: t('docs.tileSize.' + k), active: tileSize === k, action: () => setTileSize(k) }))]
      : []),
  ])
</script>

<svelte:window onkeydown={docKey} />

<!-- Werkzeuge in derselben Gestalt wie in der Ablage: [Aktualisieren | Details] und
     [Ansichten | Ansicht | Sortieren] als Werkzeuggruppen (.tool-group in lib/theme.css). -->
{#snippet docTools()}
  <div class="tool-group card">
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={() => load(true)}><Icon name="refresh" size={18} /></button>
    {#if !details.sheet && (!inbox || layout === 'tiles')}
      <button class="details-btn" class:on={details.on} aria-pressed={details.on} title={t('files.details')} onclick={details.toggle}><Icon name="info" size={18} /></button>
    {/if}
  </div>
  <div class="tool-group card">
    {#if !inbox}
      <Menu items={viewItems} align="right" label={t('docviews.title')}>
        {#snippet trigger()}<span class="tool-trigger views-btn" class:on={!!currentView} title={dirty ? t('docviews.changed') : t('docviews.title')}><Icon name="filter" size={18} /><span class="lbl">{t('docviews.title')}</span>{#if dirty}<span class="dot"></span>{/if}</span>{/snippet}
      </Menu>
    {/if}
    <ToolMenu icon={layout === 'tiles' ? 'grid' : 'list'} label={t('files.view')} items={layoutItems} />
    <SortMenu fields={sortFields} key={sort} {desc} onpick={setSort} />
  </div>
{/snippet}

<div class="docs">
  <div class="top">
    <div class="filters">
      {#if !inbox}
        <select bind:value={status} aria-label={t('docs.status')}>
          <option value="">{t('docs.statusAll')}</option>
          <option value="inbox">{t('docs.statusInbox')}</option>
          <option value="filed">{t('docs.statusFiled')}</option>
        </select>
        <select bind:value={correspondent} aria-label={t('docs.correspondent')}>
          <option value={0}>{t('docs.allCorrespondents')}</option>
          <option value={withoutFilter}>{t('docs.withoutCorrespondent')}</option>
          {#each docData.correspondents as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
        {#if docData.types.length}
          <select bind:value={docType} aria-label={t('doctypes.type')}>
            <option value={0}>{t('doctypes.all')}</option>
            <option value={withoutFilter}>{t('doctypes.without')}</option>
            {#each docData.types as x (x.id)}<option value={x.id}>{x.name}</option>{/each}
          </select>
        {/if}
        <div class="tagfilter"><TagPicker without value={tagFilter} onchange={(ids) => (tagFilter = ids)} /></div>
        <select bind:value={range} aria-label={t('docs.range')} title={range && range !== 'custom' ? Object.values(rangeDates(range)).join(' - ') : ''}>
          <option value="">{t('docs.rangeAll')}</option>
          {#each dateRanges as r (r)}<option value={r}>{t('docs.range.' + r)}</option>{/each}
          <option value="custom">{t('docs.rangeCustom')}</option>
        </select>
        {#if range === 'custom'}
          <span class="dates">
            <DateInput value={from} onchange={(v) => (from = v)} aria-label={t('docs.rangeFrom')} title={t('docs.rangeFrom')} />
            <DateInput value={to} onchange={(v) => (to = v)} aria-label={t('docs.rangeTo')} title={t('docs.rangeTo')} />
          </span>
        {/if}
        <input class="q" type="search" bind:value={query} oninput={onSearch} placeholder={t('docs.search')} aria-label={t('docs.search')} />
        <label class="dupfilter"><input type="checkbox" bind:checked={duplicates} /> {t('docs.duplicates')}</label>
        <label class="dupfilter"><input type="checkbox" bind:checked={ocrFailed} /> {t('docs.ocrFailedFilter')}</label>
        {#if filtersSet}
          <button class="clearfilters" onclick={clearFilters} title={t('docs.clearFilters')}><Icon name="close" size={16} /><span>{t('docs.clearFilters')}</span></button>
        {/if}
      {:else}
        <select bind:value={correspondent} aria-label={t('docs.correspondent')}>
          <option value={0}>{t('docs.allCorrespondents')}</option>
          <option value={withoutFilter}>{t('docs.withoutCorrespondent')}</option>
          {#each docData.correspondents as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
        {#if docData.types.length}
          <select bind:value={docType} aria-label={t('doctypes.type')}>
            <option value={0}>{t('doctypes.all')}</option>
            <option value={withoutFilter}>{t('doctypes.without')}</option>
            {#each docData.types as x (x.id)}<option value={x.id}>{x.name}</option>{/each}
          </select>
        {/if}
        <div class="tagfilter"><TagPicker without value={tagFilter} onchange={(ids) => (tagFilter = ids)} /></div>
        <select bind:value={arrived} aria-label={t('docs.arrival')}>
          <option value="">{t('docs.arrivalAll')}</option>
          {#each arrivals as a (a)}<option value={a}>{t('docs.arrival.' + a)}</option>{/each}
        </select>
        <input class="q" type="search" bind:value={query} oninput={onSearch} placeholder={t('docs.search')} aria-label={t('docs.search')} />
        {#if inboxFiltersSet}
          <button class="clearfilters" onclick={clearFilters} title={t('docs.clearFilters')}><Icon name="close" size={16} /><span>{t('docs.clearFilters')}</span></button>
        {/if}
      {/if}
    </div>
    {#if !viewport.wide}{@render docTools()}{/if}
  </div>

  {#if error}<p class="error">{error}</p>{/if}
  {#if bulkResult}<p class="dim result" role="status">{bulkResult}</p>{/if}

  {#if inbox}
    {#if !loading && visible.length === 0}
      <div class="empty dim">
        <Icon name="check" size={44} />
        <p>{inboxFiltersSet ? t('docs.inboxNoMatch') : t('docs.inboxEmpty')}</p>
        {#if inboxFiltersSet}<button onclick={clearFilters}><Icon name="close" size={16} /> {t('docs.clearFilters')}</button>{:else if inboxInfo}<button onclick={() => ongoto?.(inboxInfo.areaId, inboxInfo.path)}><Icon name="folder" size={16} /> {t('docs.openInboxFolder')}</button>{/if}
      </div>
    {/if}
    {#if layout === 'tiles'}
      {@render tiles(visible)}
    {:else}
    <div class="cards">
      {#each visible as d (d.areaId + ':' + d.path)}
        <InboxCard
          doc={d}
          {areas}
          isAdmin={me?.isAdmin}
          added={showAdded ? addedText(d) : ''}
          onfiled={() => filed(d)}
          onopen={(doc) => onopen?.(doc, visible)}
          onopenother={(o) => onopen?.(o, [o])}
          onlater={(doc) => (later = new Set(later).add(doc.areaId + ':' + doc.path))}
          onchanged={() => load(true)}
        />
      {/each}
    </div>
    {/if}
    {#if items.length < total}
      <div class="more" use:nearEnd={{ onmore: () => !loading && load(false), key: items.length, enabled: !loading }}><button disabled={loading} onclick={() => load(false)}>{t('docs.loadMore', { n: total - items.length })}</button></div>
    {/if}
  {:else}
    {#if !loading && items.length === 0}
      <div class="empty dim">
        <Icon name="file-text" size={44} />
        <p>{filtersSet ? t('docs.noMatch') : t('docs.empty')}</p>
        {#if filtersSet}<button onclick={clearFilters}><Icon name="close" size={16} /> {t('docs.clearFilters')}</button>{/if}
      </div>
    {:else if layout === 'tiles'}
      {@render tiles(items)}
      {#if items.length < total}
        <div class="more" use:nearEnd={{ onmore: () => !loading && load(false), key: items.length, enabled: !loading }}><button disabled={loading} onclick={() => load(false)}>{t('docs.loadMore', { n: total - items.length })}</button></div>
      {/if}
    {:else}
      <!-- Neben der Detailleiste wird die Fläche schmaler: die Tabelle rollt dann seitlich in
           ihrer Karte, statt über deren Rand zu ragen. -->
      <div class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th class="sel"><input type="checkbox" checked={allSelected} onchange={toggleAll} aria-label={t('docbulk.selectAll')} /></th>
            {#each sortKeys as key (key)}
              <th class={key}>
                <button class="sorter" class:on={sort === key} onclick={() => setSort(key)}>
                  {t('docs.col.' + key)}
                  {#if sort === key}<Icon name={desc ? 'chevron-down' : 'chevron-right'} size={14} />{/if}
                </button>
              </th>
            {/each}
            {#if showAdded}<th class="date"><button class="sorter on" onclick={() => setSort('added')}>{sortLabel('added')}<Icon name={desc ? 'chevron-down' : 'chevron-right'} size={14} /></button></th>{/if}
            {#if docData.types.length}<th class="doctype">{t('doctypes.type')}</th>{/if}
            <th>{t('docs.tags')}</th>
            <th class="where">{t('files.location')}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {#each items as d (d.areaId + ':' + d.path)}
            <tr tabindex="-1" draggable={canDrag && !!d.id} ondragstart={(e) => dragDoc(e, d)} ondragend={endDocDrag} data-doc-key={d.id || undefined} onclick={(e) => clickDoc(e, d, items)} ondblclick={() => onopen?.(d, items)} oncontextmenu={(e) => contextDoc(e, d)} use:longpress={() => longpressDoc(d)} class:picked={selected.has(d.id)}>
              <td class="sel">
                {#if d.id}<SelectBox checked={selected.has(d.id)} label={t('docbulk.select', { name: docTitle(d) })} onpick={(e) => (e.shiftKey && anchor !== null ? clickDoc(e, d, items) : toggle(d))} />{/if}
              </td>
              <td class="title">
                <span class="t">{docTitle(d)}</span>
                {#if d.status === 'inbox'}<span class="badge">{t('docs.statusInbox')}</span>{/if}
                {#if d.duplicateOf}<span class="badge dup" title={t('docs.duplicateOf', { name: d.duplicateOf.title || d.duplicateOf.path })}>{t('docs.duplicate')}</span>{/if}
                {#if d.ocr === 'failed'}<span class="badge dup" title={ocrReasonText(d, t) || t('docs.ocrFailed')}>{t('docs.ocrFailedShort')}</span>{/if}
                <NoteMark note={d.note} />
                <span class="m dim">{metaLine(d)}{#if showAdded && d.addedAt}{' '}({sortLabel('added')} {addedText(d)}){/if}</span>
              </td>
              <td class="correspondent">{correspondentName[d.correspondentId] ?? ''}</td>
              <td class="date">{formatDocDate(d.date)}</td>
              {#if showAdded}<td class="date">{addedText(d)}</td>{/if}
              {#if docData.types.length}<td class="doctype">{typeName[d.docTypeId] ?? ''}</td>{/if}
              <td class="tags"><div class="chips"><TagChips ids={d.tagIds} small /></div></td>
              <td class="where dim">{place(d)}</td>
              <td class="go">
                <button class="plain" title={t('files.showInFolder')} onclick={(e) => { e.stopPropagation(); showInFolder(d.areaId, d.path) }}>
                  <Icon name="folder" size={16} />
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
      </div>
      {#if items.length < total}
        <div class="more" use:nearEnd={{ onmore: () => !loading && load(false), key: items.length, enabled: !loading }}><button disabled={loading} onclick={() => load(false)}>{t('docs.loadMore', { n: total - items.length })}</button></div>
      {/if}
    {/if}
  {/if}
</div>

{#snippet selActions()}
  <SelectionBar label={t('docbulk.selected', { n: selected.size })} onclear={() => (selected = new Set())}>
    {#if selectedDocs.length === 1}
      <button data-prio="1" title={t('files.open')} onclick={() => onopen?.(selectedDocs[0], items)}><Icon name="eye" size={16} /><span class="lbl">{t('files.open')}</span></button>
    {/if}
    {#if details.sheet && selectedDocs.length}<button data-prio="1" class:on={details.on} title={t('files.details')} onclick={details.toggle}><Icon name="info" size={16} /><span class="lbl">{t('files.details')}</span></button>{/if}
    <button data-prio="2" title={t('docbulk.addTags')} onclick={() => openBulk('changeTags')}><Icon name="tag" size={16} /><span class="lbl">{t('docbulk.addTags')}</span></button>
    <button data-prio="2" title={t('docbulk.correspondent')} onclick={() => openBulk('setCorrespondent')}><Icon name="users" size={16} /><span class="lbl">{t('docbulk.correspondent')}</span></button>
    {#if docData.types.length}<button data-prio="3" title={t('docbulk.docType')} onclick={() => openBulk('setDocType')}><Icon name="file" size={16} /><span class="lbl">{t('docbulk.docType')}</span></button>{/if}
    <button data-prio="3" title={t('docbulk.date')} onclick={() => openBulk('setDate')}><Icon name="calendar" size={16} /><span class="lbl">{t('docbulk.date')}</span></button>
    {#if docData.storagePaths.length}<button data-prio="4" title={t('docbulk.storagePath')} onclick={() => openBulk('setStoragePath')}><Icon name="folder" size={16} /><span class="lbl">{t('docbulk.storagePath')}</span></button>{/if}
    {#if anyInbox}<button data-prio="1" title={t('docbulk.file')} onclick={() => openBulk('file')}><Icon name="check" size={16} /><span class="lbl">{t('docbulk.file')}</span></button>{/if}
    {#if anyReprocess}<button data-prio="5" title={t('docbulk.reprocessHint')} onclick={() => runBulk('reprocess')}><Icon name="refresh" size={16} /><span class="lbl">{t('docbulk.reprocess')}</span></button>{/if}
    {#if anyWaiting}<button data-prio="4" title={t('docs.recognizeHint')} onclick={() => runBulk('recognize')}><Icon name="scan" size={16} /><span class="lbl">{t('docbulk.recognize')}</span></button>{/if}
    {#if selectedDocs.length === 1 && canShareLinks() && (selectedDocs[0].level || 0) >= 2}<button data-prio="3" title={t('share.action')} onclick={() => (sharing = selectedDocs[0])}><Icon name="share" size={16} /><span class="lbl">{t('share.action')}</span></button>{/if}
    {#if canMail && selectedDocs.length}<button data-prio="3" title={t('docmail.send')} onclick={() => navigate(mailDocsPath(selectedDocs.map((d) => d.id)))}><Icon name="mail" size={16} /><span class="lbl">{t('docmail.send')}</span></button>{/if}
    {#if offline.supported}<button data-prio="5" title={t('offline.mark')} onclick={bulkOffline}><Icon name="download" size={16} /><span class="lbl">{t('offline.mark')}</span></button>{/if}
    <button data-prio="2" class="danger-text" title={t('docbulk.delete')} onclick={bulkDelete}><Icon name="trash" size={16} /><span class="lbl">{t('docbulk.delete')}</span></button>
    <span class="sep"></span>
    <button data-prio="6" title={t('select.all')} onclick={toggleAll}><Icon name="check-square" size={16} /><span class="lbl">{t('select.all')}</span></button>
  </SelectionBar>
{/snippet}

{#snippet tiles(list)}
  <div class="tiles" style="--tile: {tileWidth(tileSize)}px">
    {#each list as d (d.areaId + ':' + d.path)}
      <div class="tile card sel-host" class:picked={selected.has(d.id)} role="group" draggable={canDrag && !!d.id} ondragstart={(e) => dragDoc(e, d)} ondragend={endDocDrag} oncontextmenu={(e) => contextDoc(e, d)} use:longpress={() => longpressDoc(d)}>
        <button class="thumb" data-doc-key={d.id || undefined} onclick={(e) => clickDoc(e, d, list)} ondblclick={() => onopen?.(d, list)} title={docTitle(d)}>
          {#if hasThumb(d.path) && !failedThumbs.has(d.areaId + ':' + d.path)}
            {#if d.id}
              <img draggable="false" use:imgready src={docThumbUrl(d.id, 512, d.mtime)} srcset={docThumbSrcset(d.id, d.mtime, { aspect: 0.71, max: edgeMax(offline.active) })} sizes={tileSizesAttr} alt="" loading="lazy" onerror={() => thumbFailed(d)} />
            {:else}
              <img draggable="false" use:imgready src={thumbUrl(d.areaId, d.path, 512)} srcset={thumbSrcset(d.areaId, d.path, 0, { aspect: 0.71, max: edgeMax(offline.active) })} sizes={tileSizesAttr} alt="" loading="lazy" onerror={() => thumbFailed(d)} />
            {/if}
          {:else}
            <Icon name={iconFor(d.path.split('/').pop())} size={48} />
          {/if}
          <span class="badges">
            {#if d.status === 'inbox' && !inbox}<span class="badge">{t('docs.statusInbox')}</span>{/if}
            {#if d.duplicateOf}<span class="badge dup">{t('docs.duplicate')}</span>{/if}
            {#if d.ocr === 'failed'}<span class="badge dup" title={ocrReasonText(d, t) || t('docs.ocrFailed')}>{t('docs.ocrFailedShort')}</span>{/if}
          </span>
        </button>
        {#if d.id}
          <SelectDot on={selected.has(d.id)} visible={selected.size > 0} label={t('docbulk.select', { name: docTitle(d) })} onclick={() => toggle(d)} style="top: 13px; right: 13px" />
        {/if}
        <button class="info" onclick={(e) => clickDoc(e, d, list)} ondblclick={() => onopen?.(d, list)}>
          <span class="t">{docTitle(d)}</span>
          <span class="m dim">{metaLine(d)}{#if d.note}{' '}<NoteMark note={d.note} />{/if}</span>
          {#if showAdded && d.addedAt}<span class="added dim" title={t('docdetails.added')}><Icon name="clock" size={13} />{addedText(d)}</span>{/if}
        </button>
        {#if d.tagIds?.length}<div class="chips"><TagChips ids={d.tagIds} small /></div>{/if}
      </div>
    {/each}
  </div>
{/snippet}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.x === null ? docTitle(ctx.doc) : ''} items={ctxItems(ctx.doc)} onclose={() => (ctx = null)} />
{/if}

{#if sharing}
  <ShareDialog docId={sharing.id} name={docTitle(sharing)} onclose={() => (sharing = null)} />
{/if}

{#if bulkMode}
  <BulkDialog mode={bulkMode} docs={bulkTargets} {areas} onclose={() => (bulkMode = null)} onapply={(fields) => (bulkMode === 'file' ? fileMany(fields, bulkTargets) : runBulk(bulkMode, fields, bulkTargets))} />
{/if}

<style>
  .docs {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-top: 10px;
  }

  .top {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }

  .clearfilters {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-radius: 999px;
    border-color: var(--accent);
    color: var(--text);
  }

  .filters {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .filters select {
    max-width: 200px;
  }

  .tagfilter {
    flex: 1;
    min-width: 180px;
    max-width: 320px;
  }

  .q {
    flex: 1;
    min-width: 160px;
    max-width: 280px;
    margin: 0;
    padding: 8px 10px;
  }

  .intro {
    margin: 4px 0;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 70px 16px;
    text-align: center;
  }

  .empty button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .cards {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .table-wrap {
    min-width: 0;
    overflow-x: auto;
  }

  /* Am Rechner bricht der Titel nicht Wort für Wort um, wenn die Detailleiste Platz nimmt;
     die Tabelle rollt dann lieber seitlich. */
  @media (min-width: 901px) {
    td.title {
      min-width: 220px;
    }
  }

  .table {
    width: 100%;
    border-collapse: collapse;
  }

  th {
    padding: 6px 8px;
    color: var(--text-dim);
    font-size: 0.82rem;
    font-weight: 500;
    text-align: left;
    border-bottom: 1px solid var(--border);
  }

  .sorter {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 0;
    border: none;
    background: none;
    color: inherit;
    font: inherit;
  }

  .sorter.on {
    color: var(--accent);
  }

  td {
    padding: 9px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  /* Klick wählt, Doppelklick öffnet: kein Markieren von Text beim Doppelklick. */
  tbody tr {
    cursor: default;
    user-select: none;
  }

  tbody tr:hover {
    background: var(--surface-2);
  }

  td.title .t {
    font-weight: 600;
  }

  td.title .m {
    display: none;
    font-size: 0.8rem;
  }

  .badge {
    margin-left: 6px;
    padding: 1px 7px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.72rem;
    font-weight: 600;
  }

  td.date,
  td.correspondent,
  td.doctype {
    white-space: nowrap;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  td.where {
    font-size: 0.85rem;
    max-width: 260px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .plain {
    display: inline-flex;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .more {
    display: flex;
    justify-content: center;
  }

  @media (max-width: 900px) {
    /* Werkzeuge in eigener Reihe über den Filtern, sonst drückten sie das erste Feld zusammen. */
    .top {
      flex-wrap: wrap;
    }

    .filters {
      order: 2;
      flex-basis: 100%;
    }

    .filters select,
    .q,
    .tagfilter {
      /* Nie breiter als die Reihe: sonst bestimmt der längste Name (Korrespondent, Typ) die
         Breite des Auswahlfelds, und es ragt über den Rand (Patrick, 2026-12-10). */
      max-width: 100%;
      min-width: 0;
      flex: 1 1 140px;
    }

    /* Felder und Knöpfe der Leiste auf dem Handy einheitlich so hoch wie die übrigen Leisten
       (--bar-h); vorher 36 bis 42 px je nach Element. */
    .filters select,
    .q {
      height: var(--bar-h, 44px);
      padding-top: 0;
      padding-bottom: 0;
    }

    .tagfilter :global(.field) {
      min-height: var(--bar-h, 44px);
    }

    thead,
    td.correspondent,
    td.date,
    td.doctype,
    td.where {
      display: none;
    }

    .table,
    tbody,
    tr {
      display: block;
    }

    tr {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      padding: 10px 4px;
      border-bottom: 1px solid var(--border);
    }

    td {
      padding: 0;
      border: none;
    }

    td.title {
      display: flex;
      flex-direction: column;
      gap: 2px;
    }

    td.title .m {
      display: block;
    }

    /* Kennzeichen so breit wie ihr Text, nicht über die ganze Zeile gezogen. */
    td.title .badge {
      align-self: flex-start;
      margin-left: 0;
    }

    td.tags {
      grid-column: 1 / -1;
      grid-row: 2;
      padding-top: 6px;
    }

    td.go {
      grid-column: 2;
      grid-row: 1;
    }

    td.tags {
      grid-column: 1;
    }

    td.sel {
      grid-column: 2;
      grid-row: 2;
      justify-self: end;
      padding-top: 6px;
    }
  }

  .views-btn {
    position: relative;
  }

  .dates {
    display: inline-flex;
    gap: 6px;
  }

  .dates :global(input) {
    width: auto;
    margin: 0;
    padding: 7px 8px;
  }

  .result {
    margin: 0;
  }

  th.sel,
  td.sel {
    width: 32px;
  }

  /* Die ganze Zelle gehört zum Kästchen. */
  td.sel {
    position: relative;
    --sel-area: 0;
    --sel-area-width: auto;
  }

  @media (max-width: 900px) {
    td.sel {
      --sel-area: 0 -4px -10px -20px;
    }
  }

  tbody tr:focus {
    outline: none;
  }

  tbody tr:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }

  tbody tr.picked {
    background: var(--accent-soft);
  }

  .views-btn .dot {
    position: absolute;
    top: 4px;
    right: 4px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--accent);
  }
  .badge.dup {
    background: color-mix(in srgb, var(--danger, #e74c3c) 18%, transparent);
    color: var(--danger, #e74c3c);
  }

  .dupfilter {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--text);
    white-space: nowrap;
  }

  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(var(--tile), 100%), 1fr));
    gap: 14px;
  }

  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
    padding: 8px;
  }

  .tile.picked {
    outline: 2px solid var(--accent);
  }

  .tile .thumb {
    position: relative;
    display: grid;
    place-items: center;
    aspect-ratio: 3 / 4;
    padding: 0;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface-2);
    color: var(--text-dim);
  }

  .tile .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: top;
  }

  .tile .badges {
    position: absolute;
    left: 6px;
    bottom: 6px;
    display: flex;
    gap: 4px;
  }

  .tile .badges .badge {
    margin: 0;
    background: var(--surface);
  }

  .added {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
    font-size: 0.8rem;
    white-space: nowrap;
  }

  .tile .info {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    min-width: 0;
  }

  .tile .info .t {
    width: 100%;
    overflow: hidden;
    font-weight: 600;
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .tile .info .m {
    font-size: 0.8rem;
  }

  .tile .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
</style>
