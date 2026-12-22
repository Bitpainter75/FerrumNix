<script>
  // Lesezeichen anlegen oder bearbeiten. Beim Eintippen oder Einfügen einer Adresse holt der
  // Server Titel, Beschreibung und ob es ein Symbol gibt (POST /meta); die Felder werden nur
  // gefüllt, solange sie leer sind oder noch den zuletzt geholten Wert tragen.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import BookmarkIcon from './BookmarkIcon.svelte'
  import TagInput from './TagInput.svelte'
  import FolderSelect from './FolderSelect.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { createBookmark, updateBookmark, deleteBookmark, refreshBookmark, fetchMeta, isHttpUrl, hostOf, refreshedValue } from '../../lib/bookmarks.js'

  // bookmark: vorhandenes Lesezeichen oder null; initial: { url, title, folderId } für neue.
  // onsaved(bookmark), onfolder(folder) für einen neu angelegten Ordner, onopen(id) öffnet ein
  // vorhandenes Lesezeichen (bei doppelter Adresse).
  let { bookmark = null, initial = {}, folders, tags, onclose, onsaved, onfolder, onopen } = $props()

  // Der Dialog arbeitet mit einer Kopie der Werte beim Öffnen.
  const start = untrack(() => ({ b: bookmark, i: initial || {} }))
  const editing = !!start.b
  let shown = $state(start.b ? { ...start.b } : null)
  let url = $state(start.b?.url ?? start.i.url ?? '')
  let title = $state(start.b?.title ?? start.i.title ?? '')
  let description = $state(start.b?.description ?? '')
  let note = $state(start.b?.note ?? '')
  let folderId = $state(start.b?.folderId ?? start.i.folderId ?? 0)
  let chosenTags = $state(start.b ? [...(start.b.tags || [])] : [])

  let busy = $state(false)
  let error = $state('')
  let meta = $state({ state: '', hasIcon: false })
  let duplicate = $state(null)

  // Zuletzt automatisch gesetzte Werte: was noch so aussieht, darf ein neuer Abruf ersetzen.
  let auto = { title: '', description: '' }
  let metaTimer
  let metaFor = ''

  async function loadMeta(force = false) {
    const target = url.trim()
    if (!isHttpUrl(target) || (!force && target === metaFor)) return
    metaFor = target
    meta = { state: 'loading', hasIcon: false }
    try {
      const m = await fetchMeta(target)
      if (url.trim() !== target) return
      if (m.title && (!title.trim() || title === auto.title)) title = auto.title = m.title
      if (m.description && (!description.trim() || description === auto.description)) description = auto.description = m.description
      meta = { state: 'ok', hasIcon: !!m.hasIcon }
    } catch {
      if (url.trim() === target) meta = { state: 'error', hasIcon: false }
    }
  }

  function onurlinput() {
    clearTimeout(metaTimer)
    metaTimer = setTimeout(loadMeta, 700)
  }

  function onpaste() {
    clearTimeout(metaTimer)
    // Der eingefügte Text steht erst nach dem Ereignis im Feld.
    setTimeout(loadMeta, 0)
  }

  onMount(() => {
    // Geteilt oder per Bookmarklet: Beschreibung (und fehlenden Titel) gleich holen.
    if (!editing && url) loadMeta()
    return () => clearTimeout(metaTimer)
  })

  async function save(e) {
    e?.preventDefault()
    error = ''
    const target = url.trim()
    // Eine unveränderte Adresse aus dem Abgleich mit Floccus (javascript:, ftp:) darf bleiben.
    if (!isHttpUrl(target) && !(editing && target === start.b.url)) {
      error = t('error.invalid_url')
      return
    }
    busy = true
    try {
      const body = { url: target, title: title.trim(), description: description.trim(), note, folderId: Number(folderId) || 0, tags: chosenTags }
      if (editing) {
        onsaved?.(await updateBookmark(start.b.id, body))
      } else {
        const saved = await createBookmark({ ...body, fetch: true })
        if (saved.duplicateOf && saved.duplicateOf !== saved.id) duplicate = { id: saved.duplicateOf, saved }
        else onsaved?.(saved)
      }
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  // Neu laden: Titel, Beschreibung und Symbol frisch von der Seite (überschreibt nur, was noch
  // dem zuletzt geholten Wert entspricht; das entscheidet der Server).
  async function refresh() {
    busy = true
    error = ''
    try {
      const before = shown
      const b = await refreshBookmark(start.b.id)
      shown = b
      // Eigene, noch nicht gespeicherte Eingaben bleiben stehen.
      title = refreshedValue(title, before.title, b.title)
      description = refreshedValue(description, before.description, b.description)
      if (b.fetchError) error = t('bookmarks.fetchFailed')
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function useExisting() {
    busy = true
    try {
      await deleteBookmark(duplicate.saved.id)
      onopen?.(duplicate.id)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  let previewBookmark = $derived(shown && shown.url === url.trim() ? shown : { id: 0, url: url.trim(), hasIcon: false })
</script>

<Dialog title={editing ? t('bookmarks.edit') : t('bookmarks.new')} {onclose} wide>
  {#if duplicate}
    <div class="dup">
      <p><Icon name="info" size={18} /> {t('bookmarks.duplicate')}</p>
      <div class="dup-actions">
        <button onclick={useExisting} disabled={busy}>{t('bookmarks.useExisting')}</button>
        <button class="accent" onclick={() => onsaved?.(duplicate.saved)} disabled={busy}>{t('bookmarks.keepBoth')}</button>
      </div>
    </div>
  {:else}
    <form id="bm-form" onsubmit={save}>
      <label for="bm-url">{t('bookmarks.url')}</label>
      <div class="url-row">
        <BookmarkIcon bookmark={previewBookmark} size={24} />
        <input id="bm-url" type="url" inputmode="url" required autocomplete="off" placeholder="https://" bind:value={url} oninput={onurlinput} {onpaste} />
      </div>
      <p class="dim small status">
        {#if meta.state === 'loading'}{t('bookmarks.fetching')}
        {:else if meta.state === 'error'}{t('bookmarks.fetchFailed')}
        {:else if url.trim()}{hostOf(url.trim())}{/if}
      </p>

      <label for="bm-title">{t('bookmarks.titleField')}</label>
      <input id="bm-title" bind:value={title} placeholder={hostOf(url.trim())} />

      <label for="bm-desc">{t('bookmarks.description')}</label>
      <textarea id="bm-desc" rows="2" bind:value={description}></textarea>

      <label for="bm-note">{t('bookmarks.note')}</label>
      <textarea id="bm-note" rows="3" bind:value={note} placeholder={t('bookmarks.noteHint')}></textarea>

      <label for="bm-folder">{t('bookmarks.folder')}</label>
      <FolderSelect id="bm-folder" bind:value={folderId} {folders} oncreated={onfolder} onerror={(m) => (error = m)} />

      <label for="bm-tags">{t('bookmarks.tags')}</label>
      <TagInput id="bm-tags" bind:value={chosenTags} all={tags} />
    </form>
    {#if error}<p class="error">{error}</p>{/if}
  {/if}

  {#snippet actions()}
    {#if !duplicate}
      {#if editing}
        <button class="left" type="button" onclick={refresh} disabled={busy || !isHttpUrl(start.b.url)} title={t('bookmarks.refreshHint')}><Icon name="refresh" size={16} /> {t('bookmarks.refresh')}</button>
      {/if}
      <button type="button" onclick={onclose}>{t('bookmarks.cancel')}</button>
      <button class="accent" type="submit" form="bm-form" disabled={busy}>{t('bookmarks.save')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  label {
    margin: 12px 0 4px;
  }

  label:first-child {
    margin-top: 0;
  }

  form > input,
  form > textarea {
    margin: 0;
  }

  .url-row {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .url-row input {
    flex: 1;
    min-width: 0;
    margin: 0;
  }

  .status {
    min-height: 1.2em;
    margin: 4px 0 0 34px;
  }

  .small {
    font-size: 0.8rem;
  }

  textarea {
    width: 100%;
    resize: vertical;
    font: inherit;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--input);
    color: var(--text);
  }

  textarea:focus {
    outline: none;
    border-color: var(--accent);
  }

  .left {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-right: auto;
  }

  .dup p {
    display: flex;
    gap: 8px;
    align-items: center;
  }

  .dup-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
