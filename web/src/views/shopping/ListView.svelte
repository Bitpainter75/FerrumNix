<script>
  // Eine Liste: oben das Feld zum Eintragen, darunter das Offene nach Abteilung als Zeilen oder Kacheln, am
  // Ende das zuletzt Gekaufte. Ein Tipp hakt ab. Der Eintrag bleibt kurz an seinem Platz stehen, damit ein
  // falscher Tipp sofort zurückzunehmen ist und beim schnellen Abhaken nichts unter dem Finger wegrutscht.
  import { onDestroy, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import AddField from './AddField.svelte'
  import Picture from './Picture.svelte'
  import { longpress } from '../files/press.js'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { addItem, checkItem, uncheckItem } from '../../lib/shoppingstore.svelte.js'
  import { checkedItems, estimate, formatPrice, groupItems, matches, openItems } from '../../lib/shopping.js'

  let { state: stand, list, q = '', tiles = false, onscan, onedit, onmenu, onclear } = $props()

  const HOLD_MS = 1600
  const UNDO_MS = 7000

  // Eben Abgehaktes, das noch an seinem Platz steht (id und wie es vorher aussah).
  let held = $state.raw([])
  let holdTimer = null
  let undo = $state.raw([]) // {id, name}, zuletzt Abgehaktes hinten
  let undoTimer = null
  let flash = $state('')
  let note = $state('')
  let flashTimer = null
  onDestroy(() => [holdTimer, undoTimer, flashTimer].forEach(clearTimeout))
  // Andere Liste: nichts mitnehmen.
  let listId = $derived(list.id) // list selbst ist nach jedem Vorgang ein neues Objekt
  $effect(() => {
    listId
    untrack(() => ((held = []), (undo = []), (note = '')))
  })

  const passes = (it) => !q.trim() || matches(q, it.name, it.note)
  let open = $derived(openItems(list))
  let heldIds = $derived(new Set(held))
  let done = $derived(checkedItems(list))
  let shown = $derived([...open, ...done.filter((it) => heldIds.has(it.id))].filter(passes))
  let groups = $derived(groupItems(shown, stand.departments, currentLanguage()))
  let bought = $derived(done.filter((it) => !heldIds.has(it.id) && passes(it)))
  let all = $state(false)
  const FIRST = 12
  let sum = $derived(list.foreign ? { cents: 0, missing: 0 } : estimate(stand, open))

  function tap(it) {
    if (it.checked) {
      held = held.filter((id) => id !== it.id)
      undo = undo.filter((u) => u.id !== it.id)
      uncheckItem(it.id)
      return
    }
    checkItem(it.id)
    navigator.vibrate?.(8)
    held = [...held, it.id]
    clearTimeout(holdTimer)
    holdTimer = setTimeout(() => (held = []), HOLD_MS)
    undo = [...undo, { id: it.id, name: it.name }]
    clearTimeout(undoTimer)
    undoTimer = setTimeout(() => (undo = []), UNDO_MS)
  }

  function undoLast() {
    const last = undo.at(-1)
    if (!last) return
    undo = undo.slice(0, -1)
    held = held.filter((id) => id !== last.id)
    uncheckItem(last.id)
    show(last.id, '')
  }

  function show(id, message) {
    flash = id
    note = message
    clearTimeout(flashTimer)
    flashTimer = setTimeout(() => ((flash = ''), (note = '')), 2600)
    requestAnimationFrame(() => document.querySelector(`[data-shop="${id}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }))
  }

  function add(entry, openItem) {
    const r = addItem(list, entry, openItem)
    show(r.id, r.existing ? t('shopping.alreadyOnName', { name: entry.name }) : '')
  }

  const sub = (it) => [it.note, it.addedBy && it.addedBy !== stand.me && it.addedByName ? t('shopping.addedBy', { name: it.addedByName }) : ''].filter(Boolean).join(' · ')
</script>

<div class="top"><AddField state={stand} {list} onadd={add} {onscan} /></div>

{#if note}<p class="note" role="status">{note}</p>{/if}

{#snippet entry(it)}
  <div class="entry" class:checked={it.checked} class:flash={flash === it.id} data-shop={it.id}>
    <button class="main" aria-pressed={it.checked} onclick={() => tap(it)} oncontextmenu={(e) => onmenu(e, it)} use:longpress={() => onedit(it)}>
      {#if tiles}
        <Picture image={it.image} department={it.department} size={0} icon={44} />
      {:else}
        <span class="ring">{#if it.checked}<Icon name="check-bold" size={16} />{/if}</span>
        <Picture image={it.image} department={it.department} size={44} />
      {/if}
      <span class="txt">
        <span class="nm">{it.name}</span>
        {#if sub(it) && !tiles}<span class="sub">{sub(it)}</span>{/if}
      </span>
      {#if it.quantity}<span class="qty">{it.quantity}</span>{/if}
      {#if tiles && it.checked}<span class="mark"><Icon name="check-bold" size={30} /></span>{/if}
    </button>
    <button class="edit" onclick={() => onedit(it)} title={t('shopping.editItem')} aria-label={t('shopping.editItem') + ': ' + it.name}><Icon name="more" size={20} /></button>
  </div>
{/snippet}

{#if !shown.length}
  <div class="empty">
    <Icon name={q ? 'search' : 'shopping-cart'} size={44} />
    <p>{q ? t('shopping.noneFound') : done.length ? t('shopping.allDone') : t('shopping.listEmpty')}</p>
    {#if !q && !done.length}<p class="dim">{t('shopping.listEmptyHint')}</p>{/if}
  </div>
{/if}

{#if tiles}
  <!-- Kacheln ohne Überschriften, sonst bliebe je Abteilung eine halbe Reihe leer; die Reihenfolge bleibt. -->
  <section class="tiles">
    {#each groups.flatMap((g) => g.items) as it (it.id)}{@render entry(it)}{/each}
  </section>
{:else}
  {#each groups as g (g.key)}
    <section>
      <h3>{t('shopping.dep.' + g.key)}</h3>
      <div class="rows">
        {#each g.items as it (it.id)}{@render entry(it)}{/each}
      </div>
    </section>
  {/each}
{/if}

{#if sum.cents}
  <p class="sum dim">{t(sum.missing ? 'shopping.sumPart' : 'shopping.sum', { price: formatPrice(sum.cents, stand.currency, currentLanguage()), n: sum.missing })}</p>
{/if}

{#if bought.length}
  <section class="bought">
    <h3>{t('shopping.bought')} <button class="plain" onclick={onclear}>{t('shopping.clear')}</button></h3>
    <div class="chips">
      {#each all || q ? bought : bought.slice(0, FIRST) as it (it.id)}
        <button class="chip" data-shop={it.id} onclick={() => (uncheckItem(it.id), show(it.id, ''))} title={t('shopping.putBack')}>
          <Picture image={it.image} department={it.department} size={32} /><span>{it.name}</span><Icon name="undo" size={15} />
        </button>
      {/each}
    </div>
    {#if bought.length > FIRST && !all && !q}<button class="plain" onclick={() => (all = true)}>{t('shopping.showAll', { n: bought.length })}</button>{/if}
  </section>
{/if}

{#if undo.length}
  <div class="undo card" role="status">
    <span>{t('shopping.checkedName', { name: undo.at(-1).name })}</span>
    <button onclick={undoLast}><Icon name="undo" size={18} /> {t('shopping.undo')}</button>
  </div>
{/if}

<style>
  .top {
    position: sticky;
    top: var(--topbar);
    z-index: 6;
    margin: -4px 0 6px;
    padding: 4px 0 8px;
    background: var(--bg);
  }

  .note {
    margin: 0 0 8px;
    color: var(--accent);
  }

  section {
    margin-bottom: 14px;
  }

  h3 {
    margin: 0 0 6px;
    color: var(--text-dim);
    font-size: 0.86rem;
    font-weight: 600;
  }

  .rows {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
    gap: 6px 10px;
  }

  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(108px, 1fr));
    gap: 8px;
  }

  .entry {
    position: relative;
    display: flex;
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    transition: opacity 0.15s;
  }

  .entry.flash {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }

  .main {
    display: flex;
    flex: 1;
    min-width: 0;
    align-items: center;
    gap: 10px;
    padding: 7px 0 7px 12px;
    border: none;
    border-radius: inherit;
    background: none;
    color: var(--text);
    text-align: left;
    /* Kein Markieren von Text und kein Bildmenü beim langen Drücken. */
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
    touch-action: manipulation;
  }

  .rows .main {
    min-height: 60px;
  }

  .ring {
    display: grid;
    flex: none;
    place-items: center;
    width: 28px;
    height: 28px;
    border: 2px solid var(--text-dim);
    border-radius: 50%;
  }

  .checked .ring {
    border-color: var(--ok);
    background: var(--ok);
    color: #fff;
  }

  .txt {
    display: flex;
    flex: 1;
    min-width: 0;
    flex-direction: column;
    line-height: 1.3;
  }

  .nm {
    overflow-wrap: anywhere;
    font-size: 1.05rem;
  }

  .sub {
    overflow: hidden;
    color: var(--text-dim);
    font-size: 0.84rem;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .checked .nm {
    text-decoration: line-through;
  }

  .checked .txt,
  .checked .qty {
    opacity: 0.55;
  }

  .qty {
    flex: none;
    max-width: 40%;
    overflow: hidden;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .edit {
    display: grid;
    flex: none;
    place-items: center;
    width: 48px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .tiles .main {
    flex-direction: column;
    align-items: stretch;
    gap: 5px;
    padding: 7px;
  }

  .tiles .txt {
    flex: none;
    text-align: center;
  }

  .tiles .nm {
    display: -webkit-box;
    overflow: hidden;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    font-size: 0.94rem;
  }

  .tiles .qty {
    max-width: 100%;
    color: var(--accent);
    text-align: center;
  }

  .tiles .edit {
    position: absolute;
    top: 2px;
    right: 2px;
    width: 40px;
    height: 40px;
  }

  .tiles .edit :global(svg) {
    box-sizing: content-box;
    padding: 2px;
    border-radius: 50%;
    background: var(--surface);
    box-shadow: 0 0 0 1px var(--border);
  }

  .mark {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    padding-bottom: 30px;
    border-radius: inherit;
    color: var(--ok);
    background: color-mix(in srgb, var(--surface) 55%, transparent);
  }

  .sum {
    margin: 0 0 14px;
  }

  .bought {
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }

  .bought h3 {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .plain {
    padding: 8px 4px;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 0.9rem;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    display: inline-flex;
    max-width: 100%;
    min-height: 44px;
    align-items: center;
    gap: 7px;
    padding: 4px 12px 4px 5px;
    border-radius: 999px;
    background: var(--surface);
    color: var(--text-dim);
  }

  .chip span:not(:global(.pic)) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .empty {
    display: grid;
    justify-items: center;
    padding: 36px 16px;
    color: var(--text-dim);
    text-align: center;
  }

  .empty p {
    margin: 8px 0 0;
  }

  .undo {
    position: fixed;
    right: 16px;
    bottom: calc(var(--foot-offset) + var(--bottom-nav, 0px) + 12px);
    z-index: 30;
    display: flex;
    max-width: min(440px, calc(100vw - 32px));
    align-items: center;
    gap: 12px;
    padding: 8px 8px 8px 16px;
    box-shadow: var(--shadow);
  }

  .undo span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .undo button {
    flex: none;
    min-height: 44px;
    border-color: var(--accent);
    color: var(--accent);
  }

  @media (max-width: 900px) {
    .undo {
      right: 12px;
      left: 12px;
      max-width: none;
      justify-content: space-between;
    }

    .top {
      margin-top: 0;
    }
  }
</style>
