<script>
  // Betrachter über der ganzen Seite: Bilder, Video, Ton, PDF, Text und Markdown. Blättern mit
  // den Pfeiltasten oder den Knöpfen am Rand, auf dem Handy auch durch Wischen.
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import { tick, onMount } from 'svelte'
  import { officeKindOf, officeIcon } from '../../lib/office.js'
  import Icon from '../Icon.svelte'
  import Toc from '../../site/Toc.svelte'
  import WidthMenu from '../WidthMenu.svelte'
  import Resizer from '../Resizer.svelte'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import ArchiveView from './ArchiveView.svelte'
  import ZoomImage from './ZoomImage.svelte'
  import ViewerInfo from './ViewerInfo.svelte'
  import { chromeHideMs, autoHides } from '../../lib/photoinfo.js'
  import { archiveSupported } from '../../lib/archive.js'
  import { reading, readingPx } from '../../lib/reading.svelte.js'
  import { headingId } from '../../lib/sites.js'
  import { createScrollSpy } from '../../lib/scrollspy.js'
  import PdfPages from './PdfPages.svelte'
  import ShareDialog from './ShareDialog.svelte'
  import { canShareLinks } from '../../lib/shares.js'
  import { canSendMail, mailDocsPath } from '../../lib/docmail.js'
  import { isEditableImage } from '../../lib/imageedit.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t } from '../../lib/i18n.js'
  import { fileKind, fileUrl, joinPath, parentPath, needsPreview, previewUrl, viewerImage } from '../../lib/files.js'
  import { renderMarkdown, isRelativeUrl, enhanceMarkdown } from '../../lib/markdown.js'
  import { parseFileUrl, isMarkdown } from '../../lib/wiki.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'

  // items: { area, path, name, size, mtime } je Datei, auch aus verschiedenen Ordnern
  // (Schnellfilter wie "Fotos").
  // onedit: Datei im Editor öffnen (nur Text und Markdown, nur mit Schreibrecht).
  // onoffice: Datei im Office-Editor öffnen (eigene Seite; ohne Schreibrecht nur zum Lesen);
  // officeok sagt je Art (sheet, doc), ob der Server den Editor dafür hat.
  // onopenpath: Link auf eine andere Markdown-Seite angeklickt.
  // urls: andere Adressen als die der Ablage, etwa für eine öffentliche Freigabe:
  //   { file(path), download(path) oder null, wenn Herunterladen nicht erlaubt ist }.
  //   Ein Eintrag kann eigene urls mitbringen (Dokumente über ihre Nummer), dazu wahlweise
  //   pdfPage(seite, kante) und pdfInfo() für die Seitenbilder auf dem Handy.
  // onimageedit(file): Bild bearbeiten (in der Ablage mit Schreibrecht, canImage; bei Dokumenten
  // mit Recht Bearbeiten am Dokument, canEditDoc). pdfok: der Server hat die PDF-Werkzeuge.
  // ondelete(file): Löschen in der Kopfleiste (mit Rückfrage beim Aufrufer); nur gesetzt, wenn das Recht
  // vorhanden ist; einzelne Einträge können es mit canDelete: false abschalten.
  // file.live: Adresse des Videos eines Live Photos (Sicht Fotos); dann gibt es "Live abspielen".
  // file.rotation: Drehung der Anzeige in Grad (Sicht Fotos), die Datei bleibt unverändert.
  // footer(file): eigene Leiste unter dem Bild (Sicht Fotos: Sterne, Favorit, Farbetikett).
  // details(file): Angaben für den Knopf i (Promise mit der Form aus lib/photoinfo.js); nur bei Bildern
  // und Videos der Ablage bzw. der Sicht Fotos, nicht über Freigabelinks und Dokumente.
  let { items, index, onclose, onindex, footer = null, details = null, canEdit = false, onedit, onopenpath, urls = null, canPdf = false, onpdfedit = null, canImage = false, onimageedit = null, pdfok = false, onextracted = null, ondelete = null, onoffice = null, officeok = {} } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => backLayerOnMount(() => onclose?.()))

  let file = $derived(items[index])
  // Dokumente der Sicht Dokumente: Link teilen (canShare, Recht Bearbeiten) und Per Mail senden
  // (nur mit einem Postfach mit SMTP; gefragt erst, wenn ein Dokument angezeigt wird).
  let sharing = $state(null)
  let canMail = $state(false)
  let mailAsked = false
  $effect(() => {
    if (!file?.docId || mailAsked) return
    mailAsked = true
    canSendMail().then((ok) => (canMail = ok))
  })
  let fileUrls = $derived(file?.urls || urls)
  // RAW, HEIC und TIFF zeigen Browser nicht selbst: dafür eine große Vorschau vom Server
  // (/preview). Ohne Adresse dafür (etwa Anhänge einer Mail) bleiben sie Downloads.
  let viaPreview = $derived(!!file && needsPreview(file.name))
  let kind = $derived(!file ? 'other' : viaPreview && fileUrls && !fileUrls.preview ? 'other' : fileKind(file.name))
  // Archive, die der Server lesen kann, zeigt der Betrachter als Inhaltsverzeichnis (nur in der
  // Ablage, nicht über Freigabelinks).
  let isArchive = $derived(!!file && !fileUrls && archiveSupported(file.name))
  // E-Books öffnet der eigene Leser, nur in der Ablage (über Freigabelinks bleiben sie Downloads).
  // Er wird erst beim ersten Buch geladen und bringt seine eigene Kopfleiste mit.
  let isBook = $derived(!!file && !fileUrls && kind === 'book')
  let readerModule = $derived(isBook ? import('./BookReader.svelte') : null)
  // .eml-Dateien zeigt der Leser des Mail-Clients, auch ohne Postfach: aus der Ablage und aus den
  // Dokumenten; über Freigabelinks und als Anhang bleiben sie Downloads. Geladen erst bei Bedarf.
  let isMail = $derived(!!file && kind === 'mail' && (!fileUrls || !!file.docId))
  let mailModule = $derived(isMail ? import('../mail/EmlView.svelte') : null)
  let inner = $state(false) // ein Anhang der Mail ist offen: Tasten und Wischen gehören ihm
  let path = $derived(file ? file.path : '')
  // PDF im Rahmen zeigen nur Browser auf dem Rechner; auf dem Handy (Chrome gar nicht, Safari nur
  // die erste Seite) und ohne eingebauten PDF-Betrachter als Seitenbilder.
  const pdfAsImages =
    typeof window !== 'undefined' &&
    (navigator.pdfViewerEnabled === false || window.matchMedia('(max-width: 900px), (pointer: coarse)').matches)
  let area = $derived(file ? file.area : 0)
  let text = $state('')
  let textError = $state(false)

  const srcOf = (p) => (fileUrls ? fileUrls.file(p) : fileUrl(area, p))
  let src = $derived(!file ? '' : viaPreview && kind === 'image' ? (fileUrls ? fileUrls.preview(path) : previewUrl(area, path, file.mtime)) : srcOf(path))
  // Fotos im eigenen Betrachter (nicht über Freigabelinks oder Anhänge): bildschirmgerechte
  // Fassung, Kachel als Platzhalter, Original erst beim Zoomen.
  let img = $derived.by(() => {
    if (!file || kind !== 'image' || viaPreview || fileUrls) return { src, full: '', placeholder: '' }
    const v = viewerImage(area, file, src)
    // Schon vorausgeladen: kein Platzhalter nötig (er kostete nur eine Anfrage).
    if (preloadedSrcs.has(v.src)) v.placeholder = ''
    return v
  })
  let downloadHref = $derived(!file ? null : fileUrls ? (fileUrls.download ? fileUrls.download(path) : null) : fileUrl(area, path, true))

  // Text und Markdown werden geholt und hier dargestellt; alles andere lädt der Browser selbst.
  $effect(() => {
    text = ''
    textError = false
    if (!file || (kind !== 'text' && kind !== 'markdown')) return
    const current = path
    fetch(srcOf(current), { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.text() : Promise.reject()))
      .then((body) => {
        if (current === path) text = body.length > 2_000_000 ? body.slice(0, 2_000_000) : body
      })
      .catch(() => {
        if (current === path) textError = true
      })
  })

  // Relative Bilder und Links in Markdown zeigen auf Dateien neben dem Dokument.
  function resolve(url) {
    if (!isRelativeUrl(url)) return url
    const [p] = url.split('#')
    const parts = []
    let decoded = p
    try {
      decoded = decodeURIComponent(p)
    } catch {
      // Unlesbare Kodierung: Adresse unverändert lassen.
    }
    for (const seg of joinPath(parentPath(path), decoded).split('/')) {
      if (seg === '..') parts.pop()
      else if (seg && seg !== '.') parts.push(seg)
    }
    return srcOf(parts.join('/'))
  }

  let html = $derived(kind === 'markdown' && text ? renderMarkdown(text, resolve) : '')

  // Inhaltsverzeichnis aus den Überschriften (h2, h3), wie im Leselayout veröffentlichter Seiten.
  // Hervorgehoben wird die Überschrift, die gerade oben im Bild steht.
  let stageEl = $state()
  let stageW = $state(0)
  let stageH = $state(0)
  let mdEl = $state()
  let toc = $state([])
  let activeId = $state('')
  let spy

  $effect(() => {
    html
    spy?.destroy()
    spy = null
    toc = []
    if (!html) return
    tick().then(() => {
      if (!mdEl || !stageEl) return
      enhanceMarkdown(mdEl, { copy: t('md.copy'), copied: t('md.copied') })
      const used = new Set()
      const list = []
      for (const h of mdEl.querySelectorAll('h1, h2, h3')) {
        h.id = headingId(h.textContent, used)
        if (h.tagName !== 'H1') list.push({ id: h.id, text: h.textContent, level: h.tagName === 'H3' ? 3 : 2 })
      }
      toc = list
      activeId = list[0]?.id ?? ''
      const els = () => list.map((e) => mdEl?.querySelector('#' + CSS.escape(e.id))).filter(Boolean)
      spy = createScrollSpy(stageEl, els, (id) => (activeId = id), 40)
    })
    return () => spy?.destroy()
  })

  // Links auf andere Markdown-Seiten öffnen die Seite hier statt der Rohdatei; externe Links
  // gehen in einem neuen Tab auf.
  function articleClick(e) {
    const a = e.target.closest?.('a[href]')
    if (!a) return
    const href = a.getAttribute('href')
    const target = parseFileUrl(href, location.href)
    if (target && isMarkdown(target.path) && onopenpath) {
      e.preventDefault()
      onopenpath(target.area, target.path)
    } else if (/^https?:/i.test(href)) {
      a.setAttribute('target', '_blank')
      a.setAttribute('rel', 'noopener noreferrer')
    }
  }

  // Nachbarn vorausladen (das nächste und vorige Bild, dazu das übernächste), damit Blättern
  // sofort zeigt; die Image-Objekte bleiben bis zum nächsten Wechsel gehalten.
  let preloaded = []
  // Adressen, die fertig geladen sind (für den Platzhalter oben); nur beim Laden ergänzt.
  const preloadedSrcs = new Set()
  $effect(() => {
    if (!file || fileUrls) return
    const next = []
    for (const d of [1, -1, 2]) {
      const it = items[index + d]
      if (!it || fileKind(it.name) !== 'image' || needsPreview(it.name)) continue
      const im = new Image()
      im.decoding = 'async'
      const u = viewerImage(it.area, it, fileUrl(it.area, it.path)).src
      im.onload = () => preloadedSrcs.add(u)
      im.src = u
      next.push(im)
    }
    preloaded = next
  })

  function step(d) {
    const next = index + d
    if (next >= 0 && next < items.length) onindex(next)
  }

  // Löschen ist da, wenn der Aufrufer es anbietet und das Recht reicht (wie der Knopf im Kopf).
  let canDelete = $derived(!!ondelete && !!file && file.canDelete !== false && !!(file.docId || canEdit))

  // Details (Knopf i): bleiben beim Blättern offen und zeigen dann das nächste Foto, wie das
  // Infoblatt in FerrumPix. Geladen wird nur, solange sie offen sind.
  let canInfo = $derived(!!details && !!file && !file.docId && !fileUrls && (kind === 'image' || kind === 'video'))
  let infoOpen = $state(false)
  let infoData = $state(null)
  let infoFailed = $state(false)
  $effect(() => {
    infoData = null
    infoFailed = false
    if (!infoOpen || !canInfo) return
    const current = file
    let gone = false
    Promise.resolve(details(current))
      .then((d) => {
        if (!gone) infoData = d
      })
      .catch(() => {
        if (!gone) infoFailed = true
      })
    return () => (gone = true)
  })
  function toggleInfo(open = !infoOpen) {
    infoOpen = open && canInfo
    wake()
  }

  function onkey(e) {
    // Entf löst den Knopf Löschen aus, wenn er da ist (nicht in Feldern, nicht offline, nicht
    // während eines Dialogs wie der Rückfrage).
    if (e.key === 'Delete' && !e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey) {
      const tag = e.target?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.target?.isContentEditable) return
      if (sharing || inner || document.querySelector('[role="dialog"]:not(.viewer), [role="alertdialog"]') || document.body.classList.contains('fnx-offline')) return
      if (canDelete) {
        e.preventDefault()
        ondelete(file)
      }
      return
    }
    // Im Buch blättern die Pfeiltasten Seiten; das regelt der Leser selbst.
    if (isBook) return
    // Offener Dialog (Link teilen): Tasten gehören ihm.
    if (sharing || inner) return
    // In der Mail: erst offene Dialoge und Menüs.
    if (isMail && document.querySelector('[role="dialog"]:not(.viewer), [role="menu"]')) return
    if (e.key === 'Escape' && infoOpen) toggleInfo(false)
    else if (e.key === 'Escape') onclose()
    else if ((e.key === 'i' || e.key === 'I') && canInfo && !e.ctrlKey && !e.altKey && !e.metaKey) toggleInfo()
    else if (e.key === 'ArrowLeft') step(-1)
    else if (e.key === 'ArrowRight') step(1)
  }

  // Bilder randlos (Patrick, 2026-12-11): Leisten liegen über dem Bild und blenden nach Ruhe der
  // Maus aus (chromeHideMs, seit Issue 46 fünf statt 2,5 Sekunden), Bewegung blendet sie ein. Mit
  // dem Finger blenden sie nie von selbst aus, ein Tipp schaltet (wie die Handy-Ansicht von
  // FerrumPix). Solange die Details offen sind, bleiben sie stehen. Dazu Vollbild.
  let immersive = $derived(kind === 'image')
  let chromeHidden = $state(false)
  let overChrome = false
  let hideTimer = null
  // Zuletzt benutzter Zeiger; zu Beginn nach dem Gerät geraten.
  let pointer = typeof window !== 'undefined' && window.matchMedia?.('(hover: hover) and (pointer: fine)').matches ? 'mouse' : 'touch'
  function wake() {
    chromeHidden = false
    clearTimeout(hideTimer)
    if (!immersive || !autoHides(pointer, infoOpen)) return
    hideTimer = setTimeout(() => {
      // Nicht, solange die Maus auf einer Leiste steht oder ein Dialog bzw. Menü offen ist.
      if (overChrome || sharing || document.querySelector('[role="dialog"]:not(.viewer), [role="menu"]')) return wake()
      chromeHidden = true
    }, chromeHideMs)
  }
  $effect(() => {
    immersive
    file?.path
    wake()
    return () => clearTimeout(hideTimer)
  })
  function pointermove(e) {
    if (e.pointerType === 'mouse') {
      pointer = 'mouse'
      wake()
    }
  }
  function pointerdown(e) {
    if (e.pointerType === 'mouse' || e.pointerType === 'pen') return
    pointer = 'touch'
    clearTimeout(hideTimer)
  }
  // Tipp auf das Bild (nicht nach Ziehen oder zwei Fingern) schaltet die Leisten.
  let tapStart = null
  function stageDown(e) {
    tapStart = e.pointerType === 'mouse' || !e.isPrimary ? null : { x: e.clientX, y: e.clientY, t: Date.now() }
  }
  function stageUp(e) {
    if (!tapStart || !immersive) return (tapStart = null)
    const moved = Math.hypot(e.clientX - tapStart.x, e.clientY - tapStart.y)
    if (moved < 10 && Date.now() - tapStart.t < 400) {
      // Offene Details: ein Tipp auf das Bild schließt sie zuerst.
      if (infoOpen) toggleInfo(false)
      else if (chromeHidden) wake()
      else {
        clearTimeout(hideTimer)
        chromeHidden = true
      }
    }
    tapStart = null
  }

  // Live Photo: das kurze Video läuft über dem Foto und gibt es am Ende wieder frei.
  let livePlaying = $state(false)
  let liveFailed = $state(false)
  $effect(() => {
    file?.path
    livePlaying = false
    liveFailed = false
  })

  let viewerEl = $state()
  let isFullscreen = $state(false)
  function toggleFullscreen() {
    if (document.fullscreenElement) document.exitFullscreen?.().catch(() => {})
    else viewerEl?.requestFullscreen?.().catch(() => {})
  }
  $effect(() => {
    const on = () => (isFullscreen = !!document.fullscreenElement)
    document.addEventListener('fullscreenchange', on)
    return () => {
      document.removeEventListener('fullscreenchange', on)
      if (document.fullscreenElement) document.exitFullscreen?.().catch(() => {})
    }
  })
  const canFullscreen = typeof document !== 'undefined' && !!document.documentElement.requestFullscreen

  // Gezoomtes Bild (ZoomImage): Wischen verschiebt dann das Bild statt zu blättern.
  let zoomed = $state(false)
  // Nach oben wischen öffnet die Details, nach unten schließt sie (wie in FerrumPix).
  let touchX = null
  let touchY = null
  function touchstart(e) {
    touchX = e.touches.length === 1 ? e.touches[0].clientX : null
    touchY = e.touches.length === 1 ? e.touches[0].clientY : null
  }
  function touchend(e) {
    if (touchX === null) return
    const dx = e.changedTouches[0].clientX - touchX
    const dy = e.changedTouches[0].clientY - touchY
    if (Math.abs(dy) > 60 && Math.abs(dy) > Math.abs(dx) * 1.5 && !zoomed && canInfo && immersive) toggleInfo(dy < 0)
    else if (Math.abs(dx) > 60 && !zoomed && (kind === 'image' || kind === 'pdf' || kind === 'video')) step(dx < 0 ? 1 : -1)
    touchX = null
    touchY = null
  }
