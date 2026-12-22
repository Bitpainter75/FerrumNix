<script>
  // E-Book-Leser für EPUB, MOBI, AZW3, FB2 und Comics (CBZ, CBR, CB7) mit foliate-js (erst beim Öffnen geladen).
  // Lesestand, Lesezeichen, Markierungen und die Einstellungen (Schrift, Thema, Blättern) gehören
  // dem Konto und liegen auf dem Server; der Browser hält von den Einstellungen eine Kopie, damit
  // sie sofort gelten. Buchseiten laufen in
  // Iframes unter der Inhaltsrichtlinie der App (keine Skripte, nichts aus dem Netz) und werden
  // vor dem Anzeigen zusätzlich gereinigt (lib/bookreader.js).
  import { onMount, onDestroy } from 'svelte'
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import Icon from '../Icon.svelte'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { fileUrl, comicUrl, needsComicRepack } from '../../lib/files.js'
  import { loadReader, secureBook } from '../../lib/bookreader.js'
  import {
    createAnnotation,
    updateAnnotation,
    deleteAnnotation,
    highlightColors,
    colorValue,
    percent,
    shouldOfferResume,
    throttle,
    normalizeReaderSettings,
    stepSize,
    marginWidth,
    bookCSS,
    themeColors,
    tocFlat,
    formatContributor,
    bookOfflineItem,
    wheelStep,
  } from '../../lib/books.js'
  import { offlineFetch, offlineSupported, writeOrQueue, pendingBody } from '../../lib/offline.js'
  import { rangeFill } from '../../lib/range.js'
  import { isMarked, isLoading, toggleMark } from '../../lib/offlinestore.svelte.js'

  let { area, path, name, mtime = 0, size = 0, onclose } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => backLayerOnMount(() => close()))

  let host = $state()
  let frame = $state()
  let status = $state('loading')
  let error = $state('')
  let title = $state('')
  let author = $state('')
  let toc = $state([])
  let fraction = $state(0)
  let location = $state('')
  let chapter = $state('')
  let panel = $state(null) // toc, marks, search, settings
  let annotations = $state([])
  let resume = $state(null)
  let selection = $state(null) // { cfi, text }
  let markError = $state('') // Speichern eines Lesezeichens, einer Markierung oder Notiz gescheitert
  let noteDraft = $state(null) // {id, text}: Notiz, die sich nicht speichern ließ
  let editing = $state(null) // Nummer der Markierung, deren Notiz offen ist
  let query = $state('')
  let results = $state([])
  let searching = $state(false)
  let settings = $state(loadSettings())

  let view = null
  let Overlayer = null
  // Lesestand (Issue 7): gespeichert wird erst, wenn der Leser sich selbst bewegt hat (Blättern,
  // Scrollen, Wischen, Sprung über Inhalt, Suche oder Weiterlesen). Ein Neuumbruch der Seite
  // (Grund "anchor" im Renderer, etwa nach dem Laden der Einstellungen des Kontos oder einer
  // Größenänderung) zählt nicht; vorher meldete er den Buchanfang, blendete "Weiterlesen" aus und
  // überschrieb den gespeicherten Stand.
  let started = false
  let userMoved = false

  const STORE = 'fnx-reader'

  function loadSettings() {
    try {
      return normalizeReaderSettings(JSON.parse(localStorage.getItem(STORE) || 'null'))
    } catch {
      return normalizeReaderSettings(null)
    }
  }

  function cacheSettings() {
    try {
      localStorage.setItem(STORE, JSON.stringify(settings))
    } catch {
      // ohne Speicher im Browser gilt der Stand des Kontos
    }
  }

  // Einstellungen am Konto speichern (gedrosselt, ohne Netz in die Warteschlange).
  const storeSettings = throttle((s) => {
    writeOrQueue('PUT', '/m/files/books/reader', s).catch(() => {})
  }, 1000)

  let settingsTouched = false
  function saveSettings() {
    settingsTouched = true
    settings = normalizeReaderSettings(settings)
    cacheSettings()
    storeSettings({ ...settings })
    applySettings()
  }

  // Stand des Kontos holen. Hat das Konto noch keinen, wird die Kopie dieses Browsers (falls es
  // eine gibt) einmal übernommen. Was der Leser inzwischen schon geändert hat, gewinnt.
  async function loadAccountSettings() {
    let res
    try {
      res = await fetchJSON(readerUrl)
    } catch {
      return
    }
    if (settingsTouched) return
    if (res?.settings) {
      settings = normalizeReaderSettings(res.settings)
      cacheSettings()
      applySettings()
    } else {
      let local = null
      try {
        local = localStorage.getItem(STORE)
      } catch {
        // kein Speicher im Browser
      }
      if (local) storeSettings({ ...settings })
    }
  }

  function appDark() {
    return ['dark', 'gray-dark', 'blue-gray'].includes(document.documentElement.dataset.theme || 'dark')
  }

  let colors = $derived(themeColors(settings.theme, typeof document === 'undefined' ? true : appDark()))

  function applySettings() {
    const r = view?.renderer
    if (!r) return
    r.setAttribute('flow', settings.flow)
    r.setAttribute('max-inline-size', marginWidth[settings.margin] + 'px')
    r.setAttribute('max-column-count', '2')
    r.setAttribute('gap', '6%')
    r.setAttribute('margin', '40px')
    r.setStyles?.(bookCSS(settings, appDark()))
  }

  const fileQuery = () => new URLSearchParams({ area: String(area), path }).toString()
  const progressUrl = () => `/api/m/files/books/progress?${fileQuery()}`
  const annotationsUrl = () => `/api/m/files/books/annotations?${fileQuery()}`
  const readerUrl = '/api/m/files/books/reader'

  async function fetchJSON(url) {
    const res = await offlineFetch(url)
    if (!res.ok) throw new Error(String(res.status))
    return res.json()
  }

  // Lesestand gedrosselt speichern; ohne Netz in die Warteschlange (Offline lesen).
  const saveProgress = throttle((loc, frac) => {
    writeOrQueue('PUT', '/m/files/books/progress', { area, path, location: loc, fraction: frac }).catch(() => {})
  }, 3000)

  // loadFile holt das Buch. CBR und CB7 kommen vom Server als CBZ umgepackt, ebenso ein CBZ, das in
  // Wahrheit ein RAR oder 7z ist (kein ZIP am Anfang).
  async function loadFile() {
    const fetchBlob = async (url) => {
      const res = await offlineFetch(url)
      if (!res.ok) throw new Error(res.status === 404 ? 'not_found' : 'load_failed')
      return res.blob()
    }
    if (needsComicRepack(name)) return new File([await fetchBlob(comicUrl(area, path))], name + '.cbz')
    let blob = await fetchBlob(fileUrl(area, path))
    if (/\.cbz$/i.test(name) && (await blob.slice(0, 2).text()) !== 'PK') blob = await fetchBlob(comicUrl(area, path))
    return new File([blob], name.replace(/\.cbz$/i, '.cbz'))
  }

  onMount(async () => {
    loadAccountSettings()
    try {
      const lib = await loadReader()
      Overlayer = lib.Overlayer
      const file = await loadFile()
      const book = await lib.makeBook(file)
      secureBook(book)
      title = needsComicRepack(name) ? name : formatContributor(book.metadata?.title) || name
      author = formatContributor(book.metadata?.author)
      toc = tocFlat(book.toc)

      view = document.createElement('foliate-view')
      view.addEventListener('relocate', onRelocate)
      view.addEventListener('load', onLoad)
      view.addEventListener('external-link', onExternal)
      view.addEventListener('create-overlay', onCreateOverlay)
      view.addEventListener('draw-annotation', onDraw)
      view.addEventListener('show-annotation', onShowAnnotation)
      frame.append(view)
      // Ränder neben der Seite; Svelte hängt onwheel passiv an, preventDefault ginge dann nicht.
      frame.addEventListener('wheel', onWheel, { passive: false })
      await view.open(book)
      // Die Ansicht reicht den Grund einer Ortsmeldung nicht weiter; der Renderer schon. Dieser
      // Zuhörer läuft nach dem der Ansicht, location und fraction sind dann schon gesetzt.
      view.renderer?.addEventListener('relocate', (e) => onRendererRelocate(e.detail?.reason || ''))
      applySettings()

      const [progress, notes] = await Promise.all([
        fetchJSON(progressUrl()).catch(() => null),
        fetchJSON(annotationsUrl()).catch(() => []),
      ])
      annotations = notes || []
      status = 'ready'
      // Ein noch nicht gesendeter Lesestand dieses Geräts ist jünger als der des Servers.
      const known = pendingBody('/m/files/books/progress', { area, path }) || progress
      if (shouldOfferResume(known)) resume = known
      await view.init({ showTextStart: false })
      started = true
    } catch (err) {
      status = 'error'
      error = err?.message === 'not_found' ? t('error.not_found') : t('books.loadFailed')
    }
  })

  onDestroy(() => {
    saveProgress.flush()
    storeSettings.flush()
    try {
      view?.close()
      view?.remove()
    } catch {
      // schon weg
    }
    view = null
  })

  function close() {
    saveProgress.flush()
    onclose?.()
  }

  function onRelocate(e) {
    const d = e.detail
    fraction = d.fraction ?? 0
    location = d.cfi || ''
    chapter = d.tocItem?.label?.trim() || ''
  }

  function onRendererRelocate(reason) {
    if (!started) return
    if (reason !== 'anchor') {
      userMoved = true
      if (resume && !resumeTaken) resume = null
    }
    if (userMoved && location) saveProgress(location, fraction)
  }

  let resumeTaken = false
  async function takeResume() {
    const r = resume
    resume = null
    resumeTaken = true
    await view?.goTo(r.location)
  }

  // Mausrad blättert im Modus "Blättern" (im Modus "Scrollen" rollt der Browser selbst). Strg
  // mit Mausrad bleibt dem Zoom des Browsers.
  const wheelState = {}
  function onWheel(e) {
    if (settings.flow !== 'paginated' || e.ctrlKey || !view) return
    e.preventDefault()
    const dir = wheelStep(wheelState, e, performance.now())
    if (dir > 0) view.next()
    else if (dir < 0) view.prev()
  }

  function onLoad(e) {
    const doc = e.detail.doc
    doc.addEventListener('keydown', onKey)
    doc.addEventListener('wheel', onWheel, { passive: false })
    const pick = () => setTimeout(() => readSelection(doc, e.detail.index), 10)
    doc.addEventListener('mouseup', pick)
    doc.addEventListener('touchend', pick)
  }

  function readSelection(doc, index) {
    const sel = doc.getSelection?.()
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) return
    const range = sel.getRangeAt(0)
    const text = range.toString().trim()
    if (!text) return
    try {
      selection = { cfi: view.getCFI(index, range), text: text.slice(0, 2000) }
    } catch {
      selection = null
    }
  }

  function onExternal(e) {
    // Fremde Links nie im Leser öffnen: neuer Tab ohne Verweis auf FerrumNix.
    e.preventDefault()
    const href = e.detail?.href_ || e.detail?.a?.getAttribute('href') || ''
    if (/^https?:/i.test(href)) window.open(href, '_blank', 'noopener,noreferrer')
  }

  function onCreateOverlay() {
    for (const a of annotations) if (a.kind === 'highlight') view.addAnnotation({ value: a.location, color: a.color })
  }

  function onDraw(e) {
    const { draw, annotation } = e.detail
    draw(Overlayer.highlight, { color: colorValue(annotation.color) })
  }

  function onShowAnnotation(e) {
    const a = annotations.find((x) => x.location === e.detail.value)
    if (a) {
      panel = 'marks'
      editing = a.id
    }
  }

  function onKey(e) {
    if (e.target?.closest?.('input, textarea, select')) return
    // Esc schließt dann nur das Kontextmenü (es hört selbst auf die Taste).
    if (ctx) return
    if (e.key === 'Escape') {
      if (selection) selection = null
      else if (panel) panel = null
      else close()
      e.preventDefault()
    } else if (e.key === 'ArrowLeft' || e.key === 'PageUp') {
      view?.goLeft()
      e.preventDefault()
    } else if (e.key === 'ArrowRight' || e.key === 'PageDown' || (e.key === ' ' && settings.flow === 'paginated')) {
      view?.goRight()
      e.preventDefault()
    }
  }

  function seek(e) {
    const v = Number(e.currentTarget.value)
    if (Number.isFinite(v)) view?.goToFraction(v)
  }

  function goToc(item) {
    view?.goTo(item.href)
    if (window.innerWidth < 900) panel = null
  }

  // --- Lesezeichen und Markierungen ---

  let bookmarkHere = $derived(annotations.find((a) => a.kind === 'bookmark' && a.location === location))

  async function addAnnotation(a) {
    try {
      const saved = await createAnnotation(area, path, a)
      annotations = [...annotations, saved]
      return saved
    } catch (err) {
      if (err?.status && err.status !== 401) throw err
      // ohne Netz oder mit abgelaufener Sitzung: in die Warteschlange, vorläufig nur hier sichtbar
      await writeOrQueue('POST', '/m/files/books/annotations', { area, path, ...a })
      const local = { id: -Date.now(), createdAt: Math.floor(Date.now() / 1000), note: '', color: '', excerpt: '', ...a }
      annotations = [...annotations, local]
      return local
    }
  }

  async function toggleBookmark() {
    if (!location) return
    markError = ''
    try {
      if (bookmarkHere) {
        await removeAnnotation(bookmarkHere)
      } else {
        await addAnnotation({ kind: 'bookmark', location, excerpt: chapter || title })
      }
    } catch (err) {
      markError = errorText(err)
    }
  }

  async function highlight(color) {
    const sel = selection
    selection = null
    if (!sel) return
    markError = ''
    try {
      const a = await addAnnotation({ kind: 'highlight', location: sel.cfi, color, excerpt: sel.text })
      view?.addAnnotation({ value: a.location, color: a.color })
      view?.deselect()
    } catch (err) {
      markError = errorText(err)
    }
  }

  async function removeAnnotation(a) {
    if (a.id > 0) await deleteAnnotation(a.id)
    annotations = annotations.filter((x) => x.id !== a.id)
    if (a.kind === 'highlight') view?.deleteAnnotation({ value: a.location })
  }

  async function changeAnnotation(a, fields) {
    if (a.id < 0) return
    markError = ''
    try {
      const saved = await updateAnnotation(a.id, fields)
      annotations = annotations.map((x) => (x.id === a.id ? saved : x))
      if (fields.color && a.kind === 'highlight') view?.addAnnotation({ value: saved.location, color: saved.color })
      if (fields.note !== undefined) noteDraft = null
    } catch (err) {
      markError = errorText(err)
      // Der Text der Notiz bleibt im offenen Feld stehen.
      if (fields.note !== undefined) {
        noteDraft = { id: a.id, text: fields.note }
        editing = a.id
      }
    }
  }

  // dropAnnotation: Löschen aus der Liste, mit Meldung, wenn es scheitert.
  async function dropAnnotation(a) {
    markError = ''
    try {
      await removeAnnotation(a)
    } catch (err) {
      markError = errorText(err)
    }
  }

  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  // Kontextmenü einer Markierung bzw. eines Lesezeichens mit den Knöpfen der Zeile: hingehen,
  // Farbe (nur Markierungen), Notiz, löschen.
  function markMenu(e, a) {
    e?.preventDefault?.()
    const items = [{ icon: 'bookmark', label: t('wiki.goto'), action: () => view?.goTo(a.location) }]
    if (a.kind === 'highlight') {
      items.push({ divider: true })
      for (const c of highlightColors) {
        const on = a.color === c.id || (!a.color && c.id === 'yellow')
        items.push({ icon: on ? 'check' : 'palette', label: t('books.color.' + c.id), action: () => changeAnnotation(a, { color: c.id }) })
      }
    }
    items.push({ divider: true }, { icon: 'note', label: t('books.note'), action: () => (editing = editing === a.id ? null : a.id) })
    items.push({ divider: true }, { icon: 'trash', label: t('books.delete'), danger: true, action: () => dropAnnotation(a) })
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : a.excerpt || t('books.bookmark'), items }
  }

  // --- Suche ---

  let searchRun = 0
  async function runSearch(e) {
    e?.preventDefault()
    const q = query.trim()
    view?.clearSearch()
    results = []
    if (!q || !view) return
    const run = ++searchRun
    searching = true
    try {
      for await (const r of view.search({ query: q })) {
        if (run !== searchRun) return
        if (r === 'done') break
        if (r.subitems) results = [...results, ...r.subitems.map((s) => ({ ...s, label: r.label }))]
        if (results.length >= 500) break
      }
    } catch {
      // abgebrochen
    } finally {
      if (run === searchRun) searching = false
    }
  }

  function closePanel() {
    if (panel === 'search') {
      searchRun++
      view?.clearSearch()
    }
    panel = null
  }

  // --- Offline ---

  let offlineItem = $derived(bookOfflineItem(area, path, name, mtime, size))
  let canOffline = $derived(typeof window !== 'undefined' && offlineSupported())
  let markedOffline = $derived(isMarked(offlineItem))

  function fullscreen() {
    if (document.fullscreenElement) document.exitFullscreen?.()
    else host?.requestFullscreen?.().catch(() => {})
  }
