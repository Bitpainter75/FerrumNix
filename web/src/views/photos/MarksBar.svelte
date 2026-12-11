<script>
  // Eigene Markierungen eines Fotos in einer Zeile: Favorit, Sterne und Farbetikett. Ein Klick auf
  // den gesetzten Stern nimmt die Sterne weg, ein Klick auf das gesetzte Etikett das Etikett.
  // Steht im Betrachter unter dem Bild; info ist ein wahlweiser Text davor (Datum, Kamera).
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { photoLabels } from '../../lib/photos.js'

  let { item, onchange, info = '' } = $props()
</script>

<div class="marks">
  {#if info}<span class="info">{info}</span>{/if}
  <button class="heart" class:on={item?.fav} title={t('photos.favorite')} aria-label={t('photos.favorite')} aria-pressed={!!item?.fav} data-write onclick={() => onchange({ favorite: !item?.fav })}>
    <Icon name={item?.fav ? 'heart-fill' : 'heart'} size={20} />
  </button>
  <span class="stars" role="group" aria-label={t('photos.rating')}>
    {#each [1, 2, 3, 4, 5] as n (n)}
      <button class="star" class:on={(item?.rating || 0) >= n} title={(n === 1 ? t('photos.starsOne') : t('photos.stars', { n }))} aria-label={(n === 1 ? t('photos.starsOne') : t('photos.stars', { n }))} data-write onclick={() => onchange({ rating: item?.rating === n ? 0 : n })}>
        <Icon name={(item?.rating || 0) >= n ? 'star-fill' : 'star'} size={18} />
      </button>
    {/each}
  </span>
  <span class="labels" role="group" aria-label={t('photos.label')}>
    {#each photoLabels as l, i (l.id)}
      <button
        class="dot"
        class:on={item?.label === l.hex}
        style:--label={l.hex}
        title={t('photos.label.' + l.id) + ' (Alt+' + (i + 1) + ')'}
        aria-label={t('photos.label.' + l.id)}
        data-write
        onclick={() => onchange({ label: item?.label === l.hex ? '' : l.hex })}
      ></button>
    {/each}
  </span>
</div>

<style>
  .marks {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 14px;
    justify-content: center;
  }

  .info {
    color: #a6afb7;
    font-size: 0.85rem;
    margin-right: auto;
  }

  button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 4px;
    border: none;
    background: none;
    color: inherit;
    border-radius: 6px;
  }

  .heart.on {
    color: #e74c3c;
  }

  .stars {
    display: inline-flex;
  }

  .star.on {
    color: #facc15;
  }

  .labels {
    display: inline-flex;
    gap: 2px;
  }

  .dot {
    width: 26px;
    height: 26px;
  }

  .dot::after {
    content: '';
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--label);
    border: 2px solid transparent;
  }

  .dot.on::after {
    border-color: #fff;
    box-shadow: 0 0 0 2px var(--label);
  }
</style>
