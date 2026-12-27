<script>
  // Bestand des Haushalts: alle Artikel mit Bild, letztem Preis und Markt, zu durchsuchen und nach Abteilung.
  import Icon from '../Icon.svelte'
  import Picture from './Picture.svelte'
  import { longpress } from '../files/press.js'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { findOpen, formatPrice, groupItems, matches } from '../../lib/shopping.js'

  let { state: stand, list = null, q = '', department = '', filtered = false, onopen, onmenu, onadd } = $props()

  let shown = $derived(stand.products.filter((p) => (!department || (p.department || 'other') === department) && (!q.trim() || matches(q, p.name, p.brand, p.note, p.barcode, p.size))))
  let groups = $derived(groupItems(shown, stand.departments, currentLanguage()))
  const market = (id) => stand.markets.find((m) => m.id === id)?.name || ''
  const sub = (p) => [p.brand, p.size].filter(Boolean).join(', ')
</script>

{#each groups as g (g.key)}
  <section>
    <h3>{t('shopping.dep.' + g.key)}</h3>
    <div class="rows">
      {#each g.items as p (p.id)}
        <div class="row">
          <button class="main" onclick={() => onopen(p)} oncontextmenu={(e) => onmenu(e, p)} use:longpress={() => onmenu(null, p)}>
            <Picture image={p.image} department={p.department} size={52} />
            <span class="txt"><span class="nm">{p.name}</span>{#if sub(p)}<span class="dim">{sub(p)}</span>{/if}</span>
            {#if p.priceCents || p.marketId}<span class="price">{#if p.priceCents}<strong>{formatPrice(p.priceCents, stand.currency, currentLanguage())}</strong>{/if}<span class="dim">{market(p.marketId)}</span></span>{/if}
          </button>
          {#if list && !list.foreign}
            {@const on = !!findOpen(list, p.id, p.name)}
            <button class="put" class:on disabled={on} onclick={() => onadd(p)} title={on ? t('shopping.alreadyOn') : t('shopping.putOn', { list: list.name })} aria-label={(on ? t('shopping.alreadyOn') : t('shopping.putOn', { list: list.name })) + ': ' + p.name}><Icon name={on ? 'check' : 'plus'} size={20} /></button>
          {/if}
        </div>
      {/each}
    </div>
  </section>
{:else}
  <div class="empty dim">
    <Icon name="basket" size={44} />
    <p>{filtered ? t('shopping.noneFound') : t('shopping.noProducts')}</p>
    {#if !filtered}<p>{t('shopping.noProductsHint')}</p>{/if}
  </div>
{/each}

<style>
  h3 {
    margin: 12px 0 6px;
    color: var(--text-dim);
    font-size: 0.86rem;
    font-weight: 600;
  }

  .rows {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 360px), 1fr));
    gap: 6px 10px;
  }

  .row {
    display: flex;
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
  }

  .main {
    display: flex;
    flex: 1;
    min-width: 0;
    align-items: center;
    gap: 12px;
    padding: 7px 4px 7px 8px;
    border: none;
    border-radius: inherit;
    background: none;
    text-align: left;
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
  }

  .txt,
  .price {
    display: flex;
    min-width: 0;
    flex-direction: column;
    line-height: 1.3;
  }

  .txt {
    flex: 1;
  }

  .nm {
    overflow-wrap: anywhere;
  }

  .dim {
    overflow: hidden;
    font-size: 0.84rem;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .price {
    flex: none;
    max-width: 38%;
    text-align: right;
  }

  .put {
    display: grid;
    flex: none;
    place-items: center;
    width: 50px;
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
  }

  .put.on {
    color: var(--ok);
    opacity: 1;
  }

  .empty {
    display: grid;
    justify-items: center;
    padding: 40px 16px;
    font-size: 1rem;
    text-align: center;
    white-space: normal;
  }

  .empty p {
    margin: 8px 0 0;
  }
</style>
