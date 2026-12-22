<script>
  // Abschnitt "Dokument" in der Detailleiste: Titel, Korrespondent, Datum und Schlagworte einer
  // Datei. Mit Schreibrecht änderbar; jede Änderung wird sofort gespeichert. Eine Datei ohne
  // Dokumenteintrag wird beim ersten Speichern zum Dokument.
  import DateInput from '../DateInput.svelte'
  import { onDestroy, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import TagPicker from './TagPicker.svelte'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import DocTypePicker from './DocTypePicker.svelte'
  import OcrNotice from './OcrNotice.svelte'
  import NoteField from './NoteField.svelte'
  import StoragePathSelect from './StoragePathSelect.svelte'
  import TagChips from './TagChips.svelte'
  import { openTagSuggestion } from '../../lib/inboxfiling.js'
  import { autoStoragePath, storagePathName } from '../../lib/storagepaths.js'
  import { manageRoute } from '../../lib/files.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { getDoc, updateDoc, getDocById, updateDocById, formatDocDate } from '../../lib/docs.js'
  import { docData, ensureDocData, skippedTagSuggestions, trackSave } from '../../lib/docstore.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'

  // isAdmin: Administratoren sehen, über welche Kategorien sie Zugriff auf das Dokument vergeben
  // können (Rechte gibt es in der Sicht Dokumente nur an Kategorien, nicht am Dokument).
  // id: Nummer des Dokuments (Detailleiste der Sicht Dokumente); dann gilt sie statt Bereich und
  // Pfad, weil ein Recht nur an einer Kategorie kein Ordnerrecht gibt. onchanged(doc) meldet
  // jeden gespeicherten Stand; heading: false lässt die Überschrift weg. filing: die Leiste kann
  // ein Dokument im Eingang ablegen (FilingBar), dann stehen hier auch die Vorschläge dazu.
  let { area = 0, path = '', id = 0, isAdmin = false, onchanged, heading = true, optIn = false, filing = false, shown = $bindable(false) } = $props()
  // optIn (Issue 11): bei gewöhnlichen Fotos, Videos und Tondateien stehen die Dokumentfelder erst
  // nach "Als Dokument behandeln" da; Dateien, die schon ein Dokument sind, zeigen sie immer.
  let expanded = $state(false)
  let collapsed = $derived(optIn && !expanded && doc && !doc.id)
  // shown: die Dokumentfelder stehen da (für Knöpfe außerhalb, etwa "Termin zu diesem Dokument").
  $effect(() => {
    shown = !!doc && !collapsed
  })

  let doc = $state(null)
  let title = $state('')
  let note = $state('')
  let error = $state('')
  let saving = $state(false)
  // Schlagworte, wie gewählt, solange sie noch gespeichert werden: ein zweites baut darauf auf, nicht
  // auf dem alten Stand des Dokuments.
  let wantedTags = $state.raw(null)
  let tagIds = $derived(wantedTags ?? doc?.tagIds ?? [])

  let canWrite = $derived(doc && doc.level >= 2)
  // Zieht ein Speicherpfad das Dokument beim Speichern woanders hin, zeigt die Leiste den neuen
  // Ort; weitere Änderungen gehen an ihn.
  let moved = $derived(!id && doc && doc.id && (doc.areaId !== area || doc.path !== path))

  // Neu geladen wird nur, wenn sich das Dokument ändert. Der Schlüssel als $derived ist nötig:
  // die Props kommen als Ausdruck wie doc.id vom Elternbaustein, und jede Aktualisierung der
  // Liste liefert dort ein neues Objekt. Ohne diese Stufe lud die Leiste nach jedem Speichern neu
  // und baute alle Felder neu auf (das Datumsfeld verlor mitten im Tippen den Fokus).
  let loadKey = $derived(id ? 'id:' + id : area + ':' + path)

  $effect(() => {
    const key = loadKey
    untrack(() => {
      doc = null
      wantedTags = null
      error = ''
      expanded = false
    })
    const current = () => untrack(() => loadKey)
    // Listen laden, ohne dass ihr Fertigwerden diese Abfrage noch einmal auslöst.
    untrack(ensureDocData)
    untrack(() => (id ? getDocById(id) : getDoc(area, path)))
      .then((d) => {
        if (key !== current()) return
        doc = d
        title = d.title || ''
        note = d.note || ''
      })
      .catch(() => {
        // Ohne Sicht Dokumente auf dem Server bleibt der Abschnitt einfach weg.
      })
  })

  // Gespeichert wird nacheinander, damit keine Antwort eine spätere Eingabe zurücksetzt. Ziel ist
  // immer das hier geladene Dokument, nie die Prop id: sie zeigt beim Wechsel der Auswahl schon
  // auf das nächste.
  let chain = Promise.resolve()
  function save(fields) {
    chain = chain.then(() => store(fields))
    return trackSave(chain)
  }

  async function store(fields) {
    if (!canWrite) return
    saving = true
    error = ''
    const before = doc
    const sent = { title, note }
    try {
      doc = doc.id ? await updateDocById(doc.id, fields) : await updateDoc(doc.areaId ?? area, doc.path ?? path, fields)
      // Felder folgen dem Server, außer es steht inzwischen eine noch nicht gespeicherte Eingabe da.
      if (title === sent.title && ('title' in fields || title === (before.title || ''))) title = doc.title || ''
      if (note === sent.note && ('note' in fields || note === (before.note || ''))) note = doc.note || ''
      onchanged?.(doc)
    } catch (err) {
      error = errorText(err)
    } finally {
      saving = false
    }
  }

  // Kategorien des Dokuments, an denen Rechte vergeben werden (private Schlagworte nicht).
  let grantLinks = $derived.by(() => {
    if (!doc || !isAdmin) return []
    const out = []
    const corr = docData.correspondents.find((c) => c.id === doc.correspondentId)
    if (corr) out.push({ kind: 'correspondents', id: corr.id, label: corr.name, icon: 'users' })
    const type = docData.types.find((x) => x.id === doc.docTypeId)
    if (type) out.push({ kind: 'types', id: type.id, label: type.name, icon: 'file' })
    for (const tag of docData.tags.filter((x) => !x.private && (doc.tagIds || []).includes(x.id))) {
      out.push({ kind: 'tags', id: tag.id, label: tag.name, icon: 'tag' })
    }
    const sp = docData.storagePaths.find((x) => x.id === doc.storagePathId && !x.private)
    if (sp) out.push({ kind: 'storagepaths', id: sp.id, label: sp.name, icon: 'folder' })
    return out
  })

  let sentTitle = null
  function saveTitle() {
    if (!doc || title === (doc.title || '') || title === sentTitle) return
    sentTitle = title
    return save({ title }).then(() => (sentTitle = null))
  }

  let sentNote = null
  function saveNote() {
    if (!doc || note.trim() === (doc.note || '') || note === sentNote) return
    sentNote = note
    return save({ note }).then(() => (sentNote = null))
  }
  // flush sichert offene Eingaben (Titel, Notiz) und wartet auf laufende Speicherungen. Liefert den
  // gespeicherten Stand, null, wenn zuletzt etwas scheiterte.
  export async function flush() {
    await chain
    await saveTitle()
    await saveNote()
    await chain
    return error ? null : doc
  }

  // Vorschläge für ein Dokument im Eingang. Titel, Korrespondent, Datum und Typ stehen schon in den
  // Feldern; offen sind nur Schlagworte und Speicherpfad.
  let inInbox = $derived(filing && doc?.status === 'inbox' && canWrite)
  let tagSug = $derived(inInbox ? openTagSuggestion({ ...doc, tagIds }, skippedTagSuggestions.has(doc.id)) : { ids: [], auto: false })
  let sugKnown = $derived(tagSug.ids.filter((x) => docData.tags.some((y) => y.id === x)))
  function setTags(ids) {
    // Von Hand geleert heißt: keine, auch nicht die vorgeschlagenen. Kommt eins dazu, solange der
    // Vorschlag von selbst gilt, bleibt er dabei (wie auf der Eingangskarte).
    if (inInbox && !ids.length) skippedTagSuggestions.add(doc.id)
    saveTags(tagSug.auto && ids.length ? [...new Set([...tagSug.ids, ...ids])] : ids)
  }
  function saveTags(ids) {
    wantedTags = ids
    save({ tagIds: ids }).then(() => wantedTags === ids && (wantedTags = null))
  }
  let autoSP = $derived(inInbox ? autoStoragePath({ ...doc, storagePathId: 0 }, doc.correspondentId, tagSug.auto ? tagSug.ids : tagIds, docData, doc.docTypeId) : 0)
  let sugSP = $derived(inInbox && doc.suggestion?.storagePathId !== doc.storagePathId ? storagePathName(docData.storagePaths, doc.suggestion?.storagePathId) : '')

  // Wechselt die Auswahl, solange der Cursor noch in Titel oder Notiz steht, geht die
  // Eingabe nicht verloren.
  onDestroy(() => {
    if (!canWrite) return
    saveTitle()
    saveNote()
  })
</script>

{#if collapsed}
  {#if canWrite}
    <div class="optin">
      <button onclick={() => (expanded = true)}><Icon name="file-text" size={16} />{t('docs.treatAsDocument')}</button>
      <p class="dim">{t('docs.treatAsDocumentHint')}</p>
    </div>
  {/if}
{:else if doc}
  {#if heading}<h4>
    {t('docs.document')}
    {#if doc.status === 'inbox'}<span class="badge">{t('docs.statusInbox')}</span>{/if}
    {#if doc.ocr === 'pending' || doc.ocr === 'queued'}<span class="badge dim">{t('docs.ocrPending')}</span>{/if}
    {#if doc.ocr === 'waiting'}<span class="badge dim">{t('docs.ocrWaiting')}</span>{/if}
    {#if doc.ocr === 'failed'}<span class="badge bad">{t('docs.ocrFailed')}</span>{/if}
  </h4>{/if}
  <div class="meta">
    <OcrNotice {doc} {canWrite} onretried={(d) => { doc = d; onchanged?.(d) }} />
    <label>{t('docs.title')}
      <input bind:value={title} disabled={!canWrite} placeholder={t('docs.titleHint')} onblur={saveTitle} onkeydown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
    </label>
    <div class="field">
      <span class="lbl">{t('docs.correspondent')}</span>
      <CorrespondentPicker value={doc.correspondentId} disabled={!canWrite} onchange={(id) => save({ correspondentId: id })} />
    </div>
    {#if docData.types.length}
      <div class="field">
        <span class="lbl">{t('doctypes.type')}</span>
        <DocTypePicker value={doc.docTypeId} disabled={!canWrite} onchange={(id) => save({ docTypeId: id })} />
      </div>
    {/if}
    <label>{t('docs.date')}
      <DateInput value={doc.date} disabled={!canWrite} onchange={(v) => save({ date: v })} />
    </label>
    {#if inInbox && doc.date && doc.suggestion?.date === doc.date}<p class="dim small under">{t(doc.suggestion.dateFromFile ? 'docs.dateFromFile' : 'docs.dateDetected', { date: formatDocDate(doc.date) })}</p>{/if}
    <div class="field">
      <span class="lbl">{t('docs.tags')}</span>
      <TagPicker value={tagIds} disabled={!canWrite} onchange={setTags} />
      {#if sugKnown.length}
        <div class="sug">
          <span>{t('docs.suggested')}:</span>
          <TagChips ids={sugKnown} small />
          <span class="sug-do">
            <button class="link" data-write onclick={() => saveTags([...tagIds, ...sugKnown])}><Icon name="check" size={14} />{t('docs.takeSuggestion')}</button>
            <button class="link" onclick={() => skippedTagSuggestions.add(doc.id)}><Icon name="close" size={14} />{t('docs.dropSuggestion')}</button>
          </span>
          {#if tagSug.auto}<p class="small">{t('docs.suggestedTagsHint')}</p>{/if}
        </div>
      {/if}
    </div>
    <div class="field"><NoteField bind:value={note} disabled={!canWrite} oncommit={saveNote} /></div>
    {#if inInbox && docData.storagePaths.length}
      <div class="field">
        <StoragePathSelect value={doc.storagePathId || 'auto'} autoId={autoSP} onchange={(v) => save({ storagePathId: v === 'auto' ? 0 : Number(v) })} />
        {#if sugSP}
          <div class="sug">
            <span>{t('docs.suggested')}: <strong>{sugSP}</strong></span>
            <button class="link" data-write onclick={() => save({ storagePathId: doc.suggestion.storagePathId })}><Icon name="check" size={14} />{t('docs.takeSuggestion')}</button>
          </div>
        {/if}
      </div>
    {:else if docData.storagePaths.length}
      <label>{t('storage.ofDocument')}
        <select value={doc.storagePathId || 0} disabled={!canWrite} onchange={(e) => save({ storagePathId: Number(e.currentTarget.value) })}>
          <option value={0}>{t('storage.noneChosen')}</option>
          {#each docData.storagePaths as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
        </select>
      </label>
    {/if}
    {#if isAdmin && doc.id}
      <div class="field">
        <span class="lbl">{t('docgrants.access')}</span>
        {#if grantLinks.length}
          <p class="small">{t('docgrants.docHint')}</p>
          <div class="links">
            {#each grantLinks as g (g.kind + g.id)}
              <button class="link" onclick={() => navigate(manageRoute(g.kind, g.id))} title={t('docgrants.button')}><Icon name={g.icon} size={14} />{g.label}</button>
            {/each}
          </div>
        {:else}
          <p class="small">{t('docgrants.docNone')}</p>
        {/if}
      </div>
    {/if}
    {#if moved}<p class="dim small">{t('storage.movedTo', { path: doc.path })}</p>{/if}
    {#each doc.warnings || [] as w (w)}<p class="error small">{t('error.' + w)}</p>{/each}
    {#if saving}<p class="dim small">{t('editor.saving')}</p>{/if}
    {#if error}<p class="error small">{error}</p>{/if}
  </div>
{/if}

<style>
  .optin {
    margin-top: 14px;
  }

  .optin button {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }

  .optin p {
    margin: 6px 0 0;
    font-size: 0.85rem;
  }

  h4 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 16px 14px 8px;
    font-size: 0.95rem;
  }

  .badge {
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.74rem;
    font-weight: 600;
  }

  .badge.dim {
    background: var(--surface-2);
    color: var(--text-dim);
  }

  .badge.bad {
    background: color-mix(in srgb, var(--danger) 20%, transparent);
    color: var(--danger);
  }

  .meta {
    padding: 0 14px;
  }

  .meta label,
  .field {
    display: block;
    margin-bottom: 10px;
    font-size: 0.85rem;
    color: var(--text-dim);
  }

  .lbl {
    display: block;
    margin-bottom: 4px;
  }

  .meta select {
    display: block;
    margin-top: 4px;
  }

  .meta input,
  .meta :global(input[type='date']) {
    margin-top: 4px;
    padding: 8px 10px;
  }

  .meta input:disabled,
  .meta :global(input[type='date']:disabled) {
    background: none;
    border-style: dashed;
  }

  .small {
    font-size: 0.8rem;
    margin: 0;
  }

  .under {
    margin: -6px 0 10px;
  }

  /* Vorschlag unter dem Feld: gestrichelt, weil noch nicht gesetzt. */
  .sug {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 6px;
    padding: 6px 8px;
    border: 1px dashed var(--border);
    border-radius: 8px;
    font-size: 0.8rem;
  }

  .sug strong {
    color: var(--text);
    font-weight: 600;
  }

  .sug-do {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .sug p {
    flex-basis: 100%;
  }

  .links {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }

  .link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 10px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--surface-2);
    color: var(--text);
    font-size: 0.8rem;
  }
</style>
