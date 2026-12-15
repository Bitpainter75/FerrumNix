<script>
  // Detailleiste der Sicht Dokumente: bei genau einem ausgewählten Dokument Vorschau, Angaben
  // (Größe, Eingang, Ort, Dublette) und die änderbaren Angaben aus DocMeta (mit Recht
  // Bearbeiten, sonst nur lesend), dazu Öffnen, Herunterladen, Im Ordner zeigen, Termin und
  // Offline, Link teilen (Recht Bearbeiten) und Per Mail senden (Postfach mit SMTP). Alles über die Nummer des Dokuments (/docs/{id}/...), weil ein Recht nur an einer
  // Kategorie kein Ordnerrecht gibt. Bei mehreren eine knappe Zusammenfassung. Aufbau und Lage
  // wie die Detailleiste der Ablage (files/Details.svelte), eigene Breite "doc-details".
  import { hasSection } from '../../lib/navstate.svelte.js'
  import Icon from '../Icon.svelte'
  import Resizer from '../Resizer.svelte'
  import DocMeta from './DocMeta.svelte'
  import FilingBar from './FilingBar.svelte'
  import BulkFilingBar from './BulkFilingBar.svelte'
  import BulkSummary from './BulkSummary.svelte'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { offline, isMarked, mark, unmark } from '../../lib/offlinestore.svelte.js'
  import { docTitle, docThumbUrl, docThumbSrcset, docFileUrl, bulkDocs } from '../../lib/docs.js'
  import { hasThumb, parentPath } from '../../lib/files.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { calendarLink } from '../../lib/calendar.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ShareDialog from '../files/ShareDialog.svelte'
  import { canShareLinks } from '../../lib/shares.js'
  import { canSendMail, mailDocsPath } from '../../lib/docmail.js'
  import { onMount } from 'svelte'
  import RulesDialog from './RulesDialog.svelte'
  import DuplicateCompare from './DuplicateCompare.svelte'
  import { ruleFromDoc, loadMatchedRule, matchedRuleId } from '../../lib/rulefromdoc.js'
  import { docData } from '../../lib/docstore.svelte.js'

  // docs: die ausgewählten Dokumente (Einträge der Liste); areas für den Namen des Bereichs.
  // onopen(doc) zeigt ein Dokument im Betrachter, ongoto(area, dir) öffnet den Ordner,
  // onchanged(doc) meldet einen gespeicherten Stand.
  // onfiled(id, doc): aus der Leiste abgelegt; die Liste wählt dann das nächste Dokument.
  // editKind(doc) nennt den passenden Editor ('pdf', 'image' oder null), onedit(doc) öffnet ihn.
  // onbulk(mode) öffnet bei mehreren den Dialog der Massenbearbeitung, onfilemany(fields) legt sie ab.
  // preview: Vorschaubild zeigen; neben Kacheln am Rechner nicht, dort steht es schon größer.
  let { docs = [], areas = [], isAdmin = false, onclose, onopen, ongoto, onchanged, onfiled = null, editKind = null, onedit = null, onbulk = null, onfilemany = null, preview = true } = $props()

  let doc = $derived(docs.length === 1 ? docs[0] : null)
  let ek = $derived(doc ? editKind?.(doc) : null)
  // Dokument im Eingang, das sich von hier ablegen lässt (Issue 33: in den Kacheln fehlte das).
  let meta = $state(null)
  let canFile = $derived(!!onfiled && !!doc?.id && doc.status === 'inbox' && (doc.level || 0) >= 2)
  let canFileMany = $derived(!!onfilemany && docs.length > 1 && docs.some((d) => d.status === 'inbox'))
  let sharing = $state(null)
  let canMail = $state(false)
  onMount(async () => {
    canMail = await canSendMail()
  })
  let thumbFailed = $state(false)
  $effect(() => {
    doc?.id
    thumbFailed = false
  })

  const date = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')

  function areaName(id, fallback) {
    const a = areas.find((x) => x.id === id)
    if (!a) return fallback || ''
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  }

  let place = $derived.by(() => {
    if (!doc) return ''
    const dir = parentPath(doc.path)
    const name = areaName(doc.areaId, doc.areaName)
    return dir ? name + ' / ' + dir : name
  })

  // Offline lesen wie in der Auswahlleiste: das Dokument samt Datei auf diesem Gerät.
  let offlineItem = $derived(
    doc ? { kind: 'doc', area: doc.areaId, path: doc.path, docId: doc.id, mtime: doc.mtime, size: doc.size, name: doc.title || doc.path.split('/').pop() } : null,
  )
  let offlineOn = $derived(offlineItem ? isMarked(offlineItem) : false)
  function toggleOffline() {
    if (!offlineItem) return
    return offlineOn ? unmark(offlineItem) : mark(offlineItem)
  }

  // Regel aus diesem Dokument bzw. die Regel, die den Vorschlag geliefert hat (Issue 16).
  let ruleEdit = $state(null)
  let comparing = $state(false)
  let compareDeleted = false
  let ruleError = $state('')
  $effect(() => {
    doc?.id
    ruleError = ''
  })
  function newRule() {
    ruleError = ''
    const corr = docData.correspondents.find((c) => c.id === doc.correspondentId)
    ruleEdit = {
      initial: ruleFromDoc(doc, { correspondentId: doc.correspondentId, docTypeId: doc.docTypeId, tagIds: doc.tagIds, storagePathId: doc.storagePathId }, { correspondent: corr?.name, fallbackName: docTitle(doc) }),
      hint: t('docs.ruleFromDocHint'),
    }
  }
  // Texterkennung eines wartenden Bildes anstoßen (cfg.docs.ocrImages, Issue 10).
  async function recognize() {
    ruleError = ''
    try {
      const res = await bulkDocs([doc.id], 'recognize')
      if (res.errors?.length) throw { code: res.errors[0].error }
      window.dispatchEvent(new CustomEvent('fnx-docs-changed'))
    } catch (err) {
      ruleError = errorText(err)
    }
  }

  async function editRule() {
    ruleError = ''
    try {
      const res = await loadMatchedRule(doc, isAdmin)
      if (res.error) ruleError = t('error.' + res.error)
      else ruleEdit = { initial: res.rule, hint: '' }
    } catch (err) {
      ruleError = errorText(err)
    }
  }

  // Ort des vorhandenen Dokuments: Bereich / Ordner / Datei.
  let dupPlace = $derived.by(() => {
    const o = doc?.duplicateOf
    if (!o?.path) return ''
    return areaName(o.areaId) + ' / ' + o.path
  })

  function openDuplicate() {
    const o = doc.duplicateOf
    onopen?.({ id: o.id, areaId: o.areaId, path: o.path, title: o.title, name: o.path.split('/').pop(), level: 1 })
  }
