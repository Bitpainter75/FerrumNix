<script>
  import DateInput from '../DateInput.svelte'
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { imgready } from '../../lib/imgready.js'
  // Ein Dokument im Eingang: Vorschaubild, daneben der Vorschlag aus Regeln und Datumserkennung,
  // alles direkt änderbar. "Ablegen" übernimmt die Angaben und verschiebt die Datei in den
  // Zielordner; "Später" lässt sie für diesmal liegen.
  import { autoStoragePath, storagePathName, targetPreviewRequest, targetKey, targetDisplay } from '../../lib/storagepaths.js'
  import { untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import TagPicker from './TagPicker.svelte'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import DocTypePicker from './DocTypePicker.svelte'
  import OcrNotice from './OcrNotice.svelte'
  import NoteField from './NoteField.svelte'
  import NoteMark from './NoteMark.svelte'
  import PdfEditor from '../files/PdfEditor.svelte'
  import ImageEditor from '../files/ImageEditor.svelte'
  import { pdfTools } from '../../lib/pdf.js'
  import { fileDoc, updateDocById, previewDocTarget, docTitle, formatDocDate, bulkDocs, docThumbUrl, docThumbSrcset, docEditKind } from '../../lib/docs.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { thumbUrl, thumbSrcset, hasThumb } from '../../lib/files.js'
  import { sizesOf, edgeMax } from '../../lib/srcset.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { iconFor } from '../files/icons.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { calendarLink } from '../../lib/calendar.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { nativeTarget } from './ctxtarget.js'
  import RulesDialog from './RulesDialog.svelte'
  import DuplicateCompare from './DuplicateCompare.svelte'
  import { ruleFromDoc, loadMatchedRule } from '../../lib/rulefromdoc.js'

  // onopenother(doc): ein anderes Dokument (das Vorhandene einer Dublette) im Betrachter zeigen.
  let { doc, areas, isAdmin = false, onfiled, onopen, onopenother, onlater, onchanged } = $props()

  // Startwerte: was am Dokument schon gesetzt ist, sonst der Vorschlag. Danach gehört der Stand
  // der Karte; ein neu geladenes Dokument erzeugt eine neue Karte.
  const init = untrack(() => {
    const s = doc.suggestion || {}
    return {
      title: doc.title || s.title || '',
      correspondentId: doc.correspondentId || s.correspondentId || 0,
      docTypeId: doc.docTypeId || s.docTypeId || 0,
      date: doc.date || s.date || '',
      tagIds: doc.tagIds?.length ? doc.tagIds : s.tagIds || [],
      // Speicherpfad: auto (am Dokument, aus Regel, Korrespondent oder Schlagwort) oder eine
      // Nummer. Abgelegt wird nur über einen Speicherpfad; er bestimmt Ordner und Dateinamen.
      storage: doc.storagePathId || s.storagePathId || 'auto',
    }
  })
  let title = $state(init.title)
  let correspondentId = $state(init.correspondentId)
  let docTypeId = $state(init.docTypeId)
  let date = $state(init.date)
  let tagIds = $state(init.tagIds)
  let storage = $state(init.storage)

  // Die Notiz speichert gleich beim Verlassen des Felds, nicht erst beim Ablegen: sie ist auch für
  // Dokumente da, die vorerst liegen bleiben. savedNote ist der gespeicherte Stand.
  let note = $state(untrack(() => doc.note || ''))
  let savedNote = $state(untrack(() => doc.note || ''))
  async function saveNote() {
    if (!doc.id || note.trim() === savedNote) return
    error = ''
    try {
      const d = await updateDocById(doc.id, { note })
      savedNote = d.note || ''
      window.dispatchEvent(new CustomEvent('fnx-doc-updated', { detail: { id: d.id, note: savedNote } }))
    } catch (err) {
      error = errorText(err)
    }
  }

  let busy = $state(false)
  let error = $state('')
  let thumbFailed = $state(false)

  let suggested = $derived((doc.suggestion?.ruleIds || []).length > 0)
  // Speicherpfad, der beim Ablegen gilt; ohne einen geht Ablegen nicht.
  let autoSP = $derived(autoStoragePath(doc, correspondentId, tagIds, docData, docTypeId))
  let effectiveSP = $derived(storage === 'auto' ? autoSP : Number(storage) || 0)
  let canWrite = $derived(doc.level >= 2)

  // Wohin das Dokument beim Ablegen geht: der Server rechnet mit den Angaben der Karte (auch
  // ungespeicherten), kurz nach jeder Änderung. Während er rechnet, bleibt der letzte Stand
  // stehen; ohne Speicherpfad gibt es keine Zeile.
  let target = $state(null)
  let targetReq = $derived(
    targetPreviewRequest(doc, { title, correspondentId, docTypeId, date, tagIds, storagePathId: effectiveSP }),
  )
  let targetSeq = 0
  $effect(() => {
    const req = targetReq
    const key = targetKey(req)
    const seq = ++targetSeq
    if (!req || offline.active) {
      target = null
      return
    }
    if (target?.key === key) return
    const timer = setTimeout(async () => {
      try {
        const res = await previewDocTarget(req)
        if (seq === targetSeq) target = res?.path ? { ...res, key } : null
      } catch {
        if (seq === targetSeq) target = null
      }
    }, 300)
    return () => clearTimeout(timer)
  })
  let targetParts = $derived(target ? targetDisplay(target.path) : null)
  let targetArea = $derived(target ? areaLabel((areas || []).find((a) => a.id === target.areaId)) || target.area : '')
  // PDF (wenn der Server die Werkzeuge hat) bzw. Bild bearbeiten, über das Recht am Dokument.
  let pdfOk = $state(false)
  let editingPages = $state(false)
  let editKind = $derived(docEditKind(doc, pdfOk))
  pdfTools().then((r) => (pdfOk = !!r.available))

  // Regel aus dieser Karte (Issue 16): neu mit den Angaben, wie sie gerade auf der Karte stehen,
  // oder die Regel öffnen, die den Vorschlag geliefert hat.
  let ruleEdit = $state(null)
  function newRule() {
    const corr = docData.correspondents.find((c) => c.id === correspondentId)
    const sp = storage === 'auto' ? 0 : Number(storage) || 0
    ruleEdit = {
      initial: ruleFromDoc(doc, { correspondentId, docTypeId, tagIds, storagePathId: sp }, { correspondent: corr?.name, fallbackName: title || docTitle(doc) }),
      hint: t('docs.ruleFromDocHint'),
    }
  }
  async function editRule() {
    error = ''
    try {
      const res = await loadMatchedRule(doc, isAdmin)
      if (res.error) error = t('error.' + res.error)
      else ruleEdit = { initial: res.rule, hint: '' }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function file() {
    // Eine Dublette wird nicht abgelegt (der Server weist es ab, Knopf und Menü fehlen dann).
    if (doc.duplicateOf) return
    busy = true
    error = ''
    try {
      const filed = await fileDoc({
        area: doc.areaId,
        path: doc.path,
        title,
        correspondentId,
        docTypeId,
        date,
        tagIds,
        note: note.trim() === savedNote ? undefined : note,
        storagePathId: storage === 'auto' ? undefined : Number(storage),
      })
      onfiled?.(filed)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  // Dokument verwerfen (bei Dubletten wie bei jedem anderen, Issue 14): die Datei geht in den
  // Papierkorb. Fehlt die Datei schon, entfernt der Server nur den Eintrag (Issue 15).
  async function deleteDoc() {
    const msg = doc.duplicateOf ? t('docs.deleteDuplicateConfirm') : t('docs.deleteInboxConfirm', { name: title || docTitle(doc) })
    if (!(await askConfirm(msg, { danger: true, okLabel: t('files.delete') }))) return
    error = ''
    try {
      const res = await bulkDocs([doc.id], 'delete')
      // Mit Code, damit der Fehler übersetzt erscheint statt "Etwas ist schiefgegangen".
      if (res.errors?.length) throw { code: res.errors[0].error }
      onfiled?.(doc)
    } catch (err) {
      error = errorText(err)
    }
  }

  let comparing = $state(false)
  // Gelöschtes aus dem Vergleich meldet die Karte erst beim Schließen weiter: die Ansicht springt
  // zur nächsten Dublette, und ein Neuladen der Liste nähme sie mit der Karte weg.
  let compareGone = { self: false, other: false }
  function closeCompare() {
    comparing = false
    const g = compareGone
    compareGone = { self: false, other: false }
    if (g.self) onfiled?.(doc)
    else if (g.other) onchanged?.()
  }

  function openExisting() {
    const o = doc.duplicateOf
    onopenother?.({ id: o.id, areaId: o.areaId, path: o.path, name: o.path.split('/').pop(), title: o.title })
  }

  function areaLabel(a) {
    if (!a) return ''
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  }

  // Texterkennung eines wartenden Bildes anstoßen (cfg.docs.ocrImages, Issue 10).
  async function recognize() {
    busy = true
    error = ''
    try {
      const res = await bulkDocs([doc.id], 'recognize')
      if (res.errors?.length) error = errorText({ code: res.errors[0].error })
      else onchanged?.()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  // Kontextmenü der Karte (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der Karte
  // und denselben Bedingungen; in Eingabefeldern bleibt das Menü des Browsers.
  let ctx = $state(null)
  function cardMenu(e) {
    if (e) e.preventDefault()
    const items = [{ icon: 'eye', label: t('files.open'), action: () => onopen?.(doc) }]
    if (editKind) items.push({ icon: editKind === 'pdf' ? 'pages' : 'crop', label: t(editKind === 'pdf' ? 'pdf.edit' : 'image.edit'), action: () => (editingPages = true) })
    if (canWrite && doc.ocr === 'waiting') items.push({ icon: 'scan', label: t('docs.recognize'), action: recognize })
    if (hasSection('calendar')) items.push({ icon: 'calendar', label: t('calendar.fromDocument'), action: () => navigate(calendarLink({ doc: { area: doc.areaId, path: doc.path } })) })
    if (doc.duplicateOf) items.push({ icon: 'copy', label: t('docs.compare'), action: () => (comparing = true) })
    if (doc.duplicateOf) items.push({ icon: 'eye', label: t('docs.openExisting'), action: openExisting })
    items.push({ icon: 'wand', label: t('docs.ruleFromDoc'), action: newRule })
    if (suggested) items.push({ icon: 'edit', label: t('docs.editMatchedRule'), action: editRule })
    items.push({ divider: true })
    items.push({ icon: 'clock', label: t('docs.later'), action: () => onlater?.(doc) })
    if (canWrite && !doc.duplicateOf) items.push({ icon: 'check', label: t('docs.file'), disabled: busy || !effectiveSP, action: file })
    if (canWrite) {
      items.push({ divider: true })
      items.push({ icon: 'trash', label: doc.duplicateOf ? t('docs.deleteDuplicate') : t('files.delete'), danger: true, action: deleteDoc })
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title || docTitle(doc), items }
  }
</script>

<article class="card inbox-card" oncontextmenu={(e) => !nativeTarget(e) && cardMenu(e)} use:longpress={(ev) => !nativeTarget(ev) && cardMenu(null)}>
  <button class="preview" onclick={() => onopen?.(doc)} title={t('files.open')}>
    {#if hasThumb(doc.name) && !thumbFailed}
      {#if doc.id}
        <img use:imgready src={docThumbUrl(doc.id, 256, doc.mtime)} srcset={docThumbSrcset(doc.id, doc.mtime, { aspect: 0.71, max: edgeMax(offline.active) })} sizes={sizesOf('(max-width: 720px) 100vw, 180px')} alt="" loading="lazy" onerror={() => (thumbFailed = true)} />
      {:else}
        <img use:imgready src={thumbUrl(doc.areaId, doc.path, 256)} srcset={thumbSrcset(doc.areaId, doc.path, 0, { aspect: 0.71, max: edgeMax(offline.active) })} sizes={sizesOf('(max-width: 720px) 100vw, 180px')} alt="" loading="lazy" onerror={() => (thumbFailed = true)} />
      {/if}
    {:else}
      <Icon name={iconFor(doc.name)} size={44} />
    {/if}
    {#if doc.ocr === 'pending' || doc.ocr === 'queued'}<span class="state">{t('docs.ocrPending')}</span>{/if}
    {#if doc.ocr === 'waiting'}<span class="state">{t('docs.ocrWaiting')}</span>{/if}
    {#if doc.ocr === 'failed'}<span class="state bad">{t('docs.ocrFailed')}</span>{/if}
  </button>

  <div class="form">
    <div class="head">
      <span class="dim small file">{doc.name}</span>
      <NoteMark note={savedNote} />
      {#if suggested}<span class="badge">{t('docs.suggested')}</span>{/if}
      {#if doc.duplicateOf}<span class="badge dup">{t('docs.duplicate')}</span>{/if}
    </div>
    <OcrNotice {doc} {canWrite} onretried={() => onchanged?.()} />
    {#if doc.duplicateOf}
      <div class="dupnote">
        <span>{t('docs.duplicateOf', { name: doc.duplicateOf.title || doc.duplicateOf.path })}</span>
        {#if doc.duplicateOf.path}<span class="where dim small">{t('docs.duplicateWhere')} {areaLabel((areas || []).find((a) => a.id === doc.duplicateOf.areaId)) || ''} / {doc.duplicateOf.path}</span>{/if}
        <button onclick={() => (comparing = true)}><Icon name="copy" size={16} /> {t('docs.compare')}</button>
        <button onclick={openExisting}><Icon name="eye" size={16} /> {t('docs.openExisting')}</button>
        {#if canWrite}<button class="danger-text" onclick={deleteDoc}><Icon name="trash" size={16} /> {t('docs.deleteDuplicate')}</button>{/if}
      </div>
    {/if}
    <input class="title" bind:value={title} placeholder={docTitle(doc)} disabled={!canWrite} aria-label={t('docs.title')} />
    <div class="grid">
      <div>
        <span class="lbl">{t('docs.correspondent')}</span>
        <CorrespondentPicker value={correspondentId} disabled={!canWrite} onchange={(id) => (correspondentId = id)} />
      </div>
      <div>
        <span class="lbl">{t('docs.date')}</span>
        <DateInput value={date} disabled={!canWrite} onchange={(v) => (date = v)} aria-label={t('docs.date')} />
      </div>
      {#if docData.types.length}
        <div>
          <span class="lbl">{t('doctypes.type')}</span>
          <DocTypePicker value={docTypeId} disabled={!canWrite} onchange={(id) => (docTypeId = id)} />
        </div>
      {/if}
    </div>
    <div>
      <span class="lbl">{t('docs.tags')}</span>
      <TagPicker value={tagIds} disabled={!canWrite} onchange={(ids) => (tagIds = ids)} />
    </div>
    <NoteField bind:value={note} disabled={!canWrite} oncommit={saveNote} />
    <label class="storage" class:missing={!effectiveSP}>
      <span class="lbl">{t('storage.ofDocument')}</span>
      <select bind:value={storage} disabled={!canWrite}>
        {#if autoSP}
          <option value="auto">{t('storage.autoNamed', { name: storagePathName(docData.storagePaths, autoSP) })}</option>
        {:else}
          <option value="auto" disabled>{t('storage.choose')}</option>
        {/if}
        {#each docData.storagePaths as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
      </select>
    </label>
    {#if effectiveSP && target}
      <p class="target small" aria-live="polite">
        <span class="dim">{t('storage.willFileTo')}</span>
        <span class="where"><span class="tarea">{targetArea}</span> / <span class="mono">{#if targetParts.dir}{targetParts.dir}/{/if}<strong>{targetParts.file}</strong></span></span>
        {#if target.taken}<span class="dim">{t('storage.nameTaken')}</span>{/if}
      </p>
    {/if}
    {#if !effectiveSP && canWrite}<p class="dim small">{docData.storagePaths.length ? t('storage.requiredHint') : t('storage.noneYetHint')}</p>{/if}
    {#if doc.ocr === 'waiting' && canWrite}<p class="dim small">{t('docs.ocrWaitingHint')}</p>{/if}
    {#if date && doc.suggestion?.date === date}<p class="dim small">{t(doc.suggestion.dateFromFile ? 'docs.dateFromFile' : 'docs.dateDetected', { date: formatDocDate(date) })}</p>{/if}
    {#if error}<p class="error small">{error}</p>{/if}
    <div class="actions">
      {#if editKind}<button onclick={() => (editingPages = true)}><Icon name={editKind === 'pdf' ? 'pages' : 'crop'} size={16} /> {t(editKind === 'pdf' ? 'pdf.edit' : 'image.edit')}</button>{/if}
      {#if canWrite && doc.ocr === 'waiting'}<button disabled={busy} onclick={recognize} title={t('docs.recognizeHint')} data-write><Icon name="scan" size={16} /> {t('docs.recognize')}</button>{/if}
      {#if hasSection('calendar')}<button onclick={() => navigate(calendarLink({ doc: { area: doc.areaId, path: doc.path } }))} title={t('calendar.fromDocument')}><Icon name="calendar" size={16} /> {t('calendar.fromDocumentShort')}</button>{/if}
      {#if suggested}
        <button onclick={editRule} title={t('docs.editMatchedRule')}><Icon name="wand" size={16} /> {t('docs.ruleShort')}</button>
      {:else}
        <button onclick={newRule} title={t('docs.ruleFromDoc')}><Icon name="wand" size={16} /> {t('docs.ruleShort')}</button>
      {/if}
      {#if canWrite && !doc.duplicateOf}<button class="danger-text del" onclick={deleteDoc}><Icon name="trash" size={16} /> {t('files.delete')}</button>{/if}
      <button onclick={() => onlater?.(doc)}>{t('docs.later')}</button>
      {#if canWrite && !doc.duplicateOf}<button class="accent" disabled={busy || !effectiveSP} onclick={file}><Icon name="check" size={16} /> {t('docs.file')}</button>{/if}
    </div>
  </div>
</article>

{#if comparing}
  <DuplicateCompare
    {doc}
    {areas}
    onclose={closeCompare}
    onopen={(d) => (d.id === doc.id ? onopen?.(doc) : onopenother?.(d))}
    ondeleted={(id) => (id === doc.id ? (compareGone.self = true) : (compareGone.other = true))}
  />
{/if}

{#if ruleEdit}
  <RulesDialog me={{ isAdmin }} {areas} initial={ruleEdit.initial} hint={ruleEdit.hint} sample={doc} onclose={() => (ruleEdit = null)} />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editingPages && editKind === 'pdf'}
  <PdfEditor
    area={doc.areaId}
    path={doc.path}
    name={doc.path.split('/').pop()}
    mtime={doc.mtime || 0}
    doc={doc.id}
    onclose={() => (editingPages = false)}
    ondone={() => {
      editingPages = false
      onchanged?.()
    }}
  />
{:else if editingPages && editKind === 'image'}
  <ImageEditor
    area={doc.areaId}
    path={doc.path}
    name={doc.path.split('/').pop()}
    mtime={doc.mtime || 0}
    doc={doc.id}
    onclose={() => (editingPages = false)}
    ondone={() => {
      editingPages = false
      onchanged?.()
    }}
  />
{/if}


<style>
  .inbox-card {
    display: grid;
    grid-template-columns: 180px minmax(0, 1fr);
    gap: 16px;
    padding: 14px;
  }

  .preview {
    position: relative;
    display: grid;
    place-items: center;
    align-self: start;
    aspect-ratio: 3 / 4;
    padding: 0;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text-dim);
    cursor: zoom-in;
  }

  .preview img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: top;
  }

  .state {
    position: absolute;
    left: 6px;
    bottom: 6px;
    padding: 2px 8px;
    border-radius: 999px;
    background: var(--surface);
    color: var(--text-dim);
    font-size: 0.74rem;
  }

  .state.bad {
    color: var(--danger);
  }

  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .file {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .badge {
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.74rem;
    font-weight: 600;
  }

  .title {
    margin: 0;
    font-size: 1.05rem;
    font-weight: 600;
  }

  .grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 170px;
    gap: 10px;
  }

  label {
    margin: 0;
  }

  .lbl {
    display: block;
    margin-bottom: 4px;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .grid :global(input[type='date']) {
    margin: 0;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .small {
    font-size: 0.8rem;
    margin: 0;
  }

  @media (max-width: 720px) {
    .inbox-card {
      grid-template-columns: minmax(0, 1fr);
    }

    .preview {
      aspect-ratio: auto;
      height: 180px;
    }

    .grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }

  .badge.dup {
    background: color-mix(in srgb, var(--danger, #e74c3c) 18%, transparent);
    color: var(--danger, #e74c3c);
  }

  .dupnote {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 8px;
    background: color-mix(in srgb, var(--danger, #e74c3c) 10%, transparent);
    font-size: 0.88rem;
  }

  .dupnote .where {
    flex-basis: 100%;
    overflow-wrap: anywhere;
  }

  .dupnote span {
    flex: 1;
    min-width: 160px;
  }

  .dupnote button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .danger-text {
    color: var(--danger);
  }

  /* Löschen steht abgesetzt links, weg von Ablegen. */
  .actions .del {
    margin-right: auto;
  }

  .storage {
    display: flex;
    flex-direction: column;
    margin: 0;
  }

  /* Ziel des Ablegens: ruhig, Pfad in Mono, lange Pfade brechen um. */
  .target {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 6px;
    margin: -4px 0 0;
    line-height: 1.45;
    min-width: 0;
  }

  .target .where {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .target .mono {
    font-family: var(--font-mono);
    font-size: 0.95em;
  }

  .target strong {
    font-weight: 600;
  }

  /* Ohne Speicherpfad kein Ablegen: das Feld zeigt es. */
  .storage.missing select {
    border-color: var(--danger);
  }
</style>
