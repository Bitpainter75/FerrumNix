<script>
  // Zeichen für "hat eine Notiz" in Tabelle, Kacheln und Karten; der Anfang steht im Tooltip.
  import Icon from '../Icon.svelte'
  import { noteTip } from '../../lib/docs.js'
  import { t } from '../../lib/i18n.js'

  let { note = '' } = $props()
  let text = $derived(t('docs.note') + ': ' + noteTip(note))
</script>

{#if note}<span class="mark" role="img" title={text} aria-label={text}><Icon name="note" size={16} /></span>{/if}

<style>
  .mark {
    display: inline-flex;
    flex: none;
    vertical-align: middle;
    color: var(--accent);
  }
</style>
