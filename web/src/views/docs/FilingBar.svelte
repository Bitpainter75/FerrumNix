<script>
  // Fuß der Detailleiste für ein Dokument im Eingang: wohin es geht und "Ablegen", bei einer
  // Dublette stattdessen "Vergleichen". Steht immer im Blick, damit man den Eingang nacheinander
  // abarbeiten kann. flush() sichert offene Eingaben und liefert den gespeicherten Stand (null bei
  // einem Fehler); onfiled(id, doc) meldet das Ergebnis.
  import Icon from '../Icon.svelte'
  import FileTarget from './FileTarget.svelte'
  import { filingBody, filingDraft } from '../../lib/inboxfiling.js'
  import { autoStoragePath } from '../../lib/storagepaths.js'
  import { docData, skippedTagSuggestions } from '../../lib/docstore.svelte.js'
  import { fileDoc } from '../../lib/docs.js'
  import { t, errorText } from '../../lib/i18n.js'

  let { doc, areas = [], flush, onfiled, oncompare } = $props()

  let busy = $state(false)
  let error = $state('')
  $effect(() => {
    doc.id
    error = ''
  })

  let draft = $derived(filingDraft(doc, skippedTagSuggestions.has(doc.id)))
  let storagePathId = $derived(doc.storagePathId || autoStoragePath(doc, draft.correspondentId, draft.tagIds, docData, draft.docTypeId))

  async function file() {
    if (busy) return
    busy = true
    error = ''
    try {
      const d = await flush()
      if (!d) return
      const filed = await fileDoc(filingBody(d, filingDraft(d, skippedTagSuggestions.has(d.id))))
      onfiled?.(d.id, filed)
      // Danach steht hier schon das nächste Dokument: der zweite Klick eines Doppelklicks legte es
      // sonst ungesehen mit ab.
      await new Promise((r) => setTimeout(r, 500))
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<footer>
  {#if doc.duplicateOf}
    <button class="accent" onclick={oncompare}><Icon name="copy" size={16} />{t('docs.compare')}</button>
  {:else}
    <FileTarget {doc} {areas} fields={draft} {storagePathId} />
    {#if !storagePathId}<p class="dim">{docData.storagePaths.length ? t('storage.requiredHint') : t('storage.noneYetHint')}</p>{/if}
    {#if error}<p class="error">{error}</p>{/if}
    <button class="accent" data-write disabled={busy || !storagePathId} onclick={file}><Icon name="check" size={16} />{t('docs.file')}</button>
  {/if}
</footer>

<style>
  footer {
    flex: none;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 14px 12px;
    border-top: 1px solid var(--border);
  }

  button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }

  p {
    margin: 0;
    font-size: 0.8rem;
  }
</style>