</script>

<svelte:window onkeydown={onKey} />

<div
  class="reader"
  bind:this={host}
  role="dialog"
  aria-modal="true"
  aria-label={title || name}
  style:--book-bg={colors.bg}
  style:--book-fg={colors.fg}
>
  <header>
    <button class="btn" onclick={() => (panel = panel === 'toc' ? null : 'toc')} title={t('books.contents')} aria-label={t('books.contents')}><Icon name="list" /></button>
    <div class="title">
      <strong>{title || name}</strong>
      <span class="dim">{chapter || author}</span>
    </div>
    <button class="btn" class:on={!!bookmarkHere} onclick={toggleBookmark} disabled={status !== 'ready'} title={bookmarkHere ? t('books.removeBookmark') : t('books.addBookmark')}><Icon name="bookmark" /></button>
    <button class="btn" class:on={panel === 'marks'} onclick={() => (panel = panel === 'marks' ? null : 'marks')} title={t('books.marks')} aria-label={t('books.marks')}><Icon name="pen" /></button>
    <button class="btn" class:on={panel === 'search'} onclick={() => (panel = panel === 'search' ? null : 'search')} title={t('books.search')} aria-label={t('books.search')}><Icon name="search" /></button>
    <button class="btn" class:on={panel === 'settings'} onclick={() => (panel = panel === 'settings' ? null : 'settings')} title={t('books.settings')} aria-label={t('books.settings')}><Icon name="settings" /></button>
    {#if canOffline}
      <button class="btn" class:on={markedOffline} onclick={() => toggleMark(offlineItem)} disabled={isLoading(offlineItem)} title={markedOffline ? t('books.offlineOn') : t('books.offline')}><Icon name="download" /></button>
    {/if}
    <button class="btn wide-only" onclick={fullscreen} title={t('books.fullscreen')} aria-label={t('books.fullscreen')}><Icon name="expand" /></button>
    <button class="btn" onclick={close} title={t('files.close')} aria-label={t('files.close')}><Icon name="close" /></button>
  </header>

  <div class="body">
    {#if panel}
      <aside class="panel">
        <div class="panel-head">
          <strong>{t('books.panel.' + panel)}</strong>
          <button class="btn" onclick={closePanel} aria-label={t('files.close')}><Icon name="close" size={18} /></button>
        </div>
        <div class="panel-body">
          {#if panel === 'toc'}
            {#if toc.length === 0}<p class="dim">{t('books.noContents')}</p>{/if}
            <ul class="toc">
              {#each toc as item, i (i)}
                <li><button class:current={item.label === chapter} style:padding-left={8 + item.level * 14 + 'px'} onclick={() => goToc(item)}>{item.label}</button></li>
              {/each}
            </ul>
          {:else if panel === 'marks'}
            {#if annotations.length === 0}<p class="dim">{t('books.noMarks')}</p>{/if}
            <ul class="marks">
              {#each annotations as a (a.id)}
                <li oncontextmenu={(e) => markMenu(e, a)} use:longpress={() => markMenu(null, a)}>
                  <button class="mark-jump" onclick={() => view?.goTo(a.location)}>
                    {#if a.kind === 'bookmark'}<Icon name="bookmark" size={16} />{:else}<span class="swatch" style:background={colorValue(a.color)}></span>{/if}
                    <span class="excerpt">{a.excerpt || t('books.bookmark')}</span>
                  </button>
                  {#if a.note && editing !== a.id}<p class="note">{a.note}</p>{/if}
                  <div class="mark-tools">
                    {#if a.kind === 'highlight'}
                      {#each highlightColors as c (c.id)}
                        <button class="dot" class:sel={a.color === c.id || (!a.color && c.id === 'yellow')} style:background={c.value} onclick={() => changeAnnotation(a, { color: c.id })} aria-label={t('books.color.' + c.id)}></button>
                      {/each}
                    {/if}
                    <span class="grow"></span>
                    <button class="plain small" onclick={() => (editing = editing === a.id ? null : a.id)}>{t('books.note')}</button>
                    <button class="plain small danger-text" onclick={() => dropAnnotation(a)} aria-label={t('books.delete')}><Icon name="trash" size={16} /></button>
                  </div>
                  {#if editing === a.id}
                    <textarea rows="3" value={noteDraft?.id === a.id ? noteDraft.text : a.note} placeholder={t('books.notePlaceholder')} onblur={(e) => e.currentTarget.value !== a.note && changeAnnotation(a, { note: e.currentTarget.value })}></textarea>
                  {/if}
                </li>
              {/each}
            </ul>
          {:else if panel === 'search'}
            <form onsubmit={runSearch} class="search">
              <input type="search" bind:value={query} placeholder={t('books.searchPlaceholder')} />
              <button class="accent" disabled={searching}>{t('books.search')}</button>
            </form>
            {#if searching}<p class="dim">{t('books.searching')}</p>{/if}
            {#if !searching && query && results.length === 0}<p class="dim">{t('books.noResults')}</p>{/if}
            <ul class="results">
              {#each results as r, i (i)}
                <li>
                  <button onclick={() => view?.goTo(r.cfi)}>
                    {#if r.label}<span class="dim small">{r.label}</span>{/if}
                    <span>{r.excerpt?.pre}<mark>{r.excerpt?.match}</mark>{r.excerpt?.post}</span>
                  </button>
                </li>
              {/each}
            </ul>
          {:else if panel === 'settings'}
            <div class="setting">
              <span class="label">{t('books.theme')}</span>
              <div class="seg">
                {#each ['auto', 'light', 'sepia', 'dark'] as th (th)}
                  <button class:on={settings.theme === th} onclick={() => ((settings.theme = th), saveSettings())}>{t('books.theme.' + th)}</button>
                {/each}
              </div>
            </div>
            <div class="setting">
              <span class="label">{t('books.font')}</span>
              <div class="seg">
                {#each ['book', 'serif', 'sans'] as f (f)}
                  <button class:on={settings.font === f} onclick={() => ((settings.font = f), saveSettings())}>{t('books.font.' + f)}</button>
                {/each}
              </div>
            </div>
            <div class="setting">
              <span class="label">{t('books.size')}</span>
              <div class="seg">
                <button onclick={() => ((settings.size = stepSize(settings.size, -1)), saveSettings())} aria-label={t('books.smaller')}>A-</button>
                <span class="value">{settings.size} %</span>
                <button onclick={() => ((settings.size = stepSize(settings.size, 1)), saveSettings())} aria-label={t('books.larger')}>A+</button>
              </div>
            </div>
            <label class="setting">
              <span class="label">{t('books.lineHeight')} {settings.lineHeight}</span>
              <input type="range" min="1" max="2.2" step="0.1" bind:value={settings.lineHeight} style:--pct-n={rangeFill(settings.lineHeight, 1, 2.2)} onchange={saveSettings} />
            </label>
            <div class="setting">
              <span class="label">{t('books.margin')}</span>
              <div class="seg">
                {#each ['narrow', 'normal', 'wide'] as mg (mg)}
                  <button class:on={settings.margin === mg} onclick={() => ((settings.margin = mg), saveSettings())}>{t('books.margin.' + mg)}</button>
                {/each}
              </div>
            </div>
            <div class="setting">
              <span class="label">{t('books.flow')}</span>
              <div class="seg">
                <button class:on={settings.flow === 'paginated'} onclick={() => ((settings.flow = 'paginated'), saveSettings())}>{t('books.flow.paginated')}</button>
                <button class:on={settings.flow === 'scrolled'} onclick={() => ((settings.flow = 'scrolled'), saveSettings())}>{t('books.flow.scrolled')}</button>
              </div>
            </div>
          {/if}
        </div>
      </aside>
    {/if}

    <div class="page">
      {#if status === 'loading'}<p class="state dim">{t('books.loading')}</p>{/if}
      {#if status === 'error'}<p class="state error">{error}</p>{/if}
      {#if markError}<button class="mark-error error" role="alert" onclick={() => (markError = '')}>{markError}</button>{/if}
      <div class="frame" bind:this={frame}></div>
      {#if status === 'ready' && settings.flow === 'paginated'}
        <button class="turn left" onclick={() => view?.goLeft()} aria-label={t('books.previous')}><Icon name="chevron-left" size={28} /></button>
        <button class="turn right" onclick={() => view?.goRight()} aria-label={t('books.next')}><Icon name="chevron-right" size={28} /></button>
      {/if}
      {#if resume}
        <div class="banner card">
          <span>{t('books.resumeAt', { n: percent(resume.fraction) })}</span>
          <button class="accent" onclick={takeResume}>{t('books.resume')}</button>
          <button class="plain" onclick={() => (resume = null)}>{t('books.fromStart')}</button>
        </div>
      {/if}
      {#if selection}
        <div class="banner card selbar">
          <span class="dim">{t('books.highlight')}</span>
          {#each highlightColors as c (c.id)}
            <button class="dot" style:background={c.value} onclick={() => highlight(c.id)} aria-label={t('books.color.' + c.id)}></button>
          {/each}
          <button class="plain" onclick={() => (selection = null)}>{t('books.cancel')}</button>
        </div>
      {/if}
    </div>
  </div>

  <footer>
    <input type="range" min="0" max="1" step="0.001" value={fraction} style:--pct-n={rangeFill(fraction, 0, 1)} onchange={seek} disabled={status !== 'ready'} aria-label={t('books.progress')} />
    <span class="pct">{percent(fraction)} %</span>
  </footer>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  /* Vollbild über Player und unterer Leiste wie der Betrachter (siehe Viewer.svelte). */
  .reader {
    position: fixed;
    inset: 0;
    z-index: 75;
    display: flex;
    flex-direction: column;
    background: var(--book-bg, var(--bg));
    color: var(--text);
  }

  header,
  footer {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 10px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }

  footer {
    border-bottom: none;
    border-top: 1px solid var(--border);
    gap: 12px;
    padding: 8px 16px calc(8px + env(safe-area-inset-bottom));
  }

  footer input {
    flex: 1;
    accent-color: var(--accent);
  }

  .pct {
    min-width: 46px;
    text-align: right;
    font-variant-numeric: tabular-nums;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .title {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    padding: 0 6px;
  }

  .title strong,
  .title .dim {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .title .dim {
    font-size: 0.8rem;
  }

  .btn {
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
  }

  .btn:hover {
    background: var(--surface-2);
  }

  .btn.on {
    color: var(--accent);
  }

  .body {
    flex: 1;
    min-height: 0;
    display: flex;
  }

  .panel {
    width: min(340px, 90vw);
    flex: none;
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border-right: 1px solid var(--border);
  }

  .panel-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px 8px 8px 14px;
  }

  .panel-body {
    flex: 1;
    overflow: auto;
    padding: 0 10px 16px;
  }

  .page {
    position: relative;
    flex: 1;
    min-width: 0;
    display: flex;
  }

  .frame {
    flex: 1;
    min-width: 0;
    display: flex;
  }

  .frame :global(foliate-view) {
    flex: 1;
    width: 100%;
    height: 100%;
  }

  .state {
    position: absolute;
    inset: 40% 0 auto;
    text-align: center;
  }

  .turn {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 48px;
    display: flex;
    align-items: center;
    justify-content: center;
    border: none;
    background: none;
    color: var(--book-fg);
    opacity: 0;
    transition: opacity 0.15s;
  }

  .turn:hover,
  .turn:focus-visible {
    opacity: 0.6;
  }

  .turn.left {
    left: 0;
  }

  .turn.right {
    right: 0;
  }

  .banner {
    position: absolute;
    left: 50%;
    bottom: 16px;
    transform: translateX(-50%);
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    box-shadow: var(--shadow);
    max-width: calc(100% - 32px);
    flex-wrap: wrap;
    justify-content: center;
  }

  .dot {
    width: 22px;
    height: 22px;
    padding: 0;
    border-radius: 50%;
    border: 2px solid transparent;
  }

  .dot.sel {
    border-color: var(--text);
  }

  .toc,
  .marks,
  .results {
    list-style: none;
    margin: 0;
    padding: 0;
  }

  .toc button,
  .results button,
  .mark-jump {
    display: flex;
    flex-direction: column;
    gap: 2px;
    width: 100%;
    padding: 7px 8px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .toc button:hover,
  .results button:hover,
  .mark-jump:hover {
    background: var(--surface-2);
  }

  .toc button.current {
    color: var(--accent);
  }

  .mark-jump {
    flex-direction: row;
    align-items: flex-start;
    gap: 8px;
  }

  .swatch {
    flex: none;
    width: 12px;
    height: 12px;
    margin-top: 4px;
    border-radius: 3px;
  }

  .excerpt {
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .marks li {
    padding: 4px 0 8px;
    border-bottom: 1px solid var(--border);
  }

  .note {
    margin: 2px 8px 4px 28px;
    color: var(--text-dim);
    font-size: 0.9rem;
    white-space: pre-wrap;
  }

  .mark-tools {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 8px 0 28px;
  }

  .grow {
    flex: 1;
  }

  textarea {
    width: calc(100% - 36px);
    margin: 4px 8px 0 28px;
  }

  .search {
    display: flex;
    gap: 6px;
    margin-bottom: 8px;
  }

  mark {
    background: var(--accent-soft);
    color: inherit;
  }

  .setting {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 12px 4px;
  }

  .label {
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .seg {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }

  .seg button {
    padding: 6px 10px;
  }

  .seg button.on {
    background: var(--accent-soft);
    color: var(--accent);
    border-color: var(--accent);
  }

  .value {
    min-width: 56px;
    text-align: center;
  }

  .small {
    font-size: 0.8rem;
  }

  @media (max-width: 900px) {
    .panel {
      position: absolute;
      z-index: 2;
      top: 0;
      bottom: 0;
      left: 0;
      box-shadow: var(--shadow);
    }

    .body {
      position: relative;
    }

    .wide-only {
      display: none;
    }

    .turn {
      width: 18%;
    }
  }
  .mark-error {
    position: absolute;
    left: 50%;
    bottom: 16px;
    transform: translateX(-50%);
    z-index: 3;
    max-width: 90%;
    background: var(--card);
    border: 1px solid currentColor;
  }
</style>
