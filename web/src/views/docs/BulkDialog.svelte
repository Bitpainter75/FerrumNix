<script>
  // Angabe für eine Massenbearbeitung der Dokumententabelle wählen: Schlagworte, Korrespondent,
  // Dokumententyp, Datum oder Ablegen (immer über einen Speicherpfad: gewählt oder der des Dokuments bzw. die
  // Vorgabe). Ausgeführt wird erst mit dem Knopf; onapply bekommt die Felder für POST /docs/bulk.
  // Die Dialoge zeigen, was die Auswahl schon trägt: gleiche Werte stehen im Feld, verschiedene
  // darüber; ohne Eingabe ändert sich nichts.
  import DateInput from '../DateInput.svelte'
  import Icon from '../Icon.svelte'
  import Dialog from '../files/Dialog.svelte'
  import { untrack } from 'svelte'
  import BulkTags from './BulkTags.svelte'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import { t } from '../../lib/i18n.js'
  import { validDate } from '../../lib/docsearch.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { soleStoragePath, storagePathName, bulkPreviewRequest, targetKey, targetDisplay } from '../../lib/storagepaths.js'
  import { previewDocTarget, formatDocDate } from '../../lib/docs.js'
  import { bulkSummary, countList } from '../../lib/docbulk.js'

  // mode: changeTags, setCorrespondent, setDocType, setDate, setStoragePath, file
  // sample: ein ausgewähltes Dokument im Eingang als Beispiel für die Vorschau beim Ablegen.
  // docs: die ausgewählten Dokumente mit ihren Angaben.
  let { mode, docs = [], sample, areas, onapply, onclose } = $props()

  let count = $derived(docs.length)
  // Stand beim Öffnen: ein Neuladen der Liste im Hintergrund ändert den offenen Dialog nicht.
  const sum = untrack(() => bulkSummary(docs))
  const find = (list) => (id) => (id ? list.find((x) => x.id === id)?.name || '?' : t('docbulk.none'))
  const field = untrack(
    () =>
      ({
        setCorrespondent: { st: sum.correspondent, name: find(docData.correspondents) },
        setDocType: { st: sum.docType, name: find(docData.types), list: docData.types, none: 'doctypes.none', label: 'doctypes.type' },
        setDate: { st: sum.date, name: (d) => (d ? formatDocDate(d) : t('docbulk.none')) },
        setStoragePath: { st: sum.storagePath, name: find(docData.storagePaths), list: docData.storagePaths, none: 'storage.noneChosen', label: 'docbulk.storagePath' },
      })[mode],
  )
  // Wert des Felds; gesendet wird nur, was angefasst wurde und etwas ändert.
  let value = $state(untrack(() => field?.st.value ?? 0))
  let touched = $state(false)
  let changed = $derived(touched && !(field?.st.same && field.st.value === value))
  function setValue(v) {
    value = v
    touched = true
  }
  let tagChange = $state.raw({ add: [], remove: [], take: [] })
  let storagePathId = $state(0)
  let useSuggestion = $state(true)
  // Genau ein Speicherpfad: er gilt beim Ablegen ohne Wahl (wie auf dem Server).
  let sole = $derived(soleStoragePath(docData.storagePaths))

  let title = $derived(t('docbulk.title.' + mode, { n: count }))
  let editable = $derived(sum.readonly < sum.count)
  let ready = $derived(
    mode === 'file'
      ? true
      : editable && (mode === 'changeTags' ? tagChange.add.length + tagChange.remove.length + tagChange.take.length > 0 : changed && (mode !== 'setDate' || validDate(value))),
  )

  // Vorschau beim Ablegen: wohin das Beispiel ginge (Bereich und Pfad), kurz nach jeder Änderung;
  // der letzte Stand bleibt stehen, solange der Server rechnet.
  let preview = $state(null)
  let previewReq = $derived(mode === 'file' ? bulkPreviewRequest(sample, { storagePathId, useSuggestion }) : null)
  let previewSeq = 0
  $effect(() => {
    const req = previewReq
    const key = targetKey(req)
    const seq = ++previewSeq
    if (!req) {
      preview = null
      return
    }
    if (preview?.key === key) return
    const timer = setTimeout(async () => {
      try {
        const res = await previewDocTarget(req)
        if (seq === previewSeq) preview = { ...res, key }
      } catch {
        if (seq === previewSeq) preview = null
      }
    }, 300)
    return () => clearTimeout(timer)
  })
  let previewParts = $derived(preview?.path ? targetDisplay(preview.path) : null)
  let previewArea = $derived(
    preview?.path ? areaLabel((areas || []).find((a) => a.id === preview.areaId)) || preview.area : '',
  )

  function areaLabel(a) {
    if (!a) return ''
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  }

  function apply() {
    if (mode === 'changeTags') onapply({ addTagIds: tagChange.add, removeTagIds: tagChange.remove, takeSuggested: tagChange.take })
    else if (mode === 'setCorrespondent') onapply({ correspondentId: value })
    else if (mode === 'setDocType') onapply({ docTypeId: value })
    else if (mode === 'setDate') onapply({ date: value })
    else if (mode === 'setStoragePath') onapply({ storagePathId: value })
    else if (mode === 'file') onapply({ useSuggestion, storagePathId: Number(storagePathId) || 0 })
  }
