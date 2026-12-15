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
  import FilePlan from './FilePlan.svelte'
  import { bulkFilingFields } from '../../lib/inboxfiling.js'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import { t } from '../../lib/i18n.js'
  import { validDate } from '../../lib/docsearch.js'
  import { docData, skippedTagSuggestions } from '../../lib/docstore.svelte.js'
  import { soleStoragePath, storagePathName } from '../../lib/storagepaths.js'
  import { formatDocDate } from '../../lib/docs.js'
  import { bulkSummary, countList } from '../../lib/docbulk.js'

  // mode: changeTags, setCorrespondent, setDocType, setDate, setStoragePath, file
  // docs: die ausgewählten Dokumente mit ihren Angaben.
  let { mode, docs = [], areas, onapply, onclose } = $props()

  let count = $derived(docs.length)
  // Ablegen: dieselben Angaben und dieselbe Vorschau wie im Fuß der Detailleiste.
  let inboxDocs = $derived(docs.filter((d) => d.status === 'inbox'))
  let plan = $state.raw(null)
  // Stand beim Öffnen: ein Neuladen der Liste im Hintergrund ändert den offenen Dialog nicht.
  const sum = untrack(() => bulkSummary(docs, skippedTagSuggestions))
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
      ? !!plan?.ready
      : editable && (mode === 'changeTags' ? tagChange.add.length + tagChange.remove.length + tagChange.take.length > 0 : changed && (mode !== 'setDate' || validDate(value))),
  )

  let filingFields = $derived(bulkFilingFields(docs, skippedTagSuggestions, { storagePathId, useSuggestion }))

  function apply() {
    if (mode === 'changeTags') onapply({ addTagIds: tagChange.add, removeTagIds: tagChange.remove, takeSuggested: tagChange.take })
    else if (mode === 'setCorrespondent') onapply({ correspondentId: value })
    else if (mode === 'setDocType') onapply({ docTypeId: value })
    else if (mode === 'setDate') onapply({ date: value })
    else if (mode === 'setStoragePath') onapply({ storagePathId: value })
    else if (mode === 'file') onapply(filingFields)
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
      {#if sum.tags.suggested.length}<label class="choice"><input type="checkbox" bind:checked={useSuggestion} /> {t('docbulk.tagsTake')}</label>{/if}
      <FilePlan docs={inboxDocs} {areas} fields={filingFields} bind:plan />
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
</style>