</script>

<aside class="details card" style={panelStyle('doc-details')} aria-label={t('files.details')}>
  <Resizer name="doc-details" side="right" label={t('panel.resize')} />
  <!-- Gerollt wird innen, damit der Griff an der Kante beim Rollen stehen bleibt. -->
  <div class="scroll">
    <header>
      <span class="ico"><Icon name={doc ? 'file-text' : 'info'} /></span>
      <strong class="name" title={doc ? docTitle(doc) : ''}>{doc ? docTitle(doc) : docs.length > 1 ? t('docdetails.many', { n: docs.length }) : t('files.details')}</strong>
      <button class="close" onclick={onclose} aria-label={t('files.close')}><Icon name="close" /></button>
    </header>

    {#if docs.length > 1}
      <BulkSummary {docs} onedit={onbulk} filing={canFileMany} />
      {#if canMail}
        <div class="more pad">
          <button data-write onclick={() => navigate(mailDocsPath(docs.map((d) => d.id)))}><Icon name="mail" size={16} />{t('docmail.send')}</button>
        </div>
      {/if}
    {:else if !doc}
      <p class="dim pad">{t('docdetails.hint')}</p>
    {:else}
      {#if preview && doc.id && hasThumb(doc.path) && !thumbFailed}
        <button class="preview" onclick={() => onopen?.(doc)} title={t('files.open')}>
          <img src={docThumbUrl(doc.id, 512, doc.mtime)} srcset={docThumbSrcset(doc.id, doc.mtime, { aspect: 0.71 })} sizes="320px" alt="" onerror={() => (thumbFailed = true)} />
        </button>
      {/if}

      <div class="actions">
        <button onclick={() => onopen?.(doc)}><Icon name="eye" size={16} />{t('files.open')}</button>
        {#if doc.id}<a class="btn" href={docFileUrl(doc.id, true)} download><Icon name="download" size={16} />{t('files.download')}</a>{/if}
      </div>

      {#if doc.duplicateOf}
        <div class="dup" role="status">
          <span><strong>{t('docs.duplicate')}</strong>: {t('docs.duplicateOf', { name: doc.duplicateOf.title || doc.duplicateOf.path })}</span>
          {#if doc.duplicateOf.path}<span class="where">{t('docs.duplicateWhere')} {dupPlace}</span>{/if}
          <button class="link" onclick={() => (comparing = true)}>{t('docs.compare')}</button>
          <button class="link" onclick={openDuplicate}>{t('docs.openExisting')}</button>
        </div>
      {/if}

      <h4>{t('files.basicInfo')}</h4>
      <dl>
        <dt>{t('docs.status')}</dt><dd>{doc.status === 'inbox' ? t('docs.statusInbox') : t('docs.statusFiled')}</dd>
        <dt>{t('files.size')}</dt><dd>{formatBytes(doc.size)}</dd>
        {#if doc.addedAt}<dt>{t('docdetails.added')}</dt><dd>{date(doc.addedAt)}</dd>{/if}
        {#if doc.status !== 'inbox' && doc.filedAt}<dt>{t('docdetails.filed')}</dt><dd>{date(doc.filedAt)}</dd>{/if}
        <dt>{t('files.location')}</dt><dd class="path">{place}<br /><span class="dim">{doc.path.split('/').pop()}</span></dd>
      </dl>

      {#if doc.id}
        {#key doc.id}<DocMeta bind:this={meta} id={doc.id} {isAdmin} {onchanged} filing={canFile} />{/key}
      {/if}

      <div class="more">
        {#if ek}<button data-write onclick={() => onedit?.(doc)}><Icon name={ek === 'pdf' ? 'pages' : 'crop'} size={16} />{t(ek === 'pdf' ? 'pdf.edit' : 'image.edit')}</button>{/if}
        {#if doc.id && doc.status === 'inbox' && doc.ocr === 'waiting' && (doc.level || 0) >= 2}<button data-write title={t('docs.recognizeHint')} onclick={recognize}><Icon name="scan" size={16} />{t('docs.recognize')}</button>{/if}
        <button onclick={() => ongoto?.(doc.areaId, parentPath(doc.path))}><Icon name="folder" size={16} />{t('files.showInFolder')}</button>
        {#if hasSection('calendar')}<button onclick={() => navigate(calendarLink({ doc: { area: doc.areaId, path: doc.path } }))}><Icon name="calendar" size={16} />{t('calendar.fromDocument')}</button>{/if}
        {#if offline.supported && doc.id}
          <button class:on={offlineOn} disabled={!!offline.job} onclick={toggleOffline}><Icon name="download" size={16} />{offlineOn ? t('offline.unmark') : t('offline.mark')}</button>
        {/if}
        {#if doc.id && (doc.level || 0) >= 2}
          {#if canShareLinks()}<button data-write onclick={() => (sharing = doc)}><Icon name="share" size={16} />{t('share.action')}</button>{/if}
        {/if}
        {#if doc.id && canMail}
          <button data-write onclick={() => navigate(mailDocsPath([doc.id]))}><Icon name="mail" size={16} />{t('docmail.send')}</button>
        {/if}
        {#if doc.id}
          <button data-write onclick={newRule}><Icon name="wand" size={16} />{t('docs.ruleFromDoc')}</button>
          {#if matchedRuleId(doc)}<button data-write onclick={editRule}><Icon name="edit" size={16} />{t('docs.editMatchedRule')}</button>{/if}
        {/if}
      </div>
      {#if ruleError}<p class="error small pad">{ruleError}</p>{/if}
    {/if}
  </div>
  {#if canFile}<FilingBar {doc} {areas} flush={() => meta?.flush()} {onfiled} oncompare={() => (comparing = true)} />{/if}
  {#if canFileMany}<BulkFilingBar {docs} {areas} onfile={onfilemany} />{/if}
</aside>

{#if comparing && doc?.duplicateOf}
  <DuplicateCompare
    {doc}
    {areas}
    onclose={() => {
      comparing = false
      // Erst jetzt neu laden: das leert die Auswahl und nähme die Ansicht sonst mit.
      if (compareDeleted) window.dispatchEvent(new CustomEvent('fnx-docs-changed'))
      compareDeleted = false
    }}
    onopen={(d) => onopen?.(d)}
    ondeleted={() => (compareDeleted = true)}
  />
{/if}

{#if ruleEdit && doc}
  <RulesDialog me={{ isAdmin }} {areas} initial={ruleEdit.initial} hint={ruleEdit.hint} sample={doc} onclose={() => (ruleEdit = null)} />
{/if}

{#if sharing}
  <ShareDialog docId={sharing.id} name={docTitle(sharing)} onclose={() => (sharing = null)} />
{/if}

<style>
  .details {
    /* Breite verstellbar, höchstens ein Drittel des Fensters. */
    width: min(var(--panel-doc-details, 340px), 32vw);
    flex: none;
    align-self: flex-start;
    position: sticky;
    /* Wie die Detailleiste der Ablage: Oberkante wie der Inhalt unter der Kopfleiste, Unterkante auf
       derselben Linie wie die Inhaltsfläche links. */
    top: var(--panel-top, var(--topbar));
    height: var(--panel-fill, calc(100dvh - var(--topbar) - var(--gap-edge)));
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0 0 12px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 8px 12px 14px;
    border-bottom: 1px solid var(--border);
  }

  .ico {
    display: inline-flex;
    color: var(--accent);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .close {
    display: inline-flex;
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  .pad {
    padding: 12px 14px;
  }

  .preview {
    display: block;
    width: calc(100% - 28px);
    margin: 14px 14px 0;
    padding: 0;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    cursor: zoom-in;
  }

  .preview img {
    display: block;
    width: 100%;
    max-height: 420px;
    object-fit: contain;
    object-position: top;
  }

  .actions,
  .more {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 12px 14px 0;
  }

  .more {
    flex-direction: column;
    align-items: flex-start;
  }

  .actions button,
  .actions .btn,
  .more button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  /* Herunterladen sieht aus wie ein Knopf (Link, damit der Browser die Datei selbst lädt). */
  .btn {
    padding: 8px 14px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
  }

  .more button.on {
    color: var(--accent);
  }

  .dup {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    margin: 12px 14px 0;
    padding: 8px 10px;
    border-radius: 8px;
    background: color-mix(in srgb, var(--danger, #e74c3c) 14%, transparent);
    font-size: 0.85rem;
  }

  .dup .where {
    overflow-wrap: anywhere;
    color: var(--text-dim, inherit);
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 0.85rem;
  }

  h4 {
    margin: 16px 14px 8px;
    font-size: 0.95rem;
  }

  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0;
    padding: 0 14px;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    min-width: 0;
  }

  .path {
    overflow-wrap: anywhere;
  }

  /* Schmale Fenster und Handy: Blatt von unten wie in der Ablage, ohne Griff. */
  @media (max-width: 1100px) {
    .details {
      position: fixed;
      inset: auto 0 calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      top: auto;
      z-index: 35;
      width: auto;
      height: auto;
      max-height: 70dvh;
      border-radius: var(--radius-lg) var(--radius-lg) 0 0;
      box-shadow: var(--shadow);
      padding-bottom: calc(12px + var(--safe-foot));
    }

    .details :global(.resizer) {
      display: none;
    }

    /* Im Blatt sollen Angaben und Felder ohne langes Rollen erreichbar sein. */
    .preview img {
      max-height: 200px;
    }
  }
</style>
