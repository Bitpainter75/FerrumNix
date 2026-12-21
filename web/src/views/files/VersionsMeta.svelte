<script>
  // Zwei Stände einer Datei, die sich nicht zeilenweise vergleichen lassen (Bilder, PDF, kaputte
  // Office-Dateien): Angaben nebeneinander, Prüfsumme gleich oder verschieden, bei Bildern beide
  // Bilder. Zurückholen geht hier nur als Ganzes (Knopf im Kopf über head).
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'

  // left, right: {label, size, sha256, when (Sekunden), author, note, image (Adresse oder '')};
  // head(side) setzt Knöpfe in den Kopf einer Seite.
  let { left, right, head } = $props()

  let same = $derived(!!left.sha256 && left.sha256 === right.sha256)
  const date = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')
</script>

<div class="vmeta">
  <div class="verdict card" class:same class:diff={!same}>
    {#if same}
      <Icon name="check" size={18} /><span>{t('compare.contentSame')}</span>
    {:else}
      <Icon name="diff" size={18} /><span>{t(left.size !== right.size ? 'compare.contentDiffersSize' : 'compare.contentDiffers')}</span>
    {/if}
  </div>
  <div class="cols">
    {#each [['left', left], ['right', right]] as [side, d] (side)}
      <section class="side card">
        <header>
          <span class="tag">{t(side === 'left' ? 'compare.left' : 'compare.right')}</span>
          {#if !head}<strong title={d.label}>{d.label}</strong>{/if}
          {#if head}{@render head(side)}{/if}
        </header>
        {#if d.image}
          <div class="pic"><img src={d.image} alt={d.label} loading="lazy" /></div>
        {/if}
        <dl>
          <dt>{t('files.size')}</dt>
          <dd class:hi={left.size !== right.size}>{formatBytes(d.size)}</dd>
          {#if d.when}
            <dt>{t('files.modified')}</dt>
            <dd>{date(d.when)}</dd>
          {/if}
          {#if d.author}
            <dt>{t('versions.author')}</dt>
            <dd>{d.author}</dd>
          {/if}
          {#if d.note}
            <dt>{t('versions.note')}</dt>
            <dd>{t('history.note.' + d.note)}</dd>
          {/if}
          <dt>SHA-256</dt>
          <dd class="hash" class:hi={!same}>{d.sha256}</dd>
        </dl>
      </section>
    {/each}
  </div>
</div>

<style>
  .vmeta {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .verdict {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    font-weight: 600;
  }

  .verdict.same {
    color: #3fb950;
  }

  .verdict.diff {
    color: var(--accent);
  }

  .cols {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .side {
    padding: 12px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex-wrap: wrap;
  }

  header strong {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag {
    font-size: 0.75rem;
    color: var(--text-dim);
    text-transform: uppercase;
  }

  .pic {
    display: flex;
    justify-content: center;
    background: var(--surface-2);
    border-radius: 8px;
    padding: 8px;
  }

  .pic img {
    max-width: 100%;
    max-height: 50vh;
    object-fit: contain;
  }

  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 6px 12px;
    margin: 0;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    word-break: break-word;
  }

  dd.hi {
    color: var(--accent);
  }

  .hash {
    font-family: var(--font-mono);
    font-size: 0.75rem;
  }

  @media (max-width: 900px) {
    .cols {
      grid-template-columns: 1fr;
    }
  }
</style>
