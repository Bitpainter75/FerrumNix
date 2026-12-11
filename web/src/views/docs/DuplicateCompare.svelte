<script>
  // Vergleich einer Dublette mit dem vorhandenen Dokument (Patrick, 2026-12-11): beide groß
  // nebeneinander (auf dem Handy untereinander), darunter je die Angaben, und je ein Knopf zum
  // Öffnen und zum Löschen. Gelöscht wird wie überall über die Massenbearbeitung in den
  // Papierkorb, nur mit dem Recht Bearbeiten am jeweiligen Dokument.
  import { onMount, untrack } from 'svelte'
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import Icon from '../Icon.svelte'
  import PdfPages from '../files/PdfPages.svelte'
  import TagChips from './TagChips.svelte'
  import { getDocById, listDocs, bulkDocs, docTitle, docFileUrl, docThumbUrl, docUrls, formatDocDate } from '../../lib/docs.js'
  import { docData, ensureDocData } from '../../lib/docstore.svelte.js'
  import { fileKind, needsPreview, parentPath } from '../../lib/files.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'

  // doc: die Dublette (mit duplicateOf); onopen(doc) öffnet im Betrachter, ondeleted(id) nach dem
  // Löschen eines der beiden. Nach dem Löschen zeigt die Ansicht die nächste Dublette (Patrick,
  // 2026-12-11) und schließt sich erst, wenn keine mehr übrig ist.
  let { doc, areas = [], onclose, onopen = null, ondeleted = null } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => backLayerOnMount(() => onclose?.()))

  // Startet mit der übergebenen Dublette, danach gehört der Stand der Ansicht.
  let cur = $state(untrack(() => doc))
  let other = $state(null)
  let error = $state('')
  let busy = $state(false)
  // Gelöschte Nummern, damit die Liste der Dubletten sie nicht noch einmal bringt, solange der
  // Server sie zählt.
  const gone = new Set()

  async function loadOther() {
    other = null
    error = ''
    try {
      other = await getDocById(cur.duplicateOf.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  // nextDuplicate: die erste Dublette, deren beide Seiten noch da sind, sonst null.
  async function nextDuplicate() {
    const res = await listDocs({ duplicates: 1, limit: 50 })
    return (res.items || []).find((x) => x.id && x.duplicateOf && !gone.has(x.id) && !gone.has(x.duplicateOf.id)) || null
  }

  onMount(async () => {
    ensureDocData()
    loadOther()
    const key = (e) => {
      // Esc schließt nur, wenn keine Rückfrage darüber liegt (die Ansicht selbst ist ein Dialog).
      if (e.key === 'Escape' && document.querySelectorAll('[role="dialog"]').length <= 1) onclose?.()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  })

  const nameOf = (d) => d.name || (d.path || '').split('/').pop()
  const when = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')
  function areaName(id, fallback) {
    const a = areas.find((x) => x.id === id)
    if (!a) return fallback || ''
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  }
  function place(d) {
    const dir = parentPath(d.path)
    const name = areaName(d.areaId, d.areaName)
    return dir ? name + ' / ' + dir : name
  }
  const corr = (id) => docData.correspondents.find((c) => c.id === id)?.name || ''
  const type = (id) => docData.types.find((x) => x.id === id)?.name || ''

  async function remove(d) {
    if (!(await askConfirm(t('docs.compareDeleteConfirm', { name: docTitle(d) }), { danger: true, okLabel: t('files.delete') }))) return
    busy = true
    error = ''
    try {
      const res = await bulkDocs([d.id], 'delete')
      if (res.errors?.length) throw { code: res.errors[0].error }
      gone.add(d.id)
      ondeleted?.(d.id)
      const next = await nextDuplicate()
      if (!next) {
        onclose?.()
        return
      }
      cur = next
      await loadOther()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  let sides = $derived([
    { label: t('docs.compareNew'), d: cur },
    { label: t('docs.compareExisting'), d: other },
  ])
</script>

<div class="compare" role="dialog" aria-modal="true" aria-label={t('docs.compareTitle')}>
  <header>
    <Icon name="copy" />
    <strong>{t('docs.compareTitle')}</strong>
    <span class="dim hint">{t('docs.compareHint')}</span>
    <button class="close" onclick={onclose} aria-label={t('files.close')}><Icon name="close" /></button>
  </header>
  {#if error}<p class="error pad">{error}</p>{/if}
  <div class="cols">
    {#each sides as s, i (i + ':' + (s.d?.id || 0))}
      <section class="col">
        <div class="head">
          <span class="badge" class:dup={i === 0}>{s.label}</span>
          <strong class="title" title={s.d ? docTitle(s.d) : ''}>{s.d ? docTitle(s.d) : ''}</strong>
        </div>
        <div class="view">
          {#if !s.d}
            <p class="dim pad">{error ? '' : t('app.loading')}</p>
          {:else if fileKind(nameOf(s.d)) === 'pdf'}
            {@const urls = docUrls(s.d.id, s.d.mtime || 0)}
            <PdfPages src={docFileUrl(s.d.id)} pageUrl={urls.pdfPage} loadInfo={urls.pdfInfo} />
          {:else if needsPreview(nameOf(s.d))}
            <img class="big" src={docUrls(s.d.id, s.d.mtime || 0).preview()} alt="" />
          {:else if fileKind(nameOf(s.d)) === 'image'}
            <img class="big" src={docFileUrl(s.d.id)} alt="" />
          {:else}
            <img class="big" src={docThumbUrl(s.d.id, 1024, s.d.mtime || 0)} alt="" />
          {/if}
        </div>
        {#if s.d}
          <dl>
            <dt>{t('docs.status')}</dt><dd>{s.d.status === 'inbox' ? t('docs.statusInbox') : t('docs.statusFiled')}</dd>
            {#if corr(s.d.correspondentId)}<dt>{t('docs.correspondent')}</dt><dd>{corr(s.d.correspondentId)}</dd>{/if}
            {#if type(s.d.docTypeId)}<dt>{t('doctypes.type')}</dt><dd>{type(s.d.docTypeId)}</dd>{/if}
            {#if s.d.date}<dt>{t('docs.date')}</dt><dd>{formatDocDate(s.d.date)}</dd>{/if}
            {#if s.d.tagIds?.length}<dt>{t('docs.tags')}</dt><dd><TagChips ids={s.d.tagIds} small /></dd>{/if}
            <dt>{t('files.size')}</dt><dd>{formatBytes(s.d.size)}</dd>
            {#if s.d.addedAt}<dt>{t('docdetails.added')}</dt><dd>{when(s.d.addedAt)}</dd>{/if}
            <dt>{t('files.location')}</dt><dd class="path">{place(s.d)}<br /><span class="dim">{nameOf(s.d)}</span></dd>
          </dl>
          <div class="actions">
            {#if onopen}<button onclick={() => onopen(s.d)}><Icon name="eye" size={16} /> {t('files.open')}</button>{/if}
            {#if (s.d.level || 0) >= 2}
              <button class="danger-text" data-write disabled={busy} onclick={() => remove(s.d)}><Icon name="trash" size={16} /> {t('docs.compareDelete')}</button>
            {/if}
          </div>
        {/if}
      </section>
    {/each}
  </div>
</div>

<style>
  .compare {
    position: fixed;
    inset: 0;
    z-index: 76;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    padding: env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
  }

  .hint {
    flex: 1;
    min-width: 0;
    font-size: 0.85rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .close {
    margin-left: auto;
    border: none;
    background: none;
  }

  .cols {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1px;
    background: var(--border);
  }

  .col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0;
    background: var(--bg);
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
  }

  .title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .badge {
    flex: none;
    padding: 2px 8px;
    border-radius: 999px;
    background: var(--surface-2);
    font-size: 0.78rem;
  }

  .badge.dup {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .view {
    flex: 1;
    min-height: 0;
    display: flex;
    justify-content: center;
    overflow: auto;
    padding: 0 12px;
  }

  .view :global(.pdfpages img) {
    max-width: 100%;
  }

  .big {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
    align-self: center;
  }

  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 4px 12px;
    margin: 0;
    padding: 10px 12px 0;
    font-size: 0.88rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 12px 12px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .pad {
    padding: 12px;
  }

  @media (max-width: 900px) {
    .hint {
      display: none;
    }

    .cols {
      display: block;
      overflow-y: auto;
    }

    .col {
      border-bottom: 1px solid var(--border);
    }

    .view {
      height: 60vh;
      flex: none;
    }
  }
</style>
