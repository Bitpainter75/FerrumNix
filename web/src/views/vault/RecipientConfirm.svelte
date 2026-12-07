<script>
  // Ein Empfänger, dessen Schlüssel auf Bestätigung wartet (neu oder geändert): Name,
  // Fingerabdruck, bei geändertem Schlüssel eine deutliche Warnung mit dem bisherigen
  // Fingerabdruck. Bestätigen merkt genau den angezeigten Schlüssel.
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { confirmRecipient } from '../../lib/vaultstore.svelte.js'

  let { entry } = $props()

  let busy = $state(false)
  let error = $state('')

  async function confirm() {
    busy = true
    error = ''
    try {
      await confirmRecipient(entry.userId, entry.publicKey)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="rc" class:changed={entry.reason === 'changed'}>
  <div class="head">
    <Icon name={entry.reason === 'changed' ? 'alert' : 'user'} size={18} />
    <strong>{entry.username}</strong>
    <span class="dim small">{t('vault.confirmWaiting', { n: entry.count })}</span>
  </div>
  {#if entry.reason === 'changed'}
    <p class="warn">{t('vault.confirmChanged')}</p>
    {#if entry.previousFingerprint}<p class="dim small">{t('vault.confirmPrevious')} <span class="mono">{entry.previousFingerprint}</span></p>{/if}
  {/if}
  <p class="small">{t('vault.fingerprint')} <span class="mono">{entry.fingerprint}</span></p>
  <button class={entry.reason === 'changed' ? '' : 'accent'} onclick={confirm} disabled={busy}>
    <Icon name="check" size={16} /> {t(entry.reason === 'changed' ? 'vault.confirmChangedButton' : 'vault.confirmButton')}
  </button>
  {#if error}<p class="error">{error}</p>{/if}
</div>

<style>
  .rc {
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
  }

  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .rc p {
    margin: 6px 0;
  }

  .warn {
    padding: 8px 10px;
    border-radius: var(--radius);
    background: var(--accent-soft);
  }

  .changed .head,
  .changed .warn {
    color: var(--danger);
  }

  .small {
    font-size: 0.85rem;
  }

  .mono {
    font-family: var(--font-mono);
    word-break: break-word;
  }

  button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
</style>
