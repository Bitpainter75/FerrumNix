<script>
  // Angabe für eine Massenbearbeitung der Dokumententabelle wählen: Schlagworte, Korrespondent,
  // Dokumententyp, Datum oder Ablegen (immer über einen Speicherpfad: gewählt oder der des Dokuments bzw. die
  // Vorgabe). Ausgeführt wird erst mit dem Knopf; onapply bekommt die Felder für POST /docs/bulk.
  import DateInput from '../DateInput.svelte'
  import Dialog from '../files/Dialog.svelte'
  import TagPicker from './TagPicker.svelte'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import DocTypePicker from './DocTypePicker.svelte'
  import { t } from '../../lib/i18n.js'
  import { validDate } from '../../lib/docsearch.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { soleStoragePath, storagePathName, bulkPreviewRequest, targetKey, targetDisplay } from '../../lib/storagepaths.js'
  import { previewDocTarget } from '../../lib/docs.js'

  // mode: addTags, removeTags, setCorrespondent, setDocType, setDate, setStoragePath, file
  // sample: ein ausgewähltes Dokument im Eingang als Beispiel für die Vorschau beim Ablegen.
  let { mode, count, sample, areas, onapply, onclose } = $props()

  let tagIds = $state([])
  let correspondentId = $state(0)
  let docTypeId = $state(0)
  let date = $state('')
  let storagePathId = $state(0)
  let useSuggestion = $state(true)
  // Genau ein Speicherpfad: er gilt beim Ablegen ohne Wahl (wie auf dem Server).
  let sole = $derived(soleStoragePath(docData.storagePaths))

  let title = $derived(t('docbulk.title.' + mode, { n: count }))
  let ready = $derived(
    mode === 'addTags' || mode === 'removeTags' ? tagIds.length > 0 : mode === 'setDate' ? validDate(date) : true,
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
    if (mode === 'addTags' || mode === 'removeTags') onapply({ tagIds })
    else if (mode === 'setCorrespondent') onapply({ correspondentId })
    else if (mode === 'setDocType') onapply({ docTypeId })
    else if (mode === 'setDate') onapply({ date })
    else if (mode === 'setStoragePath') onapply({ storagePathId: Number(storagePathId) || 0 })
    else if (mode === 'file') onapply({ useSuggestion, storagePathId: Number(storagePathId) || 0 })
  }
</script>

<Dialog {title} {onclose}>
    {#if mode === 'addTags' || mode === 'removeTags'}
      <p class="dim">{t(mode === 'addTags' ? 'docbulk.addTagsHint' : 'docbulk.removeTagsHint')}</p>
      <TagPicker value={tagIds} onchange={(ids) => (tagIds = ids)} />
    {:else if mode === 'setCorrespondent'}
      <p class="dim">{t('docbulk.correspondentHint')}</p>
      <CorrespondentPicker value={correspondentId} onchange={(id) => (correspondentId = id)} />
    {:else if mode === 'setDocType'}
      <p class="dim">{t('docbulk.docTypeHint')}</p>
      <DocTypePicker value={docTypeId} onchange={(id) => (docTypeId = id)} />
    {:else if mode === 'setDate'}
      <label>{t('docbulk.date')}<DateInput value={date} onchange={(v) => (date = v)} /></label>
      <p class="dim small">{t('docbulk.dateHint')}</p>
    {:else if mode === 'setStoragePath'}
      <p class="dim">{t('docbulk.storagePathHint')}</p>
      <select bind:value={storagePathId} aria-label={t('storage.title')}>
        <option value={0}>{t('storage.noneChosen')}</option>
        {#each docData.storagePaths as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
      </select>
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
