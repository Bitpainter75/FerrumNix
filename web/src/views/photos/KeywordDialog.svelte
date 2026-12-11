<script>
  // Stichwörter für die ausgewählten Fotos: je Stichwort ein Kästchen mit drei Zuständen (alle,
  // einige, keines). Ein Klick schaltet zwischen alle und keines; "einige" bleibt, bis man es
  // ändert. Neue Stichwörter werden erst beim Übernehmen angelegt und gesetzt. Übernommen wird
  // nur, was sich geändert hat.
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'

  let { items = [], keywords = [], onapply, onclose } = $props()

  const before = {}
  // svelte-ignore state_referenced_locally
  for (const k of keywords) {
    const n = items.filter((i) => (i.kw || []).includes(k.id)).length
    before[k.id] = n === 0 ? 'none' : n === items.length ? 'all' : 'some'
  }
  let choice = $state({ ...before })
  let created = $state([])
  let name = $state('')
  let filter = $state('')

  let shown = $derived(filter.trim() ? keywords.filter((k) => k.name.toLowerCase().includes(filter.trim().toLowerCase())) : keywords)

  function toggle(id) {
    choice[id] = choice[id] === 'all' ? 'none' : 'all'
  }

  function addNew() {
    const n = name.trim()
    if (!n) return
    const known = keywords.find((k) => k.name.toLowerCase() === n.toLowerCase())
    if (known) choice[known.id] = 'all'
    else if (!created.some((c) => c.toLowerCase() === n.toLowerCase())) created = [...created, n]
    name = ''
  }

  let changes = $derived.by(() => {
    const add = []
    const remove = []
    for (const k of keywords) {
      if (choice[k.id] === before[k.id]) continue
      if (choice[k.id] === 'all') add.push(k.id)
      else if (choice[k.id] === 'none') remove.push(k.id)
    }
    return { add, remove, create: created }
  })
  let dirty = $derived(changes.add.length + changes.remove.length + changes.create.length > 0)
</script>

<Dialog title={t('photos.kw.forMany', { n: items.length })} {onclose}>
  <div class="new">
    <input bind:value={name} placeholder={t('photos.kw.newName')} aria-label={t('photos.kw.newName')} onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addNew())} />
    <button onclick={addNew} disabled={!name.trim()}><Icon name="plus" size={16} />{t('photos.kw.add')}</button>
  </div>
  {#if created.length}
    <div class="chips">
      {#each created as c (c)}
        <span class="chip">{c}<button aria-label={t('files.close')} onclick={() => (created = created.filter((x) => x !== c))}><Icon name="close" size={12} /></button></span>
      {/each}
    </div>
  {/if}
  {#if keywords.length > 12}
    <input class="filter" bind:value={filter} placeholder={t('photos.kw.filter')} aria-label={t('photos.kw.filter')} />
  {/if}
  {#if keywords.length}
    <div class="list">
      {#each shown as k (k.id)}
        <label class="row">
          <input type="checkbox" checked={choice[k.id] === 'all'} indeterminate={choice[k.id] === 'some'} onchange={() => toggle(k.id)} />
          <span>{k.name}</span>
        </label>
      {/each}
    </div>
  {:else}
    <p class="dim">{t('photos.kw.none')}</p>
  {/if}
  {#snippet actions()}
    <button onclick={() => onclose?.()}>{t('files.cancel')}</button>
    <button class="accent" disabled={!dirty} onclick={() => onapply?.(changes)}>{t('docbulk.apply')}</button>
  {/snippet}
</Dialog>

<style>
  .list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 45dvh;
    overflow-y: auto;
    margin-top: 10px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 0;
    padding: 6px 4px;
    border-radius: 6px;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row input {
    width: auto;
    height: auto;
    margin: 0;
  }

  .new {
    display: flex;
    gap: 8px;
  }

  .new input,
  .filter {
    flex: 1;
  }

  .filter {
    width: 100%;
    margin-top: 10px;
  }

  .new button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 4px 2px 10px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
  }

  .chip button {
    display: inline-flex;
    padding: 3px;
    border: none;
    background: none;
    color: inherit;
  }
</style>
