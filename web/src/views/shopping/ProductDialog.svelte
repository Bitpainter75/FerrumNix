<script>
  // Ein Artikel des Haushalts: anlegen, ansehen, ändern. Preis und Markt stehen beim Artikel, der Verlauf
  // zeigt je Markt den letzten Preis und kennzeichnet den günstigsten.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import DepartmentSelect from './DepartmentSelect.svelte'
  import PhotoField from './PhotoField.svelte'
  import PriceFields from './PriceFields.svelte'
  import ProductInfo from './ProductInfo.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { api, get } from '../../lib/api.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { change, putImage, reloadShopping } from '../../lib/shoppingstore.svelte.js'
  import { foundImageUrl, formatDay, formatPrice, marketPrices, parsePrice, priceInput } from '../../lib/shopping.js'
  import { normalizeBarcode } from '../../lib/gtin.js'

  // initial: Vorbelegung eines neuen Artikels (Name, Abteilung, Barcode). onsaved(product) nach dem Speichern.
  let { state: stand, product = null, initial = {}, onclose, onsaved = null, onscan = null } = $props()

  const from = untrack(() => product || { name: '', brand: '', size: '', department: '', barcode: '', note: '', priceCents: 0, marketId: 0, image: '', ...initial })
  const first = { price: priceInput(from.priceCents, currentLanguage()), market: from.marketId }
  let f = $state({ name: from.name, brand: from.brand, size: from.size, department: from.department, barcode: from.barcode, note: from.note })
  let price = $state(first.price)
  let market = $state(first.market)
  let blob = $state.raw(null)
  let removed = $state(false)
  let error = $state('')
  let busy = $state(false)
  let prices = $state.raw([])
  let saved = $state.raw(untrack(() => product))

  let picture = $derived(fund?.imageToken && fund.code === code && !from.image && !blob && !removed ? foundImageUrl(fund.imageToken) : '')
  let badCode = $derived(!!f.barcode.trim() && !normalizeBarcode(f.barcode))
  let markets = $derived(marketPrices(prices))
  const marketName = (id) => stand.markets.find((m) => m.id === id)?.name || t('shopping.noMarket')
  const money = (c) => formatPrice(c, stand.currency, currentLanguage())

  onMount(async () => {
    if (product && !offline.active) prices = await get(`/m/shopping/products/${product.id}/prices`).catch(() => [])
  })

  // Angaben aus dem Netz zum eingetragenen Barcode: {code, info, source, imageToken}. Gespeichert werden
  // sie vom Server aus seinem eigenen Zwischenspeicher.
  let fund = $state.raw(null)
  let looking = $state(false)
  let hint = $state('')
  let code = $derived(normalizeBarcode(f.barcode) || '')
  let info = $derived(fund?.code === code ? fund : product && code === product.barcode ? product : null)
  let canSearch = $derived(stand.lookup && !offline.active && !!code && !info?.info)

  async function search() {
    const asked = code
    if (!canSearch || looking) return
    looking = true
    hint = ''
    try {
      if (product && asked === product.barcode) {
        const p = await change('POST', `/products/${product.id}/lookup`)
        fill(p)
        fund = { code: asked, info: p.info, source: p.source, image: p.image }
      } else {
        const r = await api('POST', '/m/shopping/lookup', { barcode: asked })
        if (r.product) hint = t('error.barcode_taken')
        else {
          fill(r.found)
          fund = { ...r.found, code: asked }
        }
      }
      if (fund && !fund.info) hint = t('shopping.noInfoFound')
    } catch (err) {
      hint = err.code === 'product_unknown' ? t('shopping.noInfoFound') : errorText(err)
    } finally {
      looking = false
    }
  }

  // Nur Lücken füllen, Eigenes bleibt.
  function fill(p) {
    for (const k of ['name', 'brand', 'size', 'department']) if (!f[k].trim()) f[k] = p[k] || ''
  }

  // setBarcode: aus dem Scanner zurück.
  export function setBarcode(value) {
    f.barcode = value
    search()
  }

  async function save() {
    const name = f.name.replace(/\s+/g, ' ').trim()
    const cents = parsePrice(price)
    if (!name || badCode || cents === null || busy) return
    busy = true
    error = ''
    try {
      const body = { ...f, name }
      if (picture) body.imageToken = fund.imageToken
      if (price !== first.price || market !== first.market) Object.assign(body, { priceCents: cents, marketId: cents ? market : 0 })
      // saved: ein neuer Artikel ist schon angelegt, nur sein Foto ging nicht durch.
      saved = saved ? await change('PUT', '/products/' + saved.id, body) : await change('POST', '/products', body)
      if (blob) saved = await putImage(saved.id, blob)
      else if (removed && saved.image) saved = await change('DELETE', `/products/${saved.id}/image`)
      if (blob) await reloadShopping()
      onsaved?.(saved)
      onclose()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove() {
    if (!(await askConfirm(t('shopping.deleteProductAsk', { name: product.name }), { danger: true, okLabel: t('bookmarks.delete') }))) return
    try {
      await change('DELETE', '/products/' + product.id)
      onclose()
    } catch (err) {
      error = errorText(err)
    }
  }
</script>

<Dialog title={product ? product.name : t('shopping.newProduct')} {onclose} wide>
  <form class="grid" onsubmit={(e) => (e.preventDefault(), save())}>
    <div>
      <PhotoField image={from.image || (fund?.code === code && fund?.image) || ''} src={picture} department={f.department} bind:blob bind:removed />
      <label>{t('mail.name')}<input type="text" bind:value={f.name} maxlength="200" required /></label>
      <div class="two">
        <label>{t('shopping.brand')}<input type="text" bind:value={f.brand} maxlength="100" /></label>
        <label>{t('shopping.size')}<input type="text" bind:value={f.size} maxlength="100" placeholder={t('shopping.sizePlaceholder')} /></label>
      </div>
      <DepartmentSelect bind:value={f.department} departments={stand.departments} />
      <div class="code">
        <label>{t('shopping.barcode')}<input type="text" inputmode="numeric" bind:value={f.barcode} maxlength="20" aria-invalid={badCode} onchange={search} /></label>
        {#if onscan}<button type="button" onclick={onscan} title={t('shopping.scan')} aria-label={t('shopping.scan')}><Icon name="barcode" size={22} /></button>{/if}
      </div>
      {#if badCode}<p class="error">{t('error.invalid_barcode')}</p>{/if}
      {#if looking}<p class="dim">{t('shopping.lookingUp')}</p>
      {:else if canSearch}<button type="button" class="find" onclick={search}><Icon name="search" size={18} /> {t('shopping.searchInfo')}</button>
      {:else if stand.lookup && !code && !badCode}<p class="dim">{t('shopping.infoNeedsCode')}</p>{/if}
      {#if hint}<p class="dim" role="status">{hint}</p>{/if}
      <label>{t('contacts.note')}<textarea bind:value={f.note} rows="2" maxlength="1000"></textarea></label>
    </div>
    <div>
      <PriceFields bind:price bind:market markets={stand.markets} currency={stand.currency} />
      {#if markets.length}
        <h3>{t('shopping.priceHistory')}</h3>
        <ul class="prices">
          {#each markets as m, i (m.marketId)}
            <li><span>{marketName(m.marketId)}{#if i === 0 && markets.length > 1} <em>{t('shopping.cheapest')}</em>{/if}</span><strong>{money(m.cents)}</strong><span class="dim">{formatDay(m.at, currentLanguage())}</span></li>
          {/each}
        </ul>
        {#if prices.length > markets.length}
          <details>
            <summary>{t('shopping.allPrices', { n: prices.length })}</summary>
            <ul class="prices">
              {#each prices.slice(0, 50) as p, i (i)}<li><span>{marketName(p.marketId)}</span><strong>{money(p.cents)}</strong><span class="dim">{formatDay(p.at, currentLanguage())}</span></li>{/each}
            </ul>
          </details>
        {/if}
      {/if}
      {#if info}<ProductInfo info={info.info} source={info.source} barcode={code} />{/if}
    </div>
    <input type="submit" hidden />
  </form>
  {#if error}<p class="error">{error}</p>{/if}
  {#snippet actions()}
    {#if product}<button class="danger" data-write onclick={remove}><Icon name="trash" size={18} /> {t('bookmarks.delete')}</button>{/if}
    <button onclick={onclose}>{t('bookmarks.cancel')}</button>
    <button class="accent" data-write onclick={save} disabled={busy || !f.name.trim() || badCode}>{t('contacts.save')}</button>
  {/snippet}
</Dialog>

<style>
  .grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0 28px;
  }

  .two {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0 12px;
  }

  .code {
    display: flex;
    align-items: end;
    gap: 8px;
  }

  .code label {
    flex: 1;
  }

  .code button {
    display: grid;
    place-items: center;
    height: var(--field-h);
    margin-bottom: 12px;
    padding: 0 14px;
  }

  .find {
    margin-bottom: 12px;
  }

  h3 {
    margin: 6px 0;
    font-size: 0.95rem;
  }

  .prices {
    margin: 0 0 10px;
    padding: 0;
    list-style: none;
  }

  .prices li {
    display: grid;
    grid-template-columns: 1fr auto 7em;
    gap: 10px;
    padding: 6px 0;
    border-bottom: 1px solid var(--border);
  }

  .prices li span:last-child {
    text-align: right;
  }

  em {
    display: inline-block;
    margin-left: 6px;
    padding: 1px 7px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--ok) 20%, transparent);
    font-size: 0.8rem;
    font-style: normal;
  }

  summary {
    margin-bottom: 6px;
    cursor: pointer;
  }

  .danger {
    margin-right: auto;
    color: var(--danger);
  }

  @media (max-width: 900px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>
