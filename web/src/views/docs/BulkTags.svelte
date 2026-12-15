<script>
  // Schlagworte einer Auswahl: alle, die sie trägt, mit Zahl und Kästchen (bei allen, bei einigen,
  // bei keinem), darunter Hinzufügen. Vorgeschlagene (Eingang, noch nichts gesetzt) stehen
  // getrennt. onchange({add, remove, take}) meldet nur Änderungen; take: Dokumente,
  // die zuerst die vorgeschlagenen bekommen, sonst gälten sie nach dem Hinzufügen nicht mehr.
  import { untrack } from 'svelte'
  import TagChips from './TagChips.svelte'
  import TagPicker from './TagPicker.svelte'
  import { docData, skippedTagSuggestions } from '../../lib/docstore.svelte.js'
  import { tagState, tagChanges, nextChoice } from '../../lib/docbulk.js'
  import { t } from '../../lib/i18n.js'

  let { docs = [], onchange } = $props()

  const total = untrack(() => docs.length)
  const tags = untrack(() => tagState(docs, skippedTagSuggestions))
  const before = Object.fromEntries(tags.set.map((x) => [x.id, x.count === total ? 'all' : 'some']))
  const counts = Object.fromEntries(tags.set.map((x) => [x.id, x.count]))

  let choice = $state({ ...before })
  let added = $state([])
  // null: folgt dem Hinzufügen.
  let takeChoice = $state(null)

  const nameOf = (id) => docData.tags.find((x) => x.id === id)?.name
  let rows = $derived([...tags.set.map((x) => x.id), ...added].filter((id) => nameOf(id)))
  let suggested = $derived(tags.suggested.filter((x) => nameOf(x.id)))
  let changes = $derived(tagChanges(before, choice))
  let take = $derived(suggested.length > 0 && (takeChoice ?? changes.add.length > 0))

  $effect(() => onchange?.({ ...changes, take: take ? tags.open : [] }))

  function pick(ids) {
    for (const id of ids) {
      if (!(id in before) && !added.includes(id)) added = [...added, id]
      choice[id] = 'all'
    }
  }

  function toggle(id) {
    if (id in before) {
      choice[id] = nextChoice(before[id], choice[id])
      return
    }
    // Ein eben hinzugefügtes verschwindet wieder aus der Liste.
    added = added.filter((x) => x !== id)
    delete choice[id]
  }

  function note(id) {
    const was = before[id] || 'none'
    if (choice[id] !== was) return choice[id] === 'all' ? t('docbulk.willSet') : t('docbulk.willRemove')
    return was === 'all' ? t('docbulk.onAll') : t('docbulk.onSome', { n: counts[id], m: total })
  }
</script>

{#if rows.length}
  <div class="list">
    {#each rows as id (id)}
      <label class="row">
        <input type="checkbox" checked={choice[id] === 'all'} indeterminate={choice[id] === 'some'} onchange={() => toggle(id)} />
        <span class="name"><TagChips ids={[id]} /></span>
        <span class="note small" class:dim={choice[id] === before[id]} class:changed={choice[id] !== before[id]}>{note(id)}</span>
      </label>
    {/each}
  </div>
{:else}
  <p class="dim">{t('docbulk.tagsNone')}</p>
{/if}

<div class="add">
  <span class="dim small">{t('docbulk.tagsAdd')}</span>
  <TagPicker value={[]} onchange={pick} />
</div>

{#if suggested.length}
  <div class="sug">
    <span class="dim small">{t('docbulk.tagsSuggested')}</span>
    <div class="chips">
      {#each suggested as x (x.id)}<span class="one"><TagChips ids={[x.id]} small /><span class="dim small">{t('docbulk.onSome', { n: x.count, m: total })}</span></span>{/each}
    </div>
    <label class="row"><input type="checkbox" checked={take} onchange={(e) => (takeChoice = e.currentTarget.checked)} /><span>{t('docbulk.tagsTake')}</span></label>
    <p class="dim small">{t('docbulk.tagsTakeHint')}</p>
  </div>
{/if}

<style>
  .list {
    display: flex;
    flex-direction: column;
    max-height: 40dvh;
    overflow-y: auto;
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
    flex: none;
    width: auto;
    height: auto;
    margin: 0;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
  }

  .note {
    flex: none;
  }

  .changed {
    color: var(--accent);
  }

  .add,
  .sug {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 12px;
  }

  .sug {
    padding: 8px 10px;
    border: 1px dashed var(--border);
    border-radius: 8px;
  }

  .sug p {
    margin: 0;
  }

  .chips,
  .one {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 12px;
  }

  .one {
    gap: 5px;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
