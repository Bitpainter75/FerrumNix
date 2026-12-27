<script>
  // Bild eines Artikels oder Eintrags; ohne Bild (oder ohne Netz nicht zur Hand) das Symbol der Abteilung.
  import Icon from '../Icon.svelte'
  import { departmentIcons, imageUrl } from '../../lib/shopping.js'

  let { image = '', src = '', department = '', size = 40, icon = 0 } = $props()
  let url = $derived(src || imageUrl(image))
  let broken = $state('')
</script>

<span class="pic" style:width={size ? size + 'px' : '100%'} style:height={size ? size + 'px' : null}>
  {#if url && broken !== url}
    <img src={url} alt="" loading="lazy" decoding="async" draggable="false" onerror={() => (broken = url)} />
  {:else}
    <Icon name={departmentIcons[department] || 'basket'} size={icon || Math.round((size || 60) * 0.55)} />
  {/if}
</span>

<style>
  .pic {
    display: grid;
    flex: none;
    place-items: center;
    aspect-ratio: 1;
    overflow: hidden;
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text-dim);
  }

  img {
    width: 100%;
    height: 100%;
    /* Produktfotos sind meist hochkant auf Weiß: ganz zeigen. */
    object-fit: contain;
    background: #fff;
  }
</style>
