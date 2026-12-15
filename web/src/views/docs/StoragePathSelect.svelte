<script>
  // Auswahl des Speicherpfads zum Ablegen, gemeinsam für Eingangskarte und Detailleiste: "auto"
  // mit dem Namen, der sich von selbst ergibt (autoId), oder ein bestimmter. Ohne einen gültigen
  // ist das Feld rot umrandet, dann geht Ablegen nicht.
  import { storagePathName } from '../../lib/storagepaths.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { t } from '../../lib/i18n.js'

  let { value = $bindable('auto'), autoId = 0, disabled = false, onchange } = $props()
  let missing = $derived(value === 'auto' && !autoId)
</script>

<label class="storage" class:missing>
  <span class="lbl">{t('storage.ofDocument')}</span>
  <select bind:value {disabled} onchange={() => onchange?.(value)}>
    {#if autoId}
      <option value="auto">{t('storage.autoNamed', { name: storagePathName(docData.storagePaths, autoId) })}</option>
    {:else}
      <option value="auto" disabled>{t('storage.choose')}</option>
    {/if}
    {#each docData.storagePaths as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
  </select>
</label>

<style>
  .storage {
    display: flex;
    flex-direction: column;
    margin: 0;
  }

  .lbl {
    display: block;
    margin-bottom: 4px;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .missing select {
    border-color: var(--danger);
  }
</style>
