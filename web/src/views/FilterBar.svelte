<script>
  // Zeile mit den wirksamen Filtern über einer Liste, auf Rechner und Handy gleich: je Filter ein
  // Knopf, der ihn wegnimmt, und "Filter aufheben" für alle auf einmal. Ohne Filter ist sie nicht da.
  // Filter bleiben beim Verlassen eines Bereichs erhalten (lib/sectionmemory.js), deshalb muss man sie
  // sehen. items: [{ icon, label, clear }], onclear hebt alle auf.
  import Icon from './Icon.svelte'
  import { t } from '../lib/i18n.js'

  let { items, onclear } = $props()
</script>

{#if items.length}
  <div class="filterbar" role="group" aria-label={t('filter.title')}>
    {#each items as f (f.label)}
      <button class="chip" title={t('docs.searchRemoveFilter') + ': ' + f.label} aria-label={t('docs.searchRemoveFilter') + ': ' + f.label} onclick={f.clear}>
        <Icon name={f.icon || 'filter'} size={14} /><span>{f.label}</span><Icon name="close" size={12} />
      </button>
    {/each}
    <button class="all" onclick={onclear}><Icon name="close" size={14} />{t('photos.filter.clear')}</button>
  </div>
{/if}

<style>
  .filterbar {
    display: flex;
    flex: none;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-bottom: 10px;
  }

  button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    min-height: 32px;
    padding: 0 10px;
    border-radius: 999px;
    font-size: 0.85rem;
  }

  .chip {
    border: 1px solid var(--accent);
    background: var(--accent-soft);
    color: var(--text);
  }

  .chip span {
    overflow: hidden;
    max-width: 260px;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .all {
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
  }

  @media (max-width: 900px) {
    button {
      min-height: 38px;
    }
  }
</style>