</script>

<Dialog {title} {onclose}>
    {#if sum.readonly && mode !== 'file'}<p class="dim small">{t('docbulk.readonly', { n: sum.readonly })}</p>{/if}
    {#if mode === 'changeTags'}
      <BulkTags {docs} onchange={(c) => (tagChange = c)} />
    {:else if field}
      {#if mode === 'setStoragePath'}<p class="dim">{t('docbulk.storagePathHint')}</p>{/if}
      {#if !field.st.same}<p class="now">{t('docbulk.mixed')}: <span class="dim">{countList(field.st.counts, field.name)}</span></p>{/if}
      {#if field.st.suggested.length}<p class="dim small">{t('docbulk.suggestedOnly', { list: countList(field.st.suggested, field.name) })}</p>{/if}
      {#if mode === 'setCorrespondent'}
        <CorrespondentPicker {value} onchange={setValue} />
      {:else if mode === 'setDate'}
        <label>{t('docbulk.date')}<DateInput {value} onchange={setValue} /></label>
      {:else}
        <select value={field.st.same || touched ? value : -1} aria-label={t(field.label)} onchange={(e) => setValue(Number(e.currentTarget.value))}>
          {#if !field.st.same && !touched}<option value={-1} disabled>{t('docbulk.mixed')}</option>{/if}
          <option value={0}>{t(field.none)}</option>
          {#each field.list as x (x.id)}<option value={x.id}>{x.name}</option>{/each}
        </select>
      {/if}
      {#if changed && !value}
        <p class="small removed" role="status">{t('docbulk.removeNote')}</p>
      {:else if field.st.counts.some((c) => c.id) && (mode === 'setCorrespondent' || mode === 'setDate')}
        <button class="plain-remove" onclick={() => setValue(mode === 'setDate' ? '' : 0)}><Icon name="close" size={14} />{t('docbulk.removeAll')}</button>
      {/if}
    {:else if mode === 'file'}
      <p class="dim">{t('docbulk.fileHint')}</p>
      <label>{t('storage.title')}
        <select bind:value={storagePathId}>
          <option value={0}>{sole ? t('storage.autoNamed', { name: storagePathName(docData.storagePaths, sole) }) : t('docbulk.fileOwnStorage')}</option>
          {#each docData.storagePaths as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
        </select>
      </label>
      <label class="choice"><input type="checkbox" bind:checked={useSuggestion} /> {t('docbulk.fileUseSuggestion')}</label>
      {#if preview}
        {#if previewParts}
          <p class="target small" aria-live="polite">
            <span class="dim">{count <= 1 ? t('storage.willFileTo') : Number(storagePathId) ? t('docbulk.filePreviewMany', { n: count, name: preview.storagePathName }) : t('docbulk.filePreviewExample', { name: preview.storagePathName })}</span>
            <span class="where"><span>{previewArea}</span> / <span class="mono">{#if previewParts.dir}{previewParts.dir}/{/if}<strong>{previewParts.file}</strong></span></span>
            {#if preview.taken}<span class="dim">{t('storage.nameTaken')}</span>{/if}
          </p>
        {:else}
          <p class="dim small">{t('docbulk.filePreviewNone')}</p>
        {/if}
      {/if}
    {/if}
    {#snippet actions()}
      <button onclick={() => onclose?.()}>{t('files.cancel')}</button>
      <button class="accent" disabled={!ready} onclick={apply}>{t('docbulk.apply')}</button>
    {/snippet}
  </Dialog>

<style>
  .choice {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
  }

  .small {
    font-size: 0.85rem;
  }

  .now {
    margin: 0;
    overflow-wrap: anywhere;
  }

  .removed {
    margin: 0;
    color: var(--accent);
  }

  .plain-remove {
    display: inline-flex;
    align-items: center;
    align-self: flex-start;
    gap: 6px;
    margin-top: 8px;
  }

  /* Ziel des Ablegens am Beispiel: Pfad in Mono, lange Pfade brechen um. */
  .target {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 6px;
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
</style>
