<script>
  // Kachel Einkaufsliste: alle Listen mit Offenem untereinander. Abgehakt wird wie auf der Seite nur mit dem
  // Kreis, ein Tipp auf den Namen öffnet den Eintrag. Eben Abgehaktes bleibt kurz stehen, ein zweiter Tipp
  // nimmt es zurück. Der Zustand ist derselbe wie auf der Seite (lib/shoppingstore.svelte.js), Abhaken und
  // Eintragen gehen also auch ohne Netz.
  import { onDestroy, onMount, untrack } from 'svelte'
  import Tile from './Tile.svelte'
  import Icon from '../Icon.svelte'
  import AddField from '../shopping/AddField.svelte'
  import ItemDialog from '../shopping/ItemDialog.svelte'
  import ProductDialog from '../shopping/ProductDialog.svelte'
  import ScanDialog from '../shopping/ScanDialog.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { addItem, checkItem, dismissFailed, reloadShopping, removeItem, shopping, shoppingState, startShopping, uncheckItem } from '../../lib/shoppingstore.svelte.js'
  import { openLists, shoppingPath } from '../../lib/shopping.js'

  let { me, version = 0 } = $props()

  const HOLD_MS = 4000

  onMount(() => startShopping())
  // Neu laden der Übersicht; das erste Laden übernimmt startShopping.
  const firstVersion = untrack(() => version)
  $effect(() => {
    if (version !== firstVersion) untrack(() => reloadShopping())
  })

  let stand = $derived(shoppingState())
  let held = $state.raw([])
  let holdTimer = null
  onDestroy(() => clearTimeout(holdTimer))
  let shown = $derived(openLists(stand, held, currentLanguage()))
  let count = $derived(shown.reduce((n, l) => n + l.open, 0))

  // Wohin das Feld einträgt: die zuletzt auf der Seite offene Liste, hier umschaltbar.
  const listKey = 'fnx-shopping-list-' + untrack(() => me.id)
  let target = $state(0)
  try {
    target = Number(localStorage.getItem(listKey)) || 0
  } catch {
    // dann die erste Liste
  }
  let list = $derived(stand?.lists.find((l) => l.id === target) || stand?.lists[0] || null)
  function choose(id) {
    target = id
    try {
      localStorage.setItem(listKey, String(id))
    } catch {
      // gilt dann bis zum Neuladen
    }
  }

  function tap(it) {
    if (it.checked) {
      held = held.filter((id) => id !== it.id)
      uncheckItem(it.id)
      return
    }
    checkItem(it.id)
    navigator.vibrate?.(8)
    held = [...held, it.id]
    clearTimeout(holdTimer)
    holdTimer = setTimeout(() => (held = []), HOLD_MS)
  }

  let edit = $state.raw(null) // {list, item}
  let product = $state.raw(null) // {product} oder {item, list, initial}
  let productDialog = $state(null)
  let scanning = $state(false)

  function toProduct(p, f, scan) {
    const { list: l, item } = edit
    edit = null
    product = p ? { product: p } : { list: l, item: { ...item, quantity: f.quantity, note: f.note }, initial: { name: f.name, department: f.department } }
    scanning = !!scan
  }

  // Freier Text wird zum Artikel: der Eintrag wird durch den Artikel ersetzt.
  function productSaved(p) {
    if (!product?.item) return
    removeItem(product.item.id)
    addItem(product.list, { name: p.name, productId: p.id, quantity: product.item.quantity, note: product.item.note })
  }
</script>

