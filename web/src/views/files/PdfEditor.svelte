<script>
  // Seiten einer PDF bearbeiten: drehen, löschen, umsortieren
  // (Ziehen oder Pfeilknöpfe), duplizieren, Leerseiten, Seiten aus anderen PDF und Bildern der
  // Ablage einfügen, zuschneiden (auch weiße Ränder automatisch), in Hälften teilen, ungerade
  // und gerade tauschen, umkehren, beidseitige Scans verzahnen, Metadaten, Export als Bilder.
  // Jeder Schritt landet im Verlauf (Rückgängig und Wiederholen bis zum Speichern). Gespeichert
  // wird als neue Datei (Vorgabe) oder anstelle des Originals; dessen alte Fassung geht dann in
  // den Papierkorb. Ohne pikepdf auf dem Server bleiben die einfachen Werkzeuge (qpdf).
  import { onMount, untrack } from 'svelte'
  import Dialog from './Dialog.svelte'
  import MoveDialog from './MoveDialog.svelte'
  import PdfCropDialog from './PdfCropDialog.svelte'
  import Menu from '../Menu.svelte'
  import Icon from '../Icon.svelte'
  import { get } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { thumbUrl } from '../../lib/files.js'
  import { rangeFill } from '../../lib/range.js'
  import {
    pdfInfo, editPdf, buildPdf, exportPdf, autocrop, pdfPageUrl, pdfTools, newPages, nextId, pagesBody, buildPages, needsKit,
    moveItem, rotateBy, segments, selectedPages, changed, stem, isPdf, historyNew, historyPush, historyUndo, historyRedo,
    parseRange, selectBy, reversePages, swapPairs, interleave, halves, clipStyle,
  } from '../../lib/pdf.js'

  // doc: Nummer eines Dokuments (Sicht Dokumente); dann gilt für die geöffnete Datei das Recht am
  // Dokument statt des Ordnerrechts (asDoc). ondone(paths): das Dokument ist gespeichert, der
  // Editor schließt; onstored(paths): neue Dateien daneben (Auswahl, Teile, Bilder), er bleibt offen.
  let { area, path, name, mtime = 0, doc = 0, onclose, ondone, onstored } = $props()

  const A4 = { w: 595, h: 842 }
  const imageExt = /\.(jpe?g|png|tiff?|webp|gif|bmp)$/i
  const ZOOM_KEY = 'fnx-pdf-zoom'

  function loadZoom() {
    try {
      const v = Number(localStorage.getItem(ZOOM_KEY))
      if (v >= 100 && v <= 360) return v
    } catch {
      // ohne Speicher: Vorgabe
    }
    return 150
  }

  // sources[0] ist die geöffnete Datei; eingefügte Dateien kommen dazu. Die Angaben der Datei
  // gelten bewusst nur einmal beim Öffnen.
  let sources = $state(untrack(() => [{ area, path, name, kind: 'pdf', mtime }]))
  let hist = $state(historyNew({ pages: [], marks: [] }))
  let selected = $state(new Set())
  let sizes = $state({})
  let tools = $state({ available: false, preview: false, kit: false, raster: false })
  let loading = $state(true)
  let busy = $state(false)
  let error = $state('')
  let notice = $state('')
  // Bei Dokumenten ersetzt Speichern die Datei: das Dokument behält so seine Angaben.
  let mode = $state(untrack(() => (doc ? 'replace' : 'new')))
  let newName = $state('')
  let zoom = $state(loadZoom())
  let dragId = $state(null)
  let overId = $state(null)
  let meta = $state({ title: '', author: '', subject: '', keywords: '' })
  let metaOrig = $state({ title: '', author: '', subject: '', keywords: '' })
  let areas = $state([])
  let picking = $state(false)
  let cropFor = $state(null)
  let exportOpen = $state(false)
  let exportFormat = $state('png')
  let exportDpi = $state(150)
  let exportPick = $state(false)
  let metaOpen = $state(false)
  let metaDraft = $state({ title: '', author: '', subject: '', keywords: '' })

  let pages = $derived(hist.present.pages)
  let marks = $derived(new Set(hist.present.marks))
  let visible = $derived(pages.filter((p) => !p.deleted))
  let visibleCount = $derived(visible.length)
  let parts = $derived(segments(pages, marks).length)
  let metaDirty = $derived(['title', 'author', 'subject', 'keywords'].some((k) => meta[k] !== metaOrig[k]))
  let dirty = $derived(changed(pages) || metaDirty)
  let canUndo = $derived(hist.past.length > 0)
  let canRedo = $derived(hist.future.length > 0)
  let kit = $derived(tools.kit)
  let selList = $derived(selectedPages(pages, selected))

  onMount(async () => {
    newName = t('pdf.editedName', { name: stem(name) })
    try {
      tools = await pdfTools()
      const info = await pdfInfo(area, path, doc)
      if (info.sizes) rememberSizes(0, info.sizes)
      if (info.meta) {
        meta = { ...metaDraft, ...info.meta }
        metaOrig = { ...meta }
      }
      hist = historyNew({ pages: newPages(info.pages), marks: [] })
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  })

  function rememberSizes(src, list) {
    const next = { ...sizes }
    list.forEach((s, i) => (next[src + ':' + (i + 1)] = s))
    sizes = next
  }

  // commit legt einen neuen Stand in den Verlauf.
  function commit(nextPages, nextMarks = marks) {
    hist = historyPush(hist, { pages: nextPages, marks: [...nextMarks] })
  }

  function undo() {
    hist = historyUndo(hist)
  }

  function redo() {
    hist = historyRedo(hist)
  }

  function onkey(e) {
    const tag = e.target?.tagName
    if (tag === 'INPUT' || tag === 'TEXTAREA' || picking || cropFor || exportOpen || metaOpen) return
    if (!(e.ctrlKey || e.metaKey)) return
    const k = e.key.toLowerCase()
    if (k === 'z' && !e.shiftKey) {
      e.preventDefault()
      undo()
    } else if ((k === 'z' && e.shiftKey) || k === 'y') {
      e.preventDefault()
      redo()
    } else if (k === 'a') {
      e.preventDefault()
      selected = selectBy(pages, 'all')
    }
  }

  function setZoom(v) {
    zoom = Number(v)
    try {
      localStorage.setItem(ZOOM_KEY, String(zoom))
    } catch {
      // nicht gemerkt
    }
  }

  // --- Seiten ---

  function mapPages(ids, fn) {
    if (!ids.size) return
    commit(pages.map((p) => (ids.has(p.id) ? fn({ ...p }) : p)))
  }

  const one = (id) => new Set([id])
  const targets = (id) => (id != null ? one(id) : new Set(selected))

  function rotate(id, delta) {
    mapPages(targets(id), (p) => ({ ...p, rotate: rotateBy(p.rotate, delta) }))
  }

  function toggleDelete(id) {
    mapPages(one(id), (p) => ({ ...p, deleted: !p.deleted }))
  }

  function deleteSelected() {
    mapPages(new Set(selected), (p) => ({ ...p, deleted: true }))
    selected = new Set()
  }

  function shift(id, delta) {
    const i = pages.findIndex((p) => p.id === id)
    commit(moveItem(pages, i, i + delta))
  }

  // insertAfter fügt neue Seiten hinter der Seite mit Kennung id ein (null: am Ende).
  function insertAfter(id, newOnes) {
    const i = id == null ? pages.length - 1 : pages.findIndex((p) => p.id === id)
    const out = pages.slice()
    out.splice(i + 1, 0, ...newOnes)
    commit(out)
  }

  function duplicate(id) {
    let next = nextId(pages)
    const ids = targets(id)
    const out = []
    for (const p of pages) {
      out.push(p)
      if (ids.has(p.id) && !p.deleted) out.push({ ...p, id: next++ })
    }
    commit(out)
  }

  // Größe einer Seite, wie sie angezeigt wird (für Leerseiten in passender Größe).
  function shownSize(p) {
    if (!p) return A4
    const s = p.blank || sizes[(p.src || 0) + ':' + p.n] || A4
    return p.rotate === 90 || p.rotate === 270 ? { w: s.h, h: s.w } : s
  }

  function blank(id, before) {
    const ref = pages.find((p) => p.id === id) || visible[visible.length - 1]
    const s = shownSize(ref)
    const page = { id: nextId(pages), src: 0, n: 0, rotate: 0, crop: null, blank: { w: Math.round(s.w), h: Math.round(s.h) }, deleted: false }
    if (before) {
      const i = pages.findIndex((p) => p.id === ref?.id)
      const out = pages.slice()
      out.splice(Math.max(0, i), 0, page)
      commit(out)
    } else insertAfter(ref?.id ?? null, [page])
  }

  function split(id, vertical) {
    const ids = targets(id)
    let next = nextId(pages)
    const out = []
    for (const p of pages) {
      if (!ids.has(p.id) || p.deleted || p.blank) {
        out.push(p)
        continue
      }
      const [a, b] = halves(p, vertical)
      out.push({ ...p, crop: a }, { ...p, id: next++, crop: b })
    }
    commit(out)
  }

  function toggleMark(id) {
    const s = new Set(marks)
    s.has(id) ? s.delete(id) : s.add(id)
    commit(pages, s)
  }

  function toggleSelect(id, e) {
    const s = new Set(selected)
    if (e?.shiftKey && selected.size) {
      // Bereich von der zuletzt gewählten Seite bis hierher.
      const ids = visible.map((p) => p.id)
      const last = ids.findIndex((x) => selected.has(x))
      const here = ids.indexOf(id)
      const [a, b] = last < here ? [last, here] : [here, last]
      ids.slice(a, b + 1).forEach((x) => s.add(x))
    } else s.has(id) ? s.delete(id) : s.add(id)
    selected = s
  }

  async function selectRange() {
    const text = await askText(t('pdf.rangePrompt'), '1-' + visibleCount)
    if (text == null) return
    const set = parseRange(text, visibleCount)
    if (!set) {
      error = t('pdf.rangeInvalid')
      return
    }
    error = ''
    selected = new Set(visible.filter((_, i) => set.has(i)).map((p) => p.id))
  }

  // Ziehen mit der Maus: die gezogene Seite landet an der Stelle der Seite, über der sie
  // losgelassen wird.
  function dragstart(e, id) {
    dragId = id
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', String(id))
  }

  function dragover(e, id) {
    if (dragId === null) return
    e.preventDefault()
    overId = id
  }

  function drop(e, id) {
    e.preventDefault()
    if (dragId !== null && dragId !== id) {
      const from = pages.findIndex((p) => p.id === dragId)
      const to = pages.findIndex((p) => p.id === id)
      commit(moveItem(pages, from, to))
    }
    dragId = null
    overId = null
  }

  // --- Einfügen aus anderen Dateien ---

  async function openPicker() {
    if (!areas.length) areas = await get('/m/files/areas').catch(() => [])
    picking = true
  }

  async function picked(pArea, pPath, pName) {
    picking = false
    error = ''
    const kind = isPdf(pName) ? 'pdf' : 'image'
    try {
      const info = kind === 'pdf' ? await pdfInfo(pArea, pPath) : null
      const count = info ? info.pages : 1
      // Nummer erst nach dem Warten: inzwischen kann eine andere Datei dazugekommen sein.
      const src = sources.length
      if (info?.sizes) rememberSizes(src, info.sizes)
      sources = [...sources, { area: pArea, path: pPath, name: pName, kind, mtime: 0 }]
      const after = selList.length ? selList[selList.length - 1].id : null
      insertAfter(after, newPages(count, src, nextId(pages)))
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Zuschneiden ---

  function cropTarget(id) {
    const p = pages.find((x) => x.id === (id ?? selList[0]?.id))
    if (p && !p.blank) cropFor = p
  }

  async function suggestCrop() {
    const s = sources[cropFor.src || 0]
    if (s.kind !== 'pdf') return null
    const res = await autocrop(s.area, s.path, cropFor.n, doc)
    return res.crop
  }

  function applyCrop(crop, all) {
    const full = crop.x0 <= 0 && crop.y0 <= 0 && crop.x1 >= 1 && crop.y1 >= 1
    const ids = all && selected.size > 1 ? new Set(selected) : one(cropFor.id)
    mapPages(ids, (p) => (p.blank ? p : { ...p, crop: full ? null : crop }))
    cropFor = null
  }

  // --- Vorschau ---

  function previewFor(p, size = 256) {
    const s = sources[p.src || 0]
    if (s.kind === 'image') return thumbUrl(s.area, s.path, size, s.mtime)
    return tools.preview ? pdfPageUrl(s.area, s.path, p.n, size, s.mtime, (p.src || 0) === 0 ? doc : 0) : ''
  }

  function labelFor(p) {
    if (p.blank) return t('pdf.blankPage')
    if ((p.src || 0) === 0) return t('pdf.page', { n: p.n })
    const s = sources[p.src]
    return s.kind === 'image' ? s.name : t('pdf.pageOf', { n: p.n, name: stem(s.name) })
  }

  // --- Speichern ---

  function sourcesBody() {
    return sources.map((s) => ({ area: s.area, path: s.path }))
  }

  function stored(paths) {
    if (!paths.length) return
    const more = paths.length > 1 ? ` (+${paths.length - 1})` : ''
    notice = t('pdf.stored', { name: paths[0].split('/').pop() + more })
    onstored?.(paths)
  }

  // whole: das ganze Dokument gespeichert. Sonst bleiben Änderungen und Verlauf im Editor.
  async function run(list, whole = false) {
    busy = true
    error = ''
    notice = ''
    const paths = []
    try {
      for (const job of list) {
        let res
        if (kit) {
          res = await buildPdf({ sources: sourcesBody(), pages: buildPages(job.pages), meta: job.meta ?? null, target: job.target }, doc)
        } else {
          const body = { area, path, pages: pagesBody(job.pages), mode: job.target.mode }
          if (job.target.name) body.name = job.target.name
          res = await editPdf(body, doc)
        }
        paths.push(res.path)
      }
      if (whole) {
        hist = historyNew(hist.present)
        ondone?.(paths)
      } else stored(paths)
    } catch (err) {
      stored(paths)
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  function save() {
    if (!visibleCount) {
      error = t('pdf.allDeleted')
      return
    }
    const target = mode === 'new' ? { mode: 'new', name: newName.trim() } : { mode: 'replace' }
    run([{ pages, target, meta: metaDirty ? { ...meta } : null }], true)
  }

  function saveSelection() {
    if (!selList.length) return
    run([{ pages: selList, target: { mode: 'new', name: t('pdf.selectionName', { name: stem(name) }) } }])
  }

  function splitFile(every) {
    const segs = segments(pages, marks, every)
    if (segs.length < 2) return
    run(segs.map((seg, i) => ({ pages: seg, target: { mode: 'new', name: t('pdf.partName', { name: stem(name), n: i + 1 }) } })))
  }

  async function close() {
    if (dirty && !(await askConfirm(t('pdf.discard'), { danger: true, okLabel: t('pdf.discardOk') }))) return
    onclose?.()
  }

  // --- Export als Bilder ---

  async function startExport() {
    if (!areas.length) areas = await get('/m/files/areas').catch(() => [])
    exportPick = true
  }

  async function doExport(toArea, toDir) {
    exportPick = false
    const list = selList.length ? selList : visible
    const labels = list.map((p) => visible.indexOf(p) + 1)
    busy = true
    error = ''
    notice = ''
    try {
      const res = await exportPdf(
        {
          sources: sourcesBody(),
          pages: buildPages(list),
          format: exportFormat,
          dpi: Number(exportDpi),
          labels,
          target: { area: toArea, dir: toDir },
        },
        doc,
      )
      exportOpen = false
      stored(res.paths || [])
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  function openMeta() {
    metaDraft = { ...meta }
    metaOpen = true
  }

  // --- Menüs ---

  let selectItems = $derived([
    { icon: 'check', label: t('pdf.selAll'), action: () => (selected = selectBy(pages, 'all')) },
    { label: t('pdf.selNone'), action: () => (selected = new Set()) },
    { label: t('pdf.selOdd'), action: () => (selected = selectBy(pages, 'odd')) },
    { label: t('pdf.selEven'), action: () => (selected = selectBy(pages, 'even')) },
    { label: t('pdf.selInvert'), action: () => (selected = selectBy(pages, 'invert', selected)) },
    { label: t('pdf.selRange'), action: selectRange },
  ])

  let arrangeItems = $derived([
    { label: t('pdf.reverse'), action: () => commit(reversePages(pages)) },
    { label: t('pdf.swapPairs'), action: () => commit(swapPairs(pages)) },
    { label: t('pdf.interleave'), action: () => commit(interleave(pages)) },
  ])

  let insertItems = $derived([
    ...(kit
      ? [
          { icon: 'file', label: t('pdf.insertFile'), action: openPicker },
          { label: t('pdf.blankBefore'), action: () => blank(selList[0]?.id ?? visible[0]?.id, true) },
          { label: t('pdf.blankAfter'), action: () => blank(selList[selList.length - 1]?.id ?? null, false) },
        ]
      : []),
    { icon: 'pages', label: t('pdf.duplicate'), action: () => duplicate(selList.length ? null : visible[visible.length - 1]?.id) },
  ])

  function pageItems(p) {
    const items = [
      { icon: 'pages', label: t('pdf.duplicate'), action: () => duplicate(p.id) },
      { icon: 'rotate-left', label: t('pdf.rotateLeft'), action: () => rotate(p.id, -90) },
      { icon: 'rotate-right', label: t('pdf.rotateRight'), action: () => rotate(p.id, 90) },
    ]
    if (kit) {
      items.push({ label: t('pdf.blankBefore'), action: () => blank(p.id, true) })
      items.push({ label: t('pdf.blankAfter'), action: () => blank(p.id, false) })
      if (!p.blank) {
        items.push({ divider: true })
        items.push({ icon: 'scissors', label: t('pdf.crop'), action: () => cropTarget(p.id) })
        items.push({ label: t('pdf.halvesVertical'), action: () => split(p.id, true) })
        items.push({ label: t('pdf.halvesHorizontal'), action: () => split(p.id, false) })
      }
    }
    items.push({ divider: true })
    items.push({ icon: 'trash', label: t('pdf.delete'), danger: true, action: () => toggleDelete(p.id) })
    return items
  }
</script>

<svelte:window onkeydown={onkey} />

<Dialog title={t('pdf.title', { name })} onclose={close} large>
  {#if loading}
    <p class="dim">{t('pdf.loading')}</p>
  {:else if pages.length}
    <div class="bar">
      <button onclick={undo} disabled={!canUndo} title={t('pdf.undo')} aria-label={t('pdf.undo')}><Icon name="undo" size={16} /></button>
      <button onclick={redo} disabled={!canRedo} title={t('pdf.redo')} aria-label={t('pdf.redo')}><Icon name="redo" size={16} /></button>
      <Menu items={selectItems} header={t('pdf.selectMenu')} label={t('pdf.selectMenu')}>
        {#snippet trigger()}<span class="btn"><Icon name="check" size={16} /> {t('pdf.selectMenu')}</span>{/snippet}
      </Menu>
      <Menu items={arrangeItems} header={t('pdf.arrangeMenu')} label={t('pdf.arrangeMenu')}>
        {#snippet trigger()}<span class="btn"><Icon name="pages" size={16} /> {t('pdf.arrangeMenu')}</span>{/snippet}
      </Menu>
      <Menu items={insertItems} header={t('pdf.insertMenu')} label={t('pdf.insertMenu')}>
        {#snippet trigger()}<span class="btn"><Icon name="plus" size={16} /> {t('pdf.insertMenu')}</span>{/snippet}
      </Menu>
      {#if kit}
        <button onclick={openMeta}><Icon name="info" size={16} /> {t('pdf.meta')}{#if metaDirty}<span class="dot"></span>{/if}</button>
        {#if tools.raster}<button onclick={() => (exportOpen = true)}><Icon name="download" size={16} /> {t('pdf.exportImages')}</button>{/if}
      {/if}
      <span class="grow"></span>
      <label class="zoom" title={t('pdf.zoom')}>
        <Icon name="search" size={16} />
        <input type="range" min="100" max="360" step="10" value={zoom} style:--pct-n={rangeFill(zoom, 100, 360)} oninput={(e) => setZoom(e.currentTarget.value)} aria-label={t('pdf.zoom')} />
      </label>
    </div>

    <div class="bar sub">
      <span class="dim">{t('pdf.pages', { n: visibleCount })}{selected.size ? ' / ' + t('pdf.selected', { n: selected.size }) : ''}</span>
      <span class="grow"></span>
      {#if selected.size}
        <button onclick={() => rotate(null, -90)} title={t('pdf.rotateLeft')} aria-label={t('pdf.rotateLeft')}><Icon name="rotate-left" size={16} /></button>
        <button onclick={() => rotate(null, 90)} title={t('pdf.rotateRight')} aria-label={t('pdf.rotateRight')}><Icon name="rotate-right" size={16} /></button>
        <button onclick={() => duplicate(null)} title={t('pdf.duplicate')} aria-label={t('pdf.duplicate')}><Icon name="pages" size={16} /></button>
        {#if kit}
          <button onclick={() => cropTarget(null)} title={t('pdf.crop')} aria-label={t('pdf.crop')}><Icon name="scissors" size={16} /></button>
          <button onclick={() => split(null, true)}>{t('pdf.halvesVertical')}</button>
        {/if}
        <button onclick={deleteSelected} title={t('pdf.delete')} aria-label={t('pdf.delete')}><Icon name="trash" size={16} /></button>
        <button onclick={saveSelection} disabled={busy}><Icon name="pages" size={16} /> {t('pdf.selAsNew')}</button>
      {/if}
      <button onclick={() => splitFile(true)} disabled={busy || visibleCount < 2}><Icon name="scissors" size={16} /> {t('pdf.splitEvery')}</button>
      {#if parts > 1}
        <button onclick={() => splitFile(false)} disabled={busy}><Icon name="scissors" size={16} /> {t('pdf.splitMarks', { n: parts })}</button>
      {/if}
    </div>

    <div class="grid" style="--tile: {zoom}px">
      {#each pages as p, i (p.id)}
        {@const src = previewFor(p)}
        <div
          class="page"
          class:deleted={p.deleted}
          class:sel={selected.has(p.id)}
          class:over={overId === p.id && dragId !== p.id}
          draggable={!p.deleted}
          role="listitem"
          ondragstart={(e) => dragstart(e, p.id)}
          ondragover={(e) => dragover(e, p.id)}
          ondragleave={() => (overId = null)}
          ondrop={(e) => drop(e, p.id)}
          ondragend={() => { dragId = null; overId = null }}
        >
          <button class="thumb" onclick={(e) => !p.deleted && toggleSelect(p.id, e)} aria-pressed={selected.has(p.id)} title={t('pdf.select')}>
            <span class="turn" style="transform: rotate({p.rotate}deg)">
              {#if p.blank}
                <span class="blank" style="aspect-ratio: {p.blank.w} / {p.blank.h}"></span>
              {:else if src}
                <img src={src} alt="" loading="lazy" draggable="false" style={clipStyle(p.crop)} />
              {:else}
                <span class="noprev">{p.n}</span>
              {/if}
            </span>
            {#if selected.has(p.id)}<span class="check"><Icon name="check" size={14} /></span>{/if}
          </button>
          <div class="label">
            <span class="lbl" title={labelFor(p)}>{i + 1}. {labelFor(p)}</span>
            {#if p.rotate}<span class="dim">{p.rotate}°</span>{/if}
            {#if p.crop}<Icon name="scissors" size={12} />{/if}
          </div>
          <div class="tools">
            {#if p.deleted}
              <button class="wide" onclick={() => toggleDelete(p.id)}>{t('pdf.undoDelete')}</button>
            {:else}
              <button onclick={() => shift(p.id, -1)} disabled={i === 0} title={t('pdf.moveLeft')} aria-label={t('pdf.moveLeft')}><Icon name="chevron-left" size={16} /></button>
              <button onclick={() => rotate(p.id, -90)} title={t('pdf.rotateLeft')} aria-label={t('pdf.rotateLeft')}><Icon name="rotate-left" size={16} /></button>
              <button onclick={() => rotate(p.id, 90)} title={t('pdf.rotateRight')} aria-label={t('pdf.rotateRight')}><Icon name="rotate-right" size={16} /></button>
              <Menu items={pageItems(p)} align="right" label={t('pdf.more')}>
                {#snippet trigger()}<span class="more"><Icon name="more" size={16} /></span>{/snippet}
              </Menu>
              <button onclick={() => shift(p.id, 1)} disabled={i === pages.length - 1} title={t('pdf.moveRight')} aria-label={t('pdf.moveRight')}><Icon name="chevron-right" size={16} /></button>
            {/if}
          </div>
          {#if !p.deleted && i < pages.length - 1}
            <button class="mark" class:on={marks.has(p.id)} onclick={() => toggleMark(p.id)} title={t('pdf.splitAfter')}>
              <Icon name="scissors" size={14} /> {t('pdf.splitAfter')}
            </button>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}
  {#if notice}<p class="dim" role="status">{notice}</p>{/if}

  {#snippet actions()}
    <div class="save">
      <label class="opt"><input type="radio" bind:group={mode} value="new" /> {t('pdf.saveNew')}</label>
      {#if mode === 'new'}
        <input class="name" bind:value={newName} aria-label={t('pdf.newName')} placeholder={t('pdf.newName')} />
      {/if}
      <label class="opt"><input type="radio" bind:group={mode} value="replace" /> {t('pdf.saveReplace')}</label>
    </div>
    <button onclick={close}>{t('pdf.cancel')}</button>
    <button class="accent" onclick={save} disabled={busy || loading || !dirty || !visibleCount || (!kit && needsKit(pages))}>{t('pdf.save')}</button>
  {/snippet}
</Dialog>

{#if picking}
  <MoveDialog
    {areas}
    startArea={area}
    startPath={path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''}
    title={t('pdf.insertFile')}
    pick={(n) => isPdf(n) || imageExt.test(n)}
    onpick={picked}
    onclose={() => (picking = false)}
  />
{/if}

{#if cropFor}
  <PdfCropDialog
    src={previewFor(cropFor, 512)}
    rotate={cropFor.rotate}
    crop={cropFor.crop}
    count={selected.has(cropFor.id) ? selected.size : 1}
    onautocrop={sources[cropFor.src || 0].kind === 'pdf' ? suggestCrop : null}
    onapply={applyCrop}
    onclose={() => (cropFor = null)}
  />
{/if}

{#if metaOpen}
  <Dialog title={t('pdf.meta')} onclose={() => (metaOpen = false)}>
    <label>{t('pdf.metaTitle')}<input bind:value={metaDraft.title} maxlength="1000" /></label>
    <label>{t('pdf.metaAuthor')}<input bind:value={metaDraft.author} maxlength="1000" /></label>
    <label>{t('pdf.metaSubject')}<input bind:value={metaDraft.subject} maxlength="1000" /></label>
    <label>{t('pdf.metaKeywords')}<input bind:value={metaDraft.keywords} maxlength="1000" /></label>
    <p class="dim small">{t('pdf.metaHint')}</p>
    {#snippet actions()}
      <button onclick={() => (metaOpen = false)}>{t('pdf.cancel')}</button>
      <button class="accent" onclick={() => { meta = { ...metaDraft }; metaOpen = false }}>{t('pdf.metaApply')}</button>
    {/snippet}
  </Dialog>
{/if}

{#if exportOpen && !exportPick}
  <Dialog title={t('pdf.exportImages')} onclose={() => (exportOpen = false)}>
    <p class="dim">{selList.length ? t('pdf.exportSelected', { n: selList.length }) : t('pdf.exportAll', { n: visibleCount })}</p>
    <div class="row">
      <label class="opt"><input type="radio" bind:group={exportFormat} value="png" /> PNG</label>
      <label class="opt"><input type="radio" bind:group={exportFormat} value="jpeg" /> JPEG</label>
    </div>
    <label>{t('pdf.exportDpi')}
      <select bind:value={exportDpi}>
        <option value={72}>72 dpi</option>
        <option value={150}>150 dpi</option>
        <option value={300}>300 dpi</option>
      </select>
    </label>
    <p class="dim small">{t('pdf.exportHint')}</p>
    {#snippet actions()}
      <button onclick={() => (exportOpen = false)}>{t('pdf.cancel')}</button>
      <button class="accent" onclick={startExport} disabled={busy}>{t('pdf.exportChoose')}</button>
    {/snippet}
  </Dialog>
{/if}

{#if exportPick}
  <MoveDialog
    {areas}
    startArea={area}
    startPath={path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''}
    title={t('pdf.exportImages')}
    confirmLabel={t('pdf.exportHere')}
    onconfirm={doExport}
    onclose={() => (exportPick = false)}
  />
{/if}

<style>
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
  }

  .bar.sub {
    padding-bottom: 10px;
    border-bottom: 1px solid var(--border);
  }

  .bar .grow {
    flex: 1;
  }

  .bar button,
  .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .btn {
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
  }

  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--accent);
  }

  .zoom {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--text-dim);
  }

  .zoom input {
    width: 120px;
    padding: 0;
    accent-color: var(--accent);
  }

  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(var(--tile, 150px), 1fr));
    gap: 12px;
  }

  .page {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
    padding: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }

  .page.sel {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }

  .page.over {
    border-style: dashed;
    border-color: var(--accent);
  }

  .page.deleted .thumb {
    opacity: 0.3;
  }

  .thumb {
    position: relative;
    display: grid;
    place-items: center;
    aspect-ratio: 1;
    padding: 6px;
    border: none;
    border-radius: 6px;
    background: var(--surface-2);
    overflow: hidden;
    cursor: pointer;
  }

  .turn {
    display: grid;
    place-items: center;
    width: 100%;
    height: 100%;
    transition: transform 0.15s;
  }

  .turn img {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
  }

  .blank {
    height: 86%;
    max-width: 86%;
    background: #fff;
    box-shadow: 0 0 0 1px var(--border);
  }

  .noprev {
    font-size: 2rem;
    color: var(--text-dim);
  }

  .check {
    position: absolute;
    top: 6px;
    right: 6px;
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
  }

  .label {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.85rem;
  }

  .label .lbl {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tools {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 2px;
  }

  .tools button,
  .more {
    display: inline-flex;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .tools button:hover:not(:disabled),
  .more:hover {
    color: var(--text);
  }

  .tools button.wide {
    flex: 1;
    justify-content: center;
    padding: 4px 8px;
    color: var(--accent);
  }

  .mark {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 4px;
    padding: 3px 6px;
    border: 1px dashed var(--border);
    background: none;
    color: var(--text-dim);
    font-size: 0.78rem;
  }

  .mark.on {
    border-color: var(--accent);
    color: var(--accent);
  }

  .save {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 14px;
    margin-right: auto;
  }

  .opt {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
  }

  .row {
    display: flex;
    gap: 16px;
    margin-bottom: 12px;
  }

  .name {
    width: 240px;
    max-width: 100%;
    padding: 6px 10px;
  }

  .small {
    font-size: 0.85rem;
  }

  @media (max-width: 720px) {
    .grid {
      grid-template-columns: repeat(2, 1fr);
    }

    .zoom {
      display: none;
    }
  }
</style>
