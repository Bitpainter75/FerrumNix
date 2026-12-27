<script>
  // Preis und Markt, mit "Neuer Markt" in der Auswahl. valid sagt, ob der Preis lesbar ist.
  import { t, errorText } from '../../lib/i18n.js'
  import { askText } from '../../lib/ask.svelte.js'
  import { change } from '../../lib/shoppingstore.svelte.js'
  import { parsePrice } from '../../lib/shopping.js'

  let { price = $bindable(''), market = $bindable(0), markets, currency } = $props()
  let error = $state('')
  let bad = $derived(parsePrice(price) === null)

  async function pick(e) {
    const v = Number(e.currentTarget.value)
    if (v !== -1) {
      market = v
      return
    }
    e.currentTarget.value = String(market)
    const name = (await askText(t('shopping.marketName')))?.trim()
    if (!name) return
    error = ''
    try {
      const known = markets.find((m) => m.name.toLowerCase() === name.toLowerCase())
      market = known ? known.id : (await change('POST', '/markets', { name })).id
    } catch (err) {
      error = errorText(err)
    }
  }
</script>

<div class="two">
  <label>{t('shopping.price')} ({currency})
    <input type="text" inputmode="decimal" bind:value={price} aria-invalid={bad} maxlength="12" />
  </label>
  <label>{t('shopping.market')}
    <select value={String(market)} onchange={pick}>
      <option value="0">{t('shopping.noMarket')}</option>
      {#each markets as m (m.id)}<option value={String(m.id)}>{m.name}</option>{/each}
      <option value="-1">{t('shopping.newMarket')}</option>
    </select>
  </label>
</div>
{#if bad}<p class="error">{t('error.invalid_price')}</p>{/if}
{#if error}<p class="error">{error}</p>{/if}

<style>
  .two {
    display: grid;
    grid-template-columns: 1fr 1.4fr;
    gap: 0 12px;
  }

  select {
    width: 100%;
  }
</style>