<Tile icon="shopping-cart" title={t('overview.shopping.title')} href={shoppingPath()} badge={count || ''} loading={!stand && shopping.loading} error={stand ? '' : shopping.error}>
  {#if shopping.failed.length}
    <div class="failed" role="alert">
      <div>
        <strong>{t('shopping.failedTitle')}</strong>
        {#each shopping.failed as f (f.id)}<div>{f.name ? f.name + ': ' : ''}{f.reason}</div>{/each}
      </div>
      <button onclick={dismissFailed}>{t('shopping.ok')}</button>
    </div>
  {/if}
  {#if !list}
    <p class="ov-empty">{t('shopping.noLists')}</p>
  {:else}
    <AddField state={stand} {list} onadd={(entry, open) => addItem(list, entry, open)} />
    {#if stand.lists.length > 1}
      <label class="target">{t('overview.shopping.addTo')}
        <select value={list.id} onchange={(e) => choose(Number(e.currentTarget.value))}>
          {#each stand.lists as l (l.id)}<option value={l.id}>{l.name}</option>{/each}
        </select>
      </label>
    {/if}
    {#each shown as l (l.list.id)}
      {#if stand.lists.length > 1}
        <a class="name" href={shoppingPath(l.list.id)} onclick={(e) => (e.preventDefault(), navigate(shoppingPath(l.list.id)))}>
          <span class="ico" style:color={l.list.color || 'var(--accent)'}><Icon name={l.list.icon || 'shopping-cart'} size={17} /></span>
          <span class="ov-name">{l.list.name}</span>
          {#if l.open}<span class="ov-side">{l.open}</span>{/if}
        </a>
      {/if}
      <ul class="ov-list">
        {#each l.items as it (it.id)}
          <li class="row" class:checked={it.checked}>
            <button class="tick" role="checkbox" aria-checked={it.checked} onclick={() => tap(it)} title={t('shopping.check')} aria-label={t('shopping.check') + ': ' + it.name}>
              <span class="ring">{#if it.checked}<Icon name="check-bold" size={14} />{/if}</span>
            </button>
            <button class="ov-row" onclick={() => (edit = { list: l.list, item: it })}>
              <span class="ov-main">
                <span class="ov-name">{it.name}</span>
                {#if it.note}<span class="ov-sub">{it.note}</span>{/if}
              </span>
              {#if it.quantity}<span class="qty">{it.quantity}</span>{/if}
            </button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="ov-empty">{t('overview.shopping.none')}</p>
    {/each}
  {/if}
</Tile>

{#if edit}
  <ItemDialog state={stand} list={edit.list} item={edit.item} onclose={() => (edit = null)} onproduct={toProduct} />
{/if}
{#if product}
  <ProductDialog bind:this={productDialog} state={stand} product={product.product} initial={product.initial} onclose={() => (product = null)} onsaved={productSaved} onscan={() => (scanning = true)} />
{/if}
{#if scanning}
  <ScanDialog state={stand} {list} onpick={(code) => ((scanning = false), productDialog?.setBarcode(code))} onclose={() => (scanning = false)} />
{/if}

<style>
  .target {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0 0;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .target select {
    flex: 1;
    min-width: 0;
    margin: 0;
  }

  .name {
    display: flex;
    min-height: 36px;
    align-items: center;
    gap: 8px;
    margin-top: 8px;
    padding: 0 8px;
    border-radius: 8px;
    color: var(--text-dim);
    font-size: 0.86rem;
    font-weight: 600;
    text-decoration: none;
  }

  .name:hover {
    background: var(--surface-2);
  }

  .name .ov-name {
    flex: 1;
  }

  .ico {
    display: grid;
  }

  .row {
    display: flex;
    min-height: 44px;
  }

  /* Der ganze linke Rand gehört zum Kreis. */
  .tick {
    display: grid;
    flex: none;
    place-items: center;
    width: 48px;
    padding: 0;
    border: none;
    background: none;
    touch-action: manipulation;
  }

  .ring {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border: 2px solid var(--text-dim);
    border-radius: 50%;
  }

  .checked .ring {
    border-color: var(--ok);
    background: var(--ok);
    color: #fff;
  }

  .row .ov-row {
    flex: 1;
    min-width: 0;
    padding-left: 4px;
  }

  .checked .ov-row {
    opacity: 0.55;
    text-decoration: line-through;
  }

  .qty {
    flex: none;
    max-width: 40%;
    overflow: hidden;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .failed {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
    margin-bottom: 10px;
    padding: 8px 10px;
    border: 1px solid var(--danger);
    border-radius: 8px;
    font-size: 0.88rem;
  }
</style>
