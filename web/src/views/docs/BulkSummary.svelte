<script>
  // Detailleiste bei mehreren ausgewählten Dokumenten: gemeinsame Angaben, sonst "Verschieden"
  // mit den Werten, Schlagworte mit Zahl. Nur lesend; der Stift öffnet den Dialog der
  // Massenbearbeitung (onedit(mode), Arten wie in BulkDialog).
  import Icon from '../Icon.svelte'
  import TagChips from './TagChips.svelte'
  import { docData, skippedTagSuggestions } from '../../lib/docstore.svelte.js'
  import { bulkSummary, countList } from '../../lib/docbulk.js'
  import { formatDocDate } from '../../lib/docs.js'
  import { storagePathName } from '../../lib/storagepaths.js'
  import { t } from '../../lib/i18n.js'

  // filing: die Leiste kann die Dokumente ablegen, dabei gelten die vorgeschlagenen Schlagworte.
  let { docs = [], onedit = null, filing = false } = $props()

  let s = $derived(bulkSummary(docs, skippedTagSuggestions))
  let canEdit = $derived(!!onedit && s.readonly < s.count)
  const find = (list) => (id) => (id ? list.find((x) => x.id === id)?.name || '?' : t('docbulk.none'))

  let fields = $derived([
    { mode: 'setCorrespondent', label: t('docs.correspondent'), st: s.correspondent, name: find(docData.correspondents) },
    ...(docData.types.length ? [{ mode: 'setDocType', label: t('doctypes.type'), st: s.docType, name: find(docData.types) }] : []),
    { mode: 'setDate', label: t('docbulk.date'), st: s.date, name: (d) => (d ? formatDocDate(d) : t('docbulk.none')) },
    ...(docData.storagePaths.length
      ? [{ mode: 'setStoragePath', label: t('docbulk.storagePath'), st: s.storagePath, name: (id) => (id ? storagePathName(docData.storagePaths, id) || '?' : t('docbulk.none')) }]
      : []),
  ])
</script>

{#snippet edit(mode, label)}
  {#if canEdit}<button class="edit" data-write title={t('docbulk.change', { name: label })} aria-label={t('docbulk.change', { name: label })} onclick={() => onedit(mode)}><Icon name="edit" size={16} /></button>{/if}
{/snippet}

<div class="sum">
  {#each fields as f (f.mode)}
    <div class="line">
      <div class="body">
        <span class="label">{f.label}</span>
        {#if f.st.same}
          <span class:dim={!f.st.value}>{f.name(f.st.value)}</span>
        {:else}
          <span>{t('docbulk.mixed')}</span>
          <span class="dim small">{countList(f.st.counts, f.name)}</span>
        {/if}
        {#if f.st.suggested.length}<span class="sug">{t('docbulk.suggestedOnly', { list: countList(f.st.suggested, f.name) })}</span>{/if}
      </div>
      {@render edit(f.mode, f.label)}
    </div>
  {/each}
  <div class="line">
    <div class="body">
      <span class="label">{t('docs.tags')}</span>
      {#if s.tags.set.length}
        <div class="chips">
          {#each s.tags.set as x (x.id)}
            <span class="one"><TagChips ids={[x.id]} small /><span class="dim small">{x.count === s.count ? t('docbulk.onAll') : t('docbulk.onSome', { n: x.count, m: s.count })}</span></span>
          {/each}
        </div>
      {:else}
        <span class="dim">{t('docbulk.none')}</span>
      {/if}
      {#if s.tags.suggested.length}<span class="sug">{t('docbulk.suggestedOnly', { list: countList(s.tags.suggested, find(docData.tags)) })}{#if filing}<br />{t('docs.suggestedTagsHint')}{/if}</span>{/if}
    </div>
    {@render edit('changeTags', t('docs.tags'))}
  </div>
  {#if s.readonly}<p class="dim small">{t('docbulk.readonly', { n: s.readonly })}</p>{/if}
</div>

<style>
  .sum {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 12px 14px 0;
  }

  .sum p {
    margin: 0;
  }

  .line {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }

  .body {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .label {
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .edit {
    display: inline-flex;
    flex: none;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .edit:hover {
    color: var(--accent);
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
  }

  .one {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  /* Vorschlag gestrichelt wie in DocMeta, weil noch nicht gesetzt. */
  .sug {
    margin-top: 4px;
    padding: 6px 8px;
    border: 1px dashed var(--border);
    border-radius: 8px;
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
