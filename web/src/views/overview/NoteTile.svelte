<script>
  // Kachel Notizzettel: eine kurze Markdown-Notiz, die als gewöhnliche Datei in der Ablage liegt
  // (Vorgabe etwa Notizen/Pinnwand.md im eigenen Bereich, je nach Sprache). Lesen und Speichern über die Wege der
  // Ablage mit Konfliktschutz (etag), Versionen entstehen dort wie gewohnt. Bearbeitet wird direkt
  // in der Kachel; gespeichert kurz nach dem Tippen, beim Verlassen des Felds und der Seite.
  import { onMount, tick, untrack } from 'svelte'
  import Tile from './Tile.svelte'
  import Icon from '../Icon.svelte'
  import NoteDialog from './NoteDialog.svelte'
  import { get, post } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { renderMarkdown, isRelativeUrl } from '../../lib/markdown.js'
  import { getText, putText } from '../../lib/wiki.js'
  import { toLF, eolOf, withEol } from '../../lib/eol.js'
  import { fileUrl, joinPath, parentPath, Level } from '../../lib/files.js'
  import { fileRoute } from '../../lib/overview.js'
  import { notePlace, noteDirs } from '../../lib/widgets.js'
  import { widgets, ensureWidgetConfig } from '../../lib/widgetstore.svelte.js'

  let { version = 0 } = $props()

  const saveDelay = 1500

  let areas = $state(null)
  let content = $state('')
  let etag = $state('')
  let exists = $state(false)
  let level = $state(Level.write)
  let loading = $state(true)
  let error = $state('')
  let editing = $state(false)
  let dirty = $state(false)
  let saving = $state(false)
  let conflict = $state(null)
  let saveError = $state('')
  let settings = $state(false)
  let textEl = $state()
  let timer = null
  let eol = '\n' // Zeilenende der Datei; das Textfeld rechnet mit LF
  let typed = 0 // zählt Eingaben, damit eine ältere Antwort sie nicht überschreibt

  let place = $derived(widgets.config && areas ? notePlace(widgets.config, areas) : null)
  let placeKey = $derived(place ? place.area + ':' + place.path : '')
  let canWrite = $derived(level >= Level.write)
  let html = $derived(content.trim() ? renderMarkdown(content, resolve) : '')

  // Relative Bilder und Links zeigen auf Dateien neben der Notiz.
  function resolve(url) {
    if (!isRelativeUrl(url) || !place) return url
    const [p] = url.split('#')
    let decoded = p
    try {
      decoded = decodeURIComponent(p)
    } catch {
      // Unlesbare Kodierung: Adresse unverändert lassen.
    }
    const parts = []
    for (const seg of joinPath(parentPath(place.path), decoded).split('/')) {
      if (seg === '..') parts.pop()
      else if (seg && seg !== '.') parts.push(seg)
    }
    return fileUrl(place.area, parts.join('/'))
  }

  async function load() {
    if (!place) return
    const key = placeKey
    const before = typed
    // Inzwischen andere Datei, oder jemand schreibt schon: die Antwort gilt nicht mehr.
    const late = () => key !== placeKey || typed !== before || editing || dirty
    try {
      const res = await getText(place.area, place.path)
      if (late()) return
      content = toLF(res.content)
      eol = eolOf(res.content)
      etag = res.etag || ''
      level = res.level ?? Level.write
      exists = true
      error = ''
    } catch (err) {
      if (late()) return
      if (err?.code === 'not_found' || err?.status === 404) {
        content = ''
        eol = '\n'
        etag = ''
        exists = false
        level = Level.write
        error = ''
      } else {
        error = errorText(err)
      }
    } finally {
      if (key === placeKey) loading = false
    }
    conflict = null
    saveError = ''
  }

  onMount(() => {
    ensureWidgetConfig().catch((err) => {
      error = errorText(err)
      loading = false
    })
    get('/m/files/areas')
      .then((a) => (areas = a || []))
      .catch((err) => {
        error = errorText(err)
        loading = false
      })
    const onvis = () => {
      if (document.visibilityState === 'hidden') flush()
    }
    document.addEventListener('visibilitychange', onvis)
    return () => {
      document.removeEventListener('visibilitychange', onvis)
      flush()
    }
  })

  // Neu laden beim Auffrischen der Übersicht und nach Wechsel der Datei, aber nie über
  // ungespeicherte Änderungen hinweg.
  $effect(() => {
    version
    placeKey
    untrack(() => {
      if (placeKey && !dirty && !editing) load()
    })
  })

  // Wechselt die Datei während des Bearbeitens, gilt die neue.
  let lastKey = ''
  $effect(() => {
    const k = placeKey
    untrack(() => {
      if (lastKey && k !== lastKey && (dirty || editing)) {
        clearTimeout(timer)
        editing = false
        dirty = false
        load()
      }
      lastKey = k
    })
  })

  async function startEdit() {
    if (!canWrite || !place) return
    editing = true
    await tick()
    textEl?.focus()
  }

  function oninput() {
    dirty = true
    typed++
    saveError = ''
    clearTimeout(timer)
    timer = setTimeout(save, saveDelay)
  }

  function flush() {
    clearTimeout(timer)
    if (dirty && conflict === null) save()
  }

  // Legt fehlende Ordner auf dem Weg zur Notiz an (Fehler, etwa "gibt es schon", zählen nicht).
  async function makeDirs() {
    for (const d of noteDirs(place.path)) {
      await post('/m/files/mkdir', { area: place.area, path: d.dir, name: d.name }).catch(() => {})
    }
  }

  async function save(force = false) {
    clearTimeout(timer)
    if (!place || saving || (!dirty && !force)) return
    saving = true
    const text = content
    const base = force && conflict !== null ? conflict : etag
    try {
      let res
      try {
        res = await putText(place.area, place.path, withEol(text, eol), base, !exists)
      } catch (err) {
        if (exists || err?.code !== 'not_found') throw err
        await makeDirs()
        res = await putText(place.area, place.path, withEol(text, eol), base, true)
      }
      etag = res.etag
      exists = true
      conflict = null
      saveError = ''
      // Während des Speicherns weitergetippt: noch einmal.
      dirty = content !== text
      if (dirty) timer = setTimeout(save, saveDelay)
    } catch (err) {
      if (err?.code === 'conflict') conflict = err.etag || ''
      else saveError = errorText(err)
    } finally {
      saving = false
    }
  }

  function done() {
    flush()
    editing = false
  }

  function onkey(e) {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      done()
    } else if ((e.ctrlKey || e.metaKey) && e.key === 's') {
      e.preventDefault()
      save()
    }
  }

  function reloadFromServer() {
    clearTimeout(timer)
    editing = false
    dirty = false
    load()
  }

  // Links im gerenderten Text: fremde Seiten in neuem Tab, Klicks auf Kästchen nicht als
  // "Bearbeiten" werten.
  function viewClick(e) {
    const a = e.target.closest?.('a')
    if (a) {
      const href = a.getAttribute('href') || ''
      if (/^https?:/i.test(href)) {
        e.preventDefault()
        window.open(href, '_blank', 'noopener,noreferrer')
      }
      return
    }
    startEdit()
  }

  function viewKey(e) {
    if (e.key === 'Enter' && e.target === e.currentTarget) startEdit()
  }
