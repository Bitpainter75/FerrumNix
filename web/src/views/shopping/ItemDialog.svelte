<script>
  // Ein Eintrag: Menge, Notiz und Abteilung (auch ohne Netz), beim Artikel dazu Preis, Markt und
  // die Angaben aus dem Netz. Geändert wird erst beim Schließen mit Fertig; Entfernen gleich.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import DepartmentSelect from './DepartmentSelect.svelte'
  import Picture from './Picture.svelte'
  import PriceFields from './PriceFields.svelte'
  import ProductInfo from './ProductInfo.svelte'
  import Stepper from './Stepper.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { change, removeItem, setItem } from '../../lib/shoppingstore.svelte.js'
  import { parsePrice, priceInput } from '../../lib/shopping.js'

  let { state: stand, list, item, onclose, onproduct } = $props()

  let product = $derived(item.productId ? stand.products.find((p) => p.id === item.productId) : null)
  const first = untrack(() => ({ name: item.name, quantity: item.quantity, note: item.note, department: item.department, price: priceInput(product?.priceCents, currentLanguage()), market: product?.marketId || 0 }))
  let f = $state({ ...first })
  let error = $state('')
  let busy = $state(false)

  let facts = $derived(product ? [product.brand, product.size].filter(Boolean).join(', ') : '')
  let canSearch = $derived(stand.lookup && !offline.active && !list.foreign && !product?.info)

  function apply() {
    const fields = {}
    for (const k of ['quantity', 'note', 'department']) if (f[k].trim() !== first[k]) fields[k] = f[k].trim()
    const name = f.name.replace(/\s+/g, ' ').trim()
    if (!product && name && name !== first.name) fields.name = name
    if (Object.keys(fields).length) setItem(item.id, fields)
  }

  async function done() {
    const cents = parsePrice(f.price)
    if (cents === null) return
    apply()
    if (product && (f.price !== first.price || f.market !== first.market) && !offline.active) {
      busy = true
      try {
        await change('PUT', `/products/${product.id}/price`, { cents, marketId: cents ? f.market : 0 })
      } catch (err) {
        error = errorText(err)
        busy = false
        return
      }
    }
    onclose()
  }

  // Zum Artikel wechseln, wahlweise gleich mit dem Scanner; schon Geändertes am Eintrag bleibt.
  function toProduct(scan = false) {
    if (product) apply()
    onproduct(product, { ...f }, scan)
  }

  async function search() {
    busy = true
    error = ''
    try {
      const p = await change('POST', `/products/${product.id}/lookup`)
      if (!p.info) error = t('shopping.noInfoFound')
    } catch (err) {
      error = err.code === 'product_unknown' ? t('shopping.noInfoFound') : errorText(err)
    } finally {
      busy = false
    }
  }

  function remove() {
    removeItem(item.id)
    onclose()
  }
</script>

<Dialog title={item.name} {onclose}>
  <form onsubmit={(e) => (e.preventDefault(), done())}>
    <div class="head">
      <Picture image={product?.image || item.image} department={f.department} size={84} />
      <div class="qty">
        <span class="lab">{t('shopping.quantity')}</span>
        <Stepper bind:value={f.quantity} />
      </div>
    </div>
    {#if facts}<p class="dim">{facts}</p>{/if}
    {#if !product}<label>{t('mail.name')}<input type="text" bind:value={f.name} maxlength="200" /></label>{/if}
    <label>{t('contacts.note')}<input type="text" bind:value={f.note} maxlength="1000" placeholder={t('shopping.notePlaceholder')} /></label>
    <DepartmentSelect bind:value={f.department} departments={stand.departments} />
    {#if product && !offline.active}
      <PriceFields bind:price={f.price} bind:market={f.market} markets={stand.markets} currency={stand.currency} />
    {/if}
    {#if product}<ProductInfo info={product.info} source={product.source} barcode={product.barcode} />{/if}
    {#if canSearch && !product?.barcode}<p class="dim">{t('shopping.infoNeedsCode')}</p>{/if}
    {#if error}<p class="error">{error}</p>{/if}
    <div class="more">
      {#if canSearch && product?.barcode}
        <button type="button" onclick={search} disabled={busy}><Icon name="search" size={18} /> {busy ? t('shopping.lookingUp') : t('shopping.searchInfo')}</button>
      {:else if canSearch}
        <button type="button" onclick={() => toProduct(true)}><Icon name="barcode" size={18} /> {t('shopping.scan')}</button>
      {/if}
      {#if product}
        <button type="button" onclick={() => toProduct()}><Icon name="info" size={18} /> {t('shopping.productDetails')}</button>
      {:else if !list.foreign}
        <button type="button" data-write onclick={() => toProduct()}><Icon name="basket" size={18} /> {t('shopping.saveAsProduct')}</button>
      {/if}
    </div>
    <input type="submit" hidden />
  </form>
  {#snippet actions()}
    <button class="danger" onclick={remove}><Icon name="trash" size={18} /> {t('offline.remove')}</button>
    <button class="accent" onclick={done} disabled={busy}>{t('shopping.done')}</button>
  {/snippet}
</Dialog>

<style>
  .head {
    display: flex;
    gap: 14px;
    margin-bottom: 14px;
  }

  .qty {
    flex: 1;
    min-width: 0;
  }

  .lab {
    display: block;
    margin-bottom: 4px;
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  .more {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .danger {
    margin-right: auto;
    color: var(--danger);
  }
</style>
