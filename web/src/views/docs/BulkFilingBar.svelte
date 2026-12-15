<script>
  // Fuß der Detailleiste bei mehreren Dokumenten, darunter welche im Eingang: wohin sie gehen, was
  // liegen bleibt und "Ablegen" mit Anzahl, an derselben Stelle wie beim einzelnen (FilingBar).
  // onfile(fields) legt ab und meldet das Ergebnis in der Liste.
  import Icon from '../Icon.svelte'
  import FilePlan from './FilePlan.svelte'
  import { bulkFilingFields } from '../../lib/inboxfiling.js'
  import { filing, skippedTagSuggestions, whileFiling } from '../../lib/docstore.svelte.js'
  import { t } from '../../lib/i18n.js'

  let { docs = [], areas = [], onfile } = $props()

  let plan = $state.raw(null)
  let fields = $derived(bulkFilingFields(docs, skippedTagSuggestions))
</script>

<footer>
  <div class="plan"><FilePlan {docs} {areas} {fields} bind:plan /></div>
  <button class="accent" data-write disabled={filing.busy || !plan?.ready} onclick={() => whileFiling(() => onfile?.(fields))}><Icon name="check" size={16} />{t('docs.file')}{plan?.ready ? ` (${plan.ready})` : ''}</button>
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

  /* Viele Gründe dürfen die Angaben darüber nicht verdrängen. */
  .plan {
    max-height: 32dvh;
    overflow-y: auto;
  }

  button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }
</style>