</script>

<svelte:window onkeydown={onkey} />

{#if file && isBook}
  {#await readerModule then mod}
    {@const Reader = mod.default}
    {#key file.area + ':' + file.path}
      <Reader area={file.area} path={file.path} name={file.name} mtime={file.mtime} size={file.size} {onclose} />
    {/key}
  {/await}
{:else if file}
  <div class="viewer" class:doc={kind === 'text' || kind === 'markdown' || kind === 'other' || kind === 'mail' || isArchive} class:immersive class:hidden-chrome={immersive && chromeHidden} class:with-info={infoOpen && canInfo} role="dialog" tabindex="-1" aria-modal="true" aria-label={file.name} ontouchstart={touchstart} ontouchend={touchend} onpointermove={pointermove} onpointerdowncapture={pointerdown} bind:this={viewerEl}>
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <header onpointerenter={() => (overChrome = true)} onpointerleave={() => (overChrome = false)}>
      <div class="title">
        <strong>{file.name}</strong>
        <span class="dim"><span>{formatBytes(file.size)}</span> {#if file.mtime}<span>{formatDateTime(file.mtime * 1000)}</span>{/if}</span>
      </div>
      {#if canEdit && (kind === 'markdown' || kind === 'text')}
        <button class="btn edit" data-write onclick={() => onedit?.(file)} title={t('editor.edit')}><Icon name="pen" /><span>{t('editor.edit')}</span></button>
      {/if}
      {#if onoffice && !fileUrls && !file.docId && officeok[officeKindOf(file.name)]}
        {@const okind = officeKindOf(file.name)}
        {@const olabel = canEdit ? t('office.edit') : t(okind === 'doc' ? 'office.viewDoc' : 'office.view')}
        <button class="btn edit" onclick={() => onoffice(file)} title={olabel}><Icon name={officeIcon[okind]} /><span>{olabel}</span></button>
      {/if}
      {#if kind === 'markdown' || kind === 'text'}<WidthMenu />{/if}
      {#if kind === 'image' && onimageedit && isEditableImage(file.name) && (file.docId ? file.canEditDoc : canImage && !fileUrls)}<button class="btn" data-write onclick={() => onimageedit(file)} title={t('image.edit')} aria-label={t('image.edit')}><Icon name="crop" /></button>{/if}
      {#if kind === 'pdf' && onpdfedit && (file.docId ? file.canEditDoc && pdfok : canPdf)}<button class="btn" onclick={() => onpdfedit(file)} title={t('pdf.edit')}><Icon name="pages" /></button>{/if}
      {#if kind === 'image' && file.live}<button class="btn edit live" class:on={livePlaying} onclick={() => { liveFailed = false; livePlaying = !livePlaying }} title={t(livePlaying ? 'photos.liveStop' : 'photos.livePlay')} aria-label={t(livePlaying ? 'photos.liveStop' : 'photos.livePlay')}><Icon name={livePlaying ? 'pause' : 'play'} /><span>Live</span></button>{/if}
      {#if canInfo}<button class="btn" class:on={infoOpen} onclick={() => toggleInfo()} title={t('viewer.info') + ' (I)'} aria-label={t('viewer.info')} aria-pressed={infoOpen}><Icon name="info" /></button>{/if}
      {#if immersive && canFullscreen}<button class="btn" onclick={toggleFullscreen} title={t('books.fullscreen')} aria-label={t('books.fullscreen')}><Icon name={isFullscreen ? 'collapse' : 'expand'} /></button>{/if}
      {#if downloadHref}<a class="btn" href={downloadHref} title={t('files.download')}><Icon name="download" /></a>{/if}
      {#if file.docId && file.canShare && canShareLinks()}<button class="btn" data-write onclick={() => (sharing = file)} title={t('share.action')} aria-label={t('share.action')}><Icon name="share" /></button>{/if}
      {#if file.docId && canMail}<button class="btn" data-write onclick={() => navigate(mailDocsPath([file.docId]))} title={t('docmail.send')} aria-label={t('docmail.send')}><Icon name="mail" /></button>{/if}
      {#if canDelete}<button class="btn danger" data-write onclick={() => ondelete(file)} title={t('files.delete')} aria-label={t('files.delete')}><Icon name="trash" /></button>{/if}
      <button class="btn" onclick={onclose} title={t('files.close')}><Icon name="close" /></button>
    </header>

    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div class="stage" class:doc={kind === 'text' || kind === 'markdown'} class:mail={isMail} bind:this={stageEl} bind:clientWidth={stageW} bind:clientHeight={stageH} style:--md-width={readingPx(reading.width) + 'px'} onpointerdown={stageDown} onpointerup={stageUp}>
      {#if isArchive}
        <ArchiveView {area} {path} canWrite={canEdit} {onextracted} />
      {:else if isMail}
        {#await mailModule then mod}
          {@const Eml = mod.default}
          {#key file.docId || area + ':' + path}
            <Eml {area} {path} docId={file.docId || 0} name={file.name} download={downloadHref} onnested={(on) => (inner = on)} />
          {/key}
        {/await}
      {:else if kind === 'image'}
        <ZoomImage src={img.src} full={img.full} placeholder={img.placeholder} alt={file.name} rotation={file.rotation || 0} bind:zoomed />
        {#if livePlaying && file.live}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video class="livevideo" class:quarter={file.rotation === 90 || file.rotation === 270} style:rotate={file.rotation ? file.rotation + 'deg' : null} style:--sw={stageW + 'px'} style:--sh={stageH + 'px'} src={file.live} autoplay playsinline onended={() => (livePlaying = false)} onerror={() => { livePlaying = false; liveFailed = true }}></video>
        {:else if liveFailed}
          <p class="livefail" role="status">{t('photos.liveFailed')}</p>
        {/if}
      {:else if kind === 'video'}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video src={src} controls playsinline></video>
      {:else if kind === 'audio'}
        <audio src={src} controls></audio>
      {:else if kind === 'pdf'}
        {#if pdfAsImages && !fileUrls}
          <PdfPages {area} {path} mtime={file.mtime} {src} />
        {:else if pdfAsImages && fileUrls.pdfPage}
          <PdfPages {src} pageUrl={fileUrls.pdfPage} loadInfo={fileUrls.pdfInfo} />
        {:else if pdfAsImages}
          <!-- Freigabelinks und Mail-Anhänge: keine Seitenbilder, also an das PDF-Programm geben. -->
          <div class="pdfopen">
            <Icon name="file" size={44} />
            <a class="btn-open" href={src} target="_blank" rel="noopener">{t('pdf.openExternal')}</a>
          </div>
        {:else}
          <iframe src={src} title={file.name}></iframe>
        {/if}
      {:else if kind === 'markdown'}
        {#if textError}
          <p class="dim">{t('files.previewFailed')}</p>
        {:else}
          <div class="reading" class:with-toc={toc.length > 1} style={panelStyle('viewer-toc')}>
            <div class="article">
              <div class="toc-compact"><Toc entries={toc} active={activeId} compact onjump={(id) => spy?.lock(id)} /></div>
              <div class="markdown md-content" role="presentation" bind:this={mdEl} onclick={articleClick}>{@html html}</div>
            </div>
            <aside class="toc-side"><Resizer name="viewer-toc" side="right" label={t('panel.resize')} /><Toc entries={toc} active={activeId} onjump={(id) => spy?.lock(id)} /></aside>
          </div>
        {/if}
      {:else if kind === 'text'}
        {#if textError}<p class="dim">{t('files.previewFailed')}</p>{:else}<pre>{text}</pre>{/if}
      {:else}
        <div class="none">
          <Icon name="file" size={48} />
          <p class="dim">{t('files.noPreview')}</p>
          {#if downloadHref}<a class="button accent" href={downloadHref}>{t('files.download')}</a>{/if}
        </div>
      {/if}
    </div>

    <!-- svelte-ignore a11y_no_static_element_interactions -->
    {#if footer}<div class="vfoot" onpointerenter={() => (overChrome = true)} onpointerleave={() => (overChrome = false)}>{@render footer(file)}</div>{/if}
    {#if index > 0}
      <button class="nav prev" onclick={() => step(-1)} title={t('viewer.previous')} aria-label={t('viewer.previous')}><Icon name="chevron-left" size={28} /></button>
    {/if}
    {#if index < items.length - 1}
      <button class="nav next" onclick={() => step(1)} title={t('viewer.next')} aria-label={t('viewer.next')}><Icon name="chevron-right" size={28} /></button>
    {/if}
    {#if infoOpen && canInfo}
      <ViewerInfo details={infoData} name={file.name} failed={infoFailed} onclose={() => toggleInfo(false)} onpointerenter={() => (overChrome = true)} onpointerleave={() => (overChrome = false)} />
    {/if}
  </div>
{/if}

{#if sharing}
  <ShareDialog docId={sharing.docId} name={sharing.name} onclose={() => (sharing = null)} />
{/if}

<style>
  /* Vollbild über Player-Leiste (60), Miniplayer (65), Volldarstellung (70) und unterer Leiste
     (40); die Musik läuft weiter. Dialoge (80) und Menüs (1000) liegen darüber. */
  .viewer {
    position: fixed;
    inset: 0;
    z-index: 74;
    display: flex;
    flex-direction: column;
    /* Bilder, Videos und PDF wirken auf fast schwarzem Grund am besten, unabhängig vom Thema. */
    background: rgb(5 7 9 / 0.97);
    color: #e7ecf0;
  }

  /* Dokumente (Markdown, Text) lesen sich in den Farben des gewählten Themas. */
  .viewer.doc {
    background: var(--bg);
    color: var(--text);
  }

  .viewer:not(.doc) header {
    border-bottom-color: rgb(255 255 255 / 0.08);
  }

  .viewer:not(.doc) .btn {
    color: #e7ecf0;
  }

  .viewer:not(.doc) .dim {
    color: #a6afb7;
  }

  header {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    padding-top: calc(10px + env(safe-area-inset-top));
    border-bottom: 1px solid var(--border);
  }

  .title {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .title strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .title .dim {
    font-size: 0.82rem;
  }

  .btn.danger:hover {
    color: var(--danger);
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

  .btn.edit {
    align-items: center;
    gap: 6px;
    padding: 8px 12px;
    border: 1px solid var(--border);
  }

  @media (max-width: 720px) {
    .btn.edit span {
      display: none;
    }
  }

  .vfoot {
    flex: none;
    padding: 6px 12px;
    padding-bottom: calc(6px + env(safe-area-inset-bottom));
    border-top: 1px solid rgb(255 255 255 / 0.08);
  }

  /* Bilder randlos: Leisten über dem Bild, mit Verlauf, blenden aus (hidden-chrome). */
  .viewer.immersive header,
  .viewer.immersive .vfoot {
    position: absolute;
    left: 0;
    right: 0;
    z-index: 2;
    border: none;
    transition: opacity 0.25s ease;
  }

  .viewer.immersive header {
    top: 0;
    background: linear-gradient(rgb(0 0 0 / 0.65), rgb(0 0 0 / 0));
  }

  .viewer.immersive .vfoot {
    bottom: 0;
    background: linear-gradient(rgb(0 0 0 / 0), rgb(0 0 0 / 0.65));
  }

  .viewer.immersive {
    background: #000;
  }

  .viewer.immersive .stage {
    padding: 0;
  }

  .viewer.immersive .nav {
    z-index: 2;
    transition: opacity 0.25s ease;
  }

  .viewer.hidden-chrome header,
  .viewer.hidden-chrome .vfoot,
  .viewer.hidden-chrome .nav {
    opacity: 0;
    pointer-events: none;
  }

  .viewer.hidden-chrome {
    cursor: none;
  }

  .stage {
    flex: 1;
    min-height: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 12px;
  }

  .stage.mail {
    align-items: stretch;
    padding: 0;
  }

  .stage.doc {
    display: block;
    overflow: auto;
  }

  video {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
  }

  .livevideo {
    position: absolute;
    inset: 0;
    z-index: 1;
    margin: auto;
    pointer-events: none;
  }

  /* Gedrehtes Live Photo (Sicht Fotos): bei 90 und 270 Grad gelten die Grenzen mit getauschten Seiten. */
  .livevideo.quarter {
    max-width: var(--sh);
    max-height: var(--sw);
  }

  .livefail {
    position: absolute;
    z-index: 2;
    bottom: 90px;
    left: 50%;
    max-width: min(90vw, 480px);
    margin: 0;
    padding: 8px 14px;
    border-radius: 8px;
    transform: translateX(-50%);
    background: rgb(0 0 0 / 0.75);
    color: #fff;
  }

  .pdfopen {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 14px;
    margin: auto;
    color: var(--text-dim);
  }

  .btn-open {
    padding: 10px 16px;
    border-radius: 8px;
    background: var(--accent);
    color: var(--accent-text);
  }

  iframe {
    width: 100%;
    height: 100%;
    border: none;
    background: #fff;
    border-radius: 6px;
  }

  pre {
    margin: 0 auto;
    max-width: var(--md-width, 860px);
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.88rem;
  }

  .markdown {
    margin: 0 auto;
    max-width: var(--md-width, 860px);
  }

  /* Text in der Mitte, das Inhaltsverzeichnis am rechten Rand, beim Scrollen
     stehend. Schmaler als 1100 px: als aufklappbarer Kasten über dem Text. */
  .reading {
    display: flex;
    justify-content: center;
  }

  .article {
    flex: 1;
    min-width: 0;
    max-width: var(--md-width, 860px);
  }

  .toc-side {
    display: none;
  }

  .toc-compact {
    display: none;
  }

  .reading.with-toc {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, var(--md-width, 860px)) minmax(var(--panel-viewer-toc, 240px), 1fr);
    gap: 32px;
  }

  .reading.with-toc .article {
    grid-column: 2;
  }

  .with-toc .toc-side {
    display: block;
    grid-column: 3;
    justify-self: end;
    width: var(--panel-viewer-toc, 240px);
    position: sticky;
    top: 0;
    align-self: start;
    max-height: calc(100dvh - 120px);
    overflow-y: auto;
    font-size: 0.9rem;
  }

  @media (max-width: 1100px) {
    .reading.with-toc {
      display: flex;
    }

    .with-toc .toc-side {
      display: none;
    }

    .with-toc .toc-compact {
      display: block;
      margin-bottom: 12px;
    }
  }

  .none {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    color: var(--text-dim);
  }

  .button {
    padding: 9px 16px;
    border-radius: 8px;
    text-decoration: none;
  }

  .button.accent {
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }

  .nav {
    position: absolute;
    top: 50%;
    transform: translateY(-50%);
    padding: 10px 4px;
    border: none;
    background: rgb(0 0 0 / 0.35);
    color: var(--text);
  }

  .prev {
    left: calc(8px + env(safe-area-inset-left));
  }

  .next {
    right: calc(8px + env(safe-area-inset-right));
  }

  /* Bilder: runde Knöpfe mit großer Fläche, auch auf dem Handy (Issue 46); sie blenden mit den
     Leisten aus. */
  .viewer.immersive .nav {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 48px;
    height: 88px;
    padding: 0;
    border-radius: 24px;
    color: #fff;
  }

  .viewer.immersive .nav:hover {
    background: rgb(0 0 0 / 0.6);
    color: var(--accent);
  }

  /* Offene Details am Rechner: Bild, Leiste unten und Pfeil rechts rücken neben die Details, die
     Kopfleiste bleibt darüber bedienbar. */
  .viewer.with-info .next {
    right: calc(min(340px, 90vw) + 8px);
  }

  .viewer.with-info .stage {
    padding-right: min(340px, 90vw);
  }

  .viewer.with-info .vfoot {
    right: min(340px, 90vw);
  }

  .viewer.with-info header {
    z-index: 4;
  }

  .btn.on {
    color: var(--accent) !important;
  }

  @media (max-width: 720px) {
    .viewer:not(.immersive) .nav {
      display: none;
    }

    .viewer.immersive .nav {
      width: 40px;
      height: 72px;
      border-radius: 20px;
    }

    .viewer.with-info .next {
      right: calc(8px + env(safe-area-inset-right));
    }

    .viewer.with-info .stage {
      padding-right: 0;
    }

    .viewer.with-info .vfoot {
      right: 0;
    }
  }
</style>
