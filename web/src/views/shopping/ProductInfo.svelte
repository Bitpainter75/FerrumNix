<script>
  // Angaben aus dem Netz zu einem Artikel (Nährwerte je 100 g bzw. ml, Allergene, Zutaten) und woher
  // sie sind: die Lizenzen der Daten und Bilder verlangen die Nennung dort,
  // wo man sie sieht. Ausführlich stehen sie unter "Über FerrumNix".
  import { t, currentLanguage } from '../../lib/i18n.js'

  let { info = null, source = '', barcode = '' } = $props()

  const rows = [['energy-kcal', 'kcal', 0], ['energy-kj', 'kJ', 0], ['fat', 'g', 1], ['saturated-fat', 'g', 1], ['carbohydrates', 'g', 1], ['sugars', 'g', 1], ['fiber', 'g', 1], ['proteins', 'g', 1], ['salt', 'g', 2]]
  const allergenNames = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame-seeds', 'sulphur-dioxide-and-sulphites', 'lupin', 'molluscs']
  const sites = { openfoodfacts: ['Open Food Facts', 'world.openfoodfacts.org'], openbeautyfacts: ['Open Beauty Facts', 'world.openbeautyfacts.org'], openpetfoodfacts: ['Open Pet Food Facts', 'world.openpetfoodfacts.org'], openproductsfacts: ['Open Products Facts', 'world.openproductsfacts.org'] }

  let values = $derived(rows.filter(([k]) => Number.isFinite(info?.nutriments?.[k])))
  let site = $derived(sites[String(source).toLowerCase().replace(/[^a-z]/g, '')] || (source ? [source, ''] : null))
  const number = (v, digits) => new Intl.NumberFormat(currentLanguage(), { maximumFractionDigits: digits }).format(v)
  const allergen = (a) => {
    const k = String(a).replace(/^[a-z]{2}:/, '')
    return allergenNames.includes(k) ? t('shopping.allergen.' + k) : k.replace(/-/g, ' ')
  }
  let score = $derived(/^[a-e]$/i.test(info?.nutriscore || '') ? info.nutriscore.toLowerCase() : '')
</script>

{#if values.length || score || info?.allergens?.length || info?.ingredients}
  <div class="info">
    {#if score}
      <p class="score">Nutri-Score <span>{#each ['a', 'b', 'c', 'd', 'e'] as s (s)}<i class={s} class:on={s === score}>{s.toUpperCase()}</i>{/each}</span></p>
    {/if}
    {#if values.length}
      <table>
        <thead><tr><th>{t('shopping.nutrition')}</th><th>{t('shopping.per100')}</th></tr></thead>
        <tbody>{#each values as [k, unit, digits] (k)}<tr><td>{t('shopping.nutr.' + k)}</td><td>{number(info.nutriments[k], digits)} {unit}</td></tr>{/each}</tbody>
      </table>
    {/if}
    {#if info?.allergens?.length}<p><strong>{t('shopping.allergens')}:</strong> {info.allergens.map(allergen).join(', ')}</p>{/if}
    {#if info?.ingredients}<p><strong>{t('shopping.ingredients')}:</strong> {info.ingredients}</p>{/if}
    {#if info?.allergens?.length || info?.ingredients}<p class="dim source">{t('shopping.sourceCheck')}</p>{/if}
  </div>
{/if}
{#if site}
  <p class="dim source">
    {t('shopping.source')}: {#if site[1]}<a href={`https://${site[1]}/${barcode ? 'product/' + barcode : ''}`} target="_blank" rel="noopener noreferrer">{site[0]}</a>{:else}{site[0]}{/if} ({t('shopping.sourceLicense')})
  </p>
{/if}

<style>
  .info {
    margin-bottom: 10px;
  }

  table {
    width: 100%;
    margin-bottom: 10px;
    border-collapse: collapse;
  }

  th,
  td {
    padding: 5px 0;
    border-bottom: 1px solid var(--border);
    text-align: left;
  }

  th:last-child,
  td:last-child {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  p {
    margin: 0 0 8px;
    overflow-wrap: anywhere;
  }

  .score {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .score span {
    display: inline-flex;
    gap: 2px;
  }

  i {
    display: grid;
    place-items: center;
    width: 22px;
    height: 24px;
    border-radius: 5px;
    color: #fff;
    font-size: 0.8rem;
    font-style: normal;
    font-weight: 700;
    opacity: 0.3;
  }

  .on {
    height: 30px;
    width: 28px;
    font-size: 1rem;
    opacity: 1;
  }

  .a { background: #038141; }
  .b { background: #5f9a1c; }
  .c { background: #b98a00; }
  .d { background: #d96a0b; }
  .e { background: #d43a13; }

  .source {
    font-size: 0.82rem;
  }
</style>
