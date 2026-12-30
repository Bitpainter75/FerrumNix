<script>
  // Gruppen mehrerer Kontakte: je Gruppe ein Kästchen (bei allen, bei einigen, bei keinem), dazu eine
  // neue. onsave(add, remove) bekommt nur, was sich ändert.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { nextChoice } from '../../lib/docbulk.js'
  import { groupChanges, groupState, splitGroups } from '../../lib/contacts.js'
  import { t } from '../../lib/i18n.js'

  let { items, groups = [], onclose, onsave } = $props()

  let rows = $state(
    untrack(() => {
      const state = groupState(items)
      const of = (name) => state.find((x) => x.name.toLowerCase() === name.toLowerCase())
      return splitGroups([...groups, ...state.map((x) => x.name)]).map((name) => {
        const n = of(name)?.count || 0
        const before = n === 0 ? 'none' : n === items.length ? 'all' : 'some'
        return { name, n, before, now: before }
      })
    }),
  )
  let name = $state('')
  let changes = $derived(groupChanges(rows))
  // Was noch im Feld steht, zählt beim Speichern mit.
  let typed = $derived(splitGroups(name))

  function take() {
    for (const g of typed) {
      const row = rows.find((r) => r.name.toLowerCase() === g.toLowerCase())
      if (row) row.now = 'all'
      else rows.push({ name: g, n: 0, before: 'none', now: 'all' })
    }
    name = ''
  }

  function save() {
    take()
    const c = groupChanges(rows)
    if (c.add.length || c.remove.length) onsave(c.add, c.remove)
    else onclose()
  }
</script>

<Dialog title={t('contacts.groupsOf', { n: items.length })} {onclose}>
  <form class="new" onsubmit={(e) => { e.preventDefault(); take() }}>
    <input type="text" bind:value={name} placeholder={t('contacts.groupNew')} aria-label={t('contacts.groupNew')} maxlength="100" />
    <button type="submit" disabled={!typed.length} title={t('contacts.shareAdd')} aria-label={t('contacts.shareAdd')}><Icon name="plus" size={16} /></button>
  </form>
  <div class="list">
    {#each rows as r (r.name)}
      <label>
        <input type="checkbox" checked={r.now === 'all'} indeterminate={r.now === 'some'} onchange={() => (r.now = nextChoice(r.before, r.now))} />
        <span class="name">{r.name}</span>
        {#if r.before === 'some' && r.now === 'some'}<span class="dim small">{t('docbulk.onSome', { n: r.n, m: items.length })}</span>{/if}
      </label>
    {/each}
  </div>
  {#snippet actions()}
    <button onclick={onclose}>{t('contacts.cancel')}</button>
    <button class="accent" disabled={!typed.length && !changes.add.length && !changes.remove.length} onclick={save}>{t('contacts.save')}</button>
  {/snippet}
</Dialog>

<style>
  .new {
    display: flex;
    gap: 8px;
  }

  .new input {
    flex: 1;
    min-width: 0;
  }

  .list {
    display: flex;
    flex-direction: column;
    max-height: 45dvh;
    margin-top: 10px;
    overflow-y: auto;
  }

  label {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 0;
    padding: 8px 4px;
    border-radius: 6px;
  }

  label:hover {
    background: var(--surface-2);
  }

  label input {
    flex: none;
    width: auto;
    height: auto;
    margin: 0;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