</script>

<Tile icon="note" title={t('overview.note.title')} href={place && exists ? fileRoute(place.area, place.path) : ''} {loading} {error} onsettings={() => (settings = true)}>
  {#if editing}
    <textarea
      bind:this={textEl}
      bind:value={content}
      class="edit"
      rows="8"
      placeholder={t('note.placeholder')}
      {oninput}
      onblur={flush}
      onkeydown={onkey}
    ></textarea>
    <div class="bar">
      <span class="dim small state">
        {#if saving}{t('note.saving')}{:else if dirty}{t('note.unsaved')}{:else if exists}{t('note.saved')}{/if}
      </span>
      <button class="small" onclick={done}><Icon name="check" size={14} /> {t('note.done')}</button>
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div class="view" class:editable={canWrite} role={canWrite ? 'button' : undefined} tabindex={canWrite ? 0 : undefined} onclick={viewClick} onkeydown={viewKey} title={canWrite ? t('note.edit') : t('note.readOnly')}>
      {#if html}
        <div class="md-content note-md">{@html html}</div>
      {:else}
        <p class="ov-empty">{canWrite ? t('note.empty') : t('note.readOnly')}</p>
      {/if}
    </div>
  {/if}
  {#if conflict !== null}
    <div class="warn small">
      <p>{t('note.conflict')}</p>
      <button onclick={reloadFromServer}>{t('note.reload')}</button>
      <button onclick={() => save(true)}>{t('note.overwrite')}</button>
    </div>
  {:else if saveError}
    <p class="error small">{saveError}</p>
  {/if}
  {#if place && exists && !editing}
    <a class="open small" href={fileRoute(place.area, place.path)} onclick={(e) => { e.preventDefault(); navigate(fileRoute(place.area, place.path)) }}>{t('note.open')}</a>
  {/if}
</Tile>

{#if settings}
  <NoteDialog {areas} onclose={() => (settings = false)} />
{/if}

<style>
  .view {
    min-height: 48px;
    max-height: 360px;
    overflow: auto;
    padding: 2px 8px;
    border-radius: 8px;
  }

  .view.editable {
    cursor: text;
  }

  .view.editable:hover {
    background: var(--surface-2);
  }

  /* Kleinere Schrift als im Leselayout: die Kachel ist schmal. */
  .note-md {
    font-size: 0.92rem;
    line-height: 1.5;
  }

  .note-md :global(:first-child) {
    margin-top: 0;
  }

  .note-md :global(:last-child) {
    margin-bottom: 0;
  }

  .edit {
    width: 100%;
    min-height: 140px;
    resize: vertical;
    font-family: var(--mono, monospace);
    font-size: 0.88rem;
    line-height: 1.45;
  }

  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-top: 6px;
  }

  .bar button {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .small {
    font-size: 0.82rem;
  }

  .warn {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 8px;
    padding: 8px;
    border-radius: 8px;
    background: var(--accent-soft);
  }

  .warn p {
    flex-basis: 100%;
    margin: 0;
  }

  .open {
    display: inline-block;
    margin: 8px 8px 0;
    color: var(--text-dim);
  }
</style>
