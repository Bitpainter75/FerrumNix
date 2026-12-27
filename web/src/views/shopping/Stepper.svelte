<script>
  // Menge mit großen Knöpfen für weniger und mehr; der Text dazwischen ist frei ("2", "500 g", "1 Kiste").
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { stepQuantity } from '../../lib/shopping.js'

  let { value = $bindable(''), onchange = null, compact = false } = $props()

  function step(dir) {
    const next = stepQuantity(value, dir)
    if (next === value) return
    value = next
    onchange?.(next)
  }
</script>

<span class="stepper" class:compact>
  <button type="button" onclick={() => step(-1)} disabled={!value} aria-label={t('shopping.less')} title={t('shopping.less')}><Icon name="minus" size={18} /></button>
  <input type="text" bind:value maxlength="100" placeholder="1" aria-label={t('shopping.quantity')} onchange={() => onchange?.(value.trim())} />
  <button type="button" onclick={() => step(1)} aria-label={t('shopping.moreOf')} title={t('shopping.moreOf')}><Icon name="plus" size={18} /></button>
</span>

<style>
  .stepper {
    display: flex;
    gap: 6px;
  }

  button {
    display: grid;
    flex: none;
    place-items: center;
    width: 48px;
    height: 46px;
    padding: 0;
  }

  input {
    flex: 1;
    min-width: 0;
    height: 46px;
    margin: 0;
    text-align: center;
  }

  .compact {
    width: 142px;
    flex: none;
    gap: 3px;
  }

  .compact button {
    width: 44px;
  }

  .compact input {
    padding: 0 2px;
  }
</style>
