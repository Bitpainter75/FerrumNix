<script>
  // Tags bearbeiten wie in FerrumKix: links die Coverspalte (TagCoverPanel), rechts der
  // Tag-Bereich (TagEditorPanel) mit Zurück, Titel und Hinweiszeile, den Feldern der ganzen
  // Auswahl (Artist, Album Artist, Album, Jahr, Album-Sortierung, Genre, Discnummer), je Titel
  // Tracknummer und Titel, unten "Änderungen übernehmen". Leere Felder sind beim Öffnen aus
  // Ordner- und Dateinamen vorbelegt; geschrieben wird erst beim Übernehmen, in der Datei selbst,
  // danach werden die Dateien nach dem Muster der Einstellungen umbenannt.
  // Die Auswahl kommt als items (beliebige Titel, auch aus mehreren Alben) oder als Album bzw.
  // Datei der Ablage (area, dir, file).
  // Cover wie in FerrumKix: "Cover wählen ..." (Bild vom Rechner), Ziehen auf die Spalte (vom
  // Rechner, aus der Ablage oder als Bild aus einem anderen Browser-Tab), "Cover online suchen
  // ..." bei MusicBrainz, Kontextmenü am Bild mit "Cover speichern unter ...".
  import { onMount, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { langState as lang } from '../../lib/lang.svelte.js'
  import { DRAG_TYPE } from '../../lib/files.js'
  import { askChoice } from '../../lib/ask.svelte.js'
  import { getTagView, loadTags, applyTags, coverFromFile, coverFromMB, searchMB, tagCoverUrl, trackCoverOrigUrl, uploadCover, storageTracks } from '../../lib/music.js'
  import {
    getTagPrefs,
    defaultTagPrefs,
    tagEditorForm,
    applyFollowUps,
    numberText,
    tagApplyBody,
    completeGenre,
    coverFromUrl,
    imageSource,
    dataUrlToBlob,
    fileSizeText,
    fileNameOf,
  } from '../../lib/musickix.js'
  import { musicChanged, openTagPrefs } from '../../lib/musicactions.svelte.js'

  let { items = null, area = 0, dir = '', file = '', onback } = $props()

  let prefs = $state({ ...defaultTagPrefs })
  let form = $state(null)
  let loadError = $state('')
  let none = $state('') // nichts Taggbares in der Auswahl: Schlüssel des Hinweises
  let hint = $state('')
  let hintSummary = $state(true)
  let busy = $state(false)
  let searchBusy = $state(false)
  let dropActive = $state(false)
  let fileInput = $state(null)
  let ctx = $state(null)
  // Das Cover in der Spalte: ein gewähltes {token, width, height, size, name} oder das des ersten
  // Titels (gemessen beim Laden des Bildes).
  let chosen = $state(null)
  let embedded = $state(null) // {w, h} oder null (kein Bild)
  let coverV = $state(0)

  onMount(load)

  async function load() {
    loadError = ''
    try {
      // Nur Titel der Ablage; ohne solche (Lyrion-Titel, leere Auswahl, kein Ort nach einem
      // Neuladen) kein Aufruf, sondern der ruhige Hinweis.
      const list = untrack(() => items) ? storageTracks(untrack(() => items)) : null
      const a = untrack(() => area)
      if ((list && !list.length) || (!list && !a)) {
        none = 'tags.nothing'
        return
      }
      const [view, p] = await Promise.all([list ? loadTags(list) : getTagView(a, untrack(() => dir), untrack(() => file)), getTagPrefs().catch(() => null)])
      if (p?.prefs) prefs = { ...defaultTagPrefs, ...p.prefs }
      if (!view?.tracks?.length) {
        none = 'tags.notTaggable'
        return
      }
      form = tagEditorForm(view.tracks, prefs)
      showSummary()
    } catch (err) {
      loadError = errorText(err)
    }
  }

  let first = $derived(form?.rows[0] || null)
  let firstTrack = $derived(form?.tracks[0] || null)

  // Das Maß des Bildes in der Spalte wie in FerrumKix: "1400 x 1400", bei einem gewählten
  // zusätzlich die Dateigröße, bei einem zu kleinen der Hinweis darauf.
  let measured = $derived.by(() => {
    const w = chosen ? chosen.width : embedded?.w
    const h = chosen ? chosen.height : embedded?.h
    if (!w) return ''
    const parts = [`${w} x ${h}`]
    if (chosen?.size) parts.push(fileSizeText(chosen.size, lang.current))
    if (Math.max(w, h) < prefs.coverSize) parts.push(t('tags.coverSmall', { n: prefs.coverSize }))
    return parts.join(' · ')
  })

  $effect(() => {
    measured
    if (untrack(() => hintSummary)) untrack(showSummary)
  })

  function showSummary() {
    hintSummary = true
    const n = form?.rows.length || 0
    hint = measured ? t('tags.summaryCover', { n, size: measured }) : t('tags.summaryNoCover', { n })
  }

  function showHint(text) {
    hintSummary = false
    hint = text
  }

  // --- Felder ---

  function followUps() {
    applyFollowUps(form, prefs)
  }

  // Genre: beim Tippen am Ende aus den Vorgaben ergänzen, der Rest steht markiert da.
  function genreInput(e) {
    const el = e.currentTarget
    if (e.inputType !== 'insertText' || el.selectionStart !== el.value.length) return
    const full = completeGenre(el.value, prefs.genres)
    if (!full) return
    const typed = el.value.length
    form.genre = full
    el.value = full
    el.setSelectionRange(typed, full.length)
  }

  // Eine von Hand eingetippte Nummer bekommt ihre Nullen, sobald das Feld verlassen wird.
  function numberBlur(row) {
    const n = parseInt(row.number, 10)
    if (Number.isFinite(n)) row.number = numberText(n, form.rows.length, prefs)
  }

  async function save() {
    busy = true
    try {
      const res = await applyTags(tagApplyBody(form, prefs, chosen?.token || ''))
      const moved = res.moved || {}
      for (const r of form.rows) {
        const np = moved[r.area + '\u0000' + r.path]
        if (np) r.path = np
        r.number = numberText(parseInt(r.number, 10) || 0, form.rows.length, prefs)
      }
      for (const tr of form.tracks) {
        const np = moved[tr.area + '\u0000' + tr.path]
        if (np) tr.path = np
      }
      const errs = res.errors || []
      showHint(
        errs.length
          ? errs.map((e) => fileNameOf(e.path) + ': ' + (e.error === 'exists' ? t('tags.targetExists', { name: e.target }) : errorText({ code: e.error }))).join('\n')
          : t('tags.applied'),
      )
      // Die Spalte zeigt danach das Bild, das jetzt wirklich in den Dateien steht.
      chosen = null
      embedded = null
      coverV++
      musicChanged({ kind: 'tags', moved })
    } catch (err) {
      showHint(errorText(err))
    } finally {
      busy = false
    }
  }

  // --- Cover ---

  async function takeCover(promise, name) {
    try {
      const c = await promise
      chosen = { ...c, name }
      const m = [`${c.width} x ${c.height}`, fileSizeText(c.size, lang.current)]
      if (Math.max(c.width, c.height) < prefs.coverSize) m.push(t('tags.coverSmall', { n: prefs.coverSize }))
      showHint(t('tags.coverChosenSize', { name, size: m.join(' · ') }))
      return true
    } catch {
      showHint(t('tags.coverDropFailed'))
      return false
    }
  }

  function onfile(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (f) takeCover(uploadCover(f), f.name)
  }

  function dragover(e) {
    e.preventDefault()
    dropActive = true
  }

  function ondrop(e) {
    e.preventDefault()
    dropActive = false
    const dt = e.dataTransfer
    // Aus der Ablage gezogen: das erste Bild.
    const own = dt?.getData(DRAG_TYPE)
    if (own) {
      try {
        const d = JSON.parse(own)
        const p = (d.paths || []).find((x) => /\.(jpe?g|png|webp|gif|bmp)$/i.test(x))
        if (p) return takeCover(coverFromFile(d.area, p), fileNameOf(p))
      } catch {
        // kein lesbarer Eintrag
      }
      return showHint(t('tags.coverDropFailed'))
    }
    // Vom Rechner oder als Bild aus einem anderen Tab (die Adresse holt der Server).
    const src = imageSource(dt?.files, (type) => dt?.getData(type) || '')
    if (!src) return showHint(t('tags.coverDropFailed'))
    if (src.file) takeCover(uploadCover(src.file), src.file.name)
    else if (src.dataUrl) takeCover(uploadCover(dataUrlToBlob(src.dataUrl)), 'Cover')
    else takeCover(coverFromUrl(src.url), fileNameOf(src.url.split(/[?#]/)[0]) || src.url)
  }

  // Sucht das Cover bei MusicBrainz nach Album Artist (sonst Artist) und Album aus dem Formular;
  // passen mehrere Alben, stehen sie zur Wahl.
  async function searchCover() {
    if (searchBusy) return
    const artist = form.albumArtist.trim() ? form.albumArtist : form.artist
    if (!form.album.trim()) return showHint(t('tags.mbNoAlbum'))
    searchBusy = true
    try {
      showHint(t('tags.mbSearching'))
      const albums = (await searchMB(form.album, artist)).albums || []
      if (!albums.length) return showHint(t('tags.mbNone'))
      let chosenIndex = 0
      if (albums.length > 1) {
        chosenIndex = await askChoice(
          t('tags.mbWhich'),
          t('tags.mbMatches', { n: albums.length }),
          albums.map((a) => a.label),
          { okLabel: t('tags.mbTake'), cancelLabel: t('files.cancel') },
        )
        if (chosenIndex < 0) return showSummary()
      }
      showHint(t('tags.mbLoading'))
      try {
        const c = await coverFromMB(albums[chosenIndex].id)
        chosen = { ...c, name: 'MusicBrainz' }
        const m = [`${c.width} x ${c.height}`, fileSizeText(c.size, lang.current)]
        if (Math.max(c.width, c.height) < prefs.coverSize) m.push(t('tags.coverSmall', { n: prefs.coverSize }))
        showHint(t('tags.coverChosenSize', { name: 'MusicBrainz', size: m.join(' · ') }))
      } catch (err) {
        showHint(err?.code === 'no_cover' ? t('tags.mbNoCover') : err?.code === 'cover_unreadable' ? t('tags.mbUnreadable') : t('tags.mbFailed'))
      }
    } catch {
      showHint(t('tags.mbFailed'))
    } finally {
      searchBusy = false
    }
  }

  let coverSrc = $derived(chosen ? tagCoverUrl(chosen.token) : firstTrack ? trackCoverOrigUrl(firstTrack.area, firstTrack.path, { v: String(coverV) }) : '')
  let hasCover = $derived(!!chosen || !!embedded)

  // Cover speichern unter: das gewählte Bild, wie es gekommen ist, sonst das des ersten Titels.
  // Vorgeschlagen wird der Name des Albums.
  function saveCover() {
    const name = (firstTrack?.album || '').trim() || 'Cover'
    const link = document.createElement('a')
    link.href = chosen ? tagCoverUrl(chosen.token) : trackCoverOrigUrl(firstTrack.area, firstTrack.path, { download: true, name })
    link.download = chosen ? name + (chosen.type === 'image/png' ? '.png' : '.jpg') : ''
    document.body.appendChild(link)
    link.click()
    link.remove()
  }

  // Ohne Ereignis (langes Drücken) als Blatt von unten mit Überschrift.
  function coverMenu(e) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : t('tags.coverColumn'),
      items: [
        { label: t('tags.coverChoose'), action: () => fileInput.click() },
        { label: t('tags.coverSearch'), action: searchCover, disabled: searchBusy },
        { divider: true },
        { label: t('tags.coverSaveAs'), action: saveCover, disabled: !hasCover },
      ],
    }
  }

  function measure(e) {
    const img = e.currentTarget
    if (!chosen) embedded = { w: img.naturalWidth, h: img.naturalHeight }
  }
</script>

<!-- Zurück, Titel und Tag-Einstellungen stehen in der Leiste der Seite (am Rechner in der Kopfleiste). -->
<PageBar icon="tag" title={t('tags.title')} {onback} backLabel={t('tags.back')}>
  {#snippet tools()}
    <button title={t('tagprefs.title')} aria-label={t('tagprefs.title')} onclick={() => openTagPrefs()}><Icon name="settings" size={18} /></button>
  {/snippet}
</PageBar>

<div class="tagpage">
  {#if none}
    <p class="dim">{t(none)}</p>
  {:else if !form}
    {#if loadError}<p class="error">{loadError}</p>{:else}<p class="dim">{t('music.loading')}</p>{/if}
  {:else}
    <!-- Die Coverspalte: abgelegt werden darf überall hier. -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <aside
      class="coverside"
      class:drop-active={dropActive}
      ondragover={dragover}
      ondragleave={(e) => !e.currentTarget.contains(e.relatedTarget) && (dropActive = false)}
      {ondrop}
    >
      <p class="muted center">{t('tags.coverColumn')}</p>
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="coverarea" oncontextmenu={coverMenu} use:longpress={() => coverMenu(null)}>
        <span class="note"><Icon name="music" size={56} /></span>
        {#key coverSrc}
          <img src={coverSrc} alt="" class:hidden={!hasCover && !chosen} onload={measure} onerror={() => !chosen && (embedded = null)} />
        {/key}
        <div class="overlay" aria-hidden="true"><Icon name="download" size={44} /><strong>{t('tags.dropHere')}</strong></div>
      </div>
      <div class="facts">
        <div class="album">{firstTrack?.album || ''}</div>
        <div class="secondary">{(firstTrack?.albumArtist || '').trim() || firstTrack?.artist || ''}</div>
        <div class="secondary">{t('tags.trackCount', { n: form.rows.length })}</div>
        <div class="muted">{measured}</div>
      </div>
      <input type="file" accept=".jpg,.jpeg,.png,.webp,.bmp,.gif,image/*" hidden bind:this={fileInput} onchange={onfile} />
      <div class="cbtns">
        <button class="ghost" onclick={() => fileInput.click()}>{t('tags.coverChoose')}</button>
        <span class="muted center drophint">{t('tags.coverDropHint')}</span>
        <button class="ghost search" disabled={searchBusy} onclick={searchCover}>{t('tags.coverSearch')}</button>
      </div>
    </aside>

    <section class="editor">
      <p class="muted hint">{hint}</p>
      <div class="fields">
        <div class="two">
          <label><span>{t('tags.artist')}</span><input bind:value={form.artist} oninput={followUps} /></label>
          <label><span>{t('tags.albumArtist')}</span><input bind:value={form.albumArtist} /></label>
        </div>
        <label><span>{t('tags.album')}</span><input bind:value={form.album} /></label>
        <div class="four">
          <label class="narrow"><span>{t('tags.year')}</span><input bind:value={form.year} inputmode="numeric" oninput={followUps} /></label>
          <label><span>{t('tags.albumSort')}</span><input bind:value={form.albumSort} /></label>
          <label><span>{t('tags.genre')}</span><input bind:value={form.genre} list="tag-genres" oninput={genreInput} autocomplete="off" /></label>
          <label class="narrow"><span>{t('tags.disc')}</span><input bind:value={form.disc} inputmode="numeric" /></label>
        </div>
        <datalist id="tag-genres">
          {#each prefs.genres as g (g)}<option value={g}></option>{/each}
        </datalist>
        <h3>{t('tags.tracksSection')}</h3>
        <div class="rows">
          {#each form.rows as row, i (i)}
            <div class="row">
              <input class="num" bind:value={row.number} inputmode="numeric" aria-label={t('tags.track')} onblur={() => numberBlur(row)} />
              <input bind:value={row.title} aria-label={t('tags.titleField')} title={fileNameOf(row.path)} />
            </div>
          {/each}
        </div>
      </div>
      <div class="foot">
        <button class="accent" disabled={busy} onclick={save}>{t('tags.apply')}</button>
      </div>
    </section>
  {/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .tagpage {
    display: grid;
    grid-template-columns: 300px minmax(0, 1fr);
    gap: 22px;
    align-items: start;
  }

  .tagpage:has(> p) {
    display: block;
  }

  @media (max-width: 900px) {
    .tagpage {
      grid-template-columns: minmax(0, 1fr);
    }

    .coverarea {
      max-width: 200px;
    }
  }

  .coverside {
    display: flex;
    flex-direction: column;
    gap: 16px;
    padding: 4px;
    border-radius: 12px;
  }

  .center {
    text-align: center;
  }

  .muted {
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .secondary {
    color: var(--text-dim);
  }

  .coverarea {
    position: relative;
    display: grid;
    place-items: center;
    width: 100%;
    max-width: 300px;
    aspect-ratio: 1;
    margin: 0 auto;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: color-mix(in srgb, var(--text) 13%, transparent);
  }

  /* Die Einladung zum Ablegen hängt an der ganzen Spalte: Rahmen beim Überfahren, beim Ziehen
     zusätzlich die Schicht über dem Bild (wie in FerrumKix). */
  .coverside:hover .coverarea,
  .coverside.drop-active .coverarea {
    border: 3px solid var(--accent);
  }

  .coverside:hover .drophint,
  .coverside.drop-active .drophint {
    color: var(--accent);
  }

  .note {
    position: absolute;
    color: var(--text-dim);
  }

  .coverarea img {
    position: relative;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .coverarea img.hidden {
    visibility: hidden;
  }

  .overlay {
    position: absolute;
    inset: 0;
    display: none;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 12px;
    background: color-mix(in srgb, #0b0e11 90%, transparent);
    color: var(--accent);
    text-align: center;
    pointer-events: none;
  }

  .coverside.drop-active .overlay {
    display: flex;
  }

  .facts {
    display: flex;
    flex-direction: column;
    gap: 4px;
    text-align: center;
  }

  .album {
    font-size: 1.15rem;
  }

  .cbtns {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .cbtns .search {
    margin-top: 8px;
  }

  .editor {
    display: flex;
    flex-direction: column;
    gap: 18px;
    min-width: 0;
  }

  .hint {
    margin: 0;
    white-space: pre-line;
  }

  .fields {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  label {
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-width: 0;
  }

  label input {
    width: 100%;
  }

  .two {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 14px;
  }

  .four {
    display: grid;
    grid-template-columns: 100px minmax(0, 1fr) minmax(0, 1fr) 100px;
    gap: 14px;
  }

  @media (max-width: 600px) {
    .two {
      grid-template-columns: minmax(0, 1fr);
    }

    .four {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
  }

  h3 {
    margin: 8px 0 0;
    font-size: 1rem;
  }

  .rows {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .row {
    display: grid;
    grid-template-columns: 90px minmax(0, 1fr);
    gap: 10px;
  }

  .foot {
    display: flex;
    justify-content: flex-end;
  }
</style>
