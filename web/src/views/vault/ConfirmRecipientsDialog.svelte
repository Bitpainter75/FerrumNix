<script>
  // Alle Empfänger, deren Schlüssel auf Bestätigung warten (vault.confirmations). Für sie
  // verpackt der Browser nichts, bis der Besitzer den Fingerabdruck bestätigt.
  import Dialog from '../files/Dialog.svelte'
  import RecipientConfirm from './RecipientConfirm.svelte'
  import { t } from '../../lib/i18n.js'
  import { vault } from '../../lib/vaultstore.svelte.js'

  let { onclose } = $props()
</script>

<Dialog title={t('vault.confirmTitle')} {onclose} wide>
  <p class="dim">{t('vault.confirmIntro')}</p>
  {#each vault.confirmations as c (c.userId)}
    <RecipientConfirm entry={c} />
  {:else}
    <p class="dim">{t('vault.confirmNone')}</p>
  {/each}

  {#snippet actions()}
    <button onclick={onclose}>{t('vault.close')}</button>
  {/snippet}
</Dialog>
