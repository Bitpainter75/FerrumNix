<script>
  // Auswahl mehrerer Schlagworte: gewählte als Chips, darunter ein Suchfeld mit Treffern. Gibt es
  // den eingetippten Namen noch nicht, lässt er sich gleich anlegen (gemeinsam oder privat).
  import TagChips from './TagChips.svelte'
  import { docData, addTag } from '../../lib/docstore.svelte.js'
  import { textOn } from '../../lib/docs.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { floating } from '../../lib/floating.js'
  import { addTagFilter, withoutFilter } from '../../lib/docsearch.js'
  import { initialActive, stepActive } from '../../lib/pickeropts.js'

  // without: im Filter ein erster Eintrag "Ohne Schlagworte" (value ist dann [-1]).
  let { value = [], onchange, disabled = false, without = false } = $props()

  let query = $state('')
  let open = $state(false)
  let error = $state('')
  let root
  let field = $state(null)
  let drop = $state(null)

  let matches = $derived(
    docData.tags
      .filter((x) => !value.includes(x.id) && x.name.toLowerCase().includes(query.trim().toLowerCase()))
      .slice(0, 12),
  )
  let exact = $derived(docData.tags.some((x) => x.name.toLowerCase() === query.trim().toLowerCase()))
  // Einträge der Liste in Reihenfolge; Enter nimmt den hervorgehobenen.
  let isWithout = $derived(without && value.includes(withoutFilter))
  let offerWithout = $derived(without && !isWithout && t('docs.withoutTags').toLowerCase().includes(query.trim().toLowerCase()))
  let opts = $derived([
    ...(offerWithout ? [{ id: withoutFilter, name: t('docs.withoutTags') }] : []),
    ...matches.map((x) => ({ id: x.id, name: x.name })),
    ...(query.trim() && !exact ? [{ create: true }, { create: true, private: true }] : []),
  ])
  let active = $state(-1)
  $effect(() => {
    active = initialActive(opts, query)
  })

  function pick(o) {
    if (!o) return
    if (o.create) create(!!o.private)
    else add(o.id)
  }

  function add(id) {
    onchange(addTagFilter(value, id))
    query = ''
    // "Ohne Schlagworte" ist eine ganze Wahl, weitere kommen nicht dazu.
    if (id === withoutFilter) open = false
  }

  function remove(id) {
    onchange(value.filter((x) => x !== id))
  }

  async function create(isPrivate) {
    error = ''
    try {
      const tag = await addTag(query, isPrivate)
      add(tag.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  function onkey(e) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      open = true
      active = stepActive(active, opts.length, e.key === 'ArrowDown' ? 1 : -1)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (query.trim()) pick(opts[active])
    } else if (e.key === 'Backspace' && !query && value.length) {
      remove(value[value.length - 1])
    } else if (e.key === 'Escape' && open) {
      // Nur die Liste schließen, nicht den Dialog darum.
      e.stopPropagation()
      open = false
    }
  }

  // Die Liste hängt am Ende der Seite (lib/floating.js): ein Druck außerhalb von Feld und Liste
  // schließt sie. pointerdown statt click, weil eine gewählte Zeile beim Klick schon fehlt.
  function onwindowdown(e) {
    if (open && root && !root.contains(e.target) && !drop?.contains(e.target)) open = false
  }
</script>

<svelte:window onpointerdown={onwindowdown} />

<div class="picker" bind:this={root} class:disabled>
  <div class="field" bind:this={field}>
    {#if isWithout}<span class="without">{t('docs.withoutTags')}<button type="button" aria-label={t('docs.clearFilters')} onclick={() => remove(withoutFilter)}>x</button></span>{/if}
    <TagChips ids={value} small onremove={disabled ? null : remove} />
    {#if !disabled}
      <input
        bind:value={query}
        placeholder={value.length ? '' : t('docs.addTag')}
        onfocus={() => (open = true)}
        oninput={() => (open = true)}
        onkeydown={onkey}
        aria-label={t('docs.addTag')}
      />
    {/if}
  </div>
  {#if open && !disabled && (offerWithout || matches.length || (query.trim() && !exact))}
    <!-- Ein Druck auf eine Zeile nimmt dem Feld den Fokus nicht: weitertippen geht sofort. -->
    <div class="drop card" bind:this={drop} use:floating={field} role="listbox" tabindex="-1" onmousedown={(e) => e.preventDefault()}>
      {#if offerWithout}<button type="button" class="opt dim" class:act={active === 0} onclick={() => add(withoutFilter)}>{t('docs.withoutTags')}</button>{/if}
      {#each matches as tag, i (tag.id)}
        <button type="button" class="opt" class:act={i + (offerWithout ? 1 : 0) === active} onclick={() => add(tag.id)}>
          <span class="dot" style:background={tag.color} style:color={textOn(tag.color)}></span>
          {tag.name}
          {#if tag.private}<span class="dim small">{t('docs.private')}</span>{/if}
        </button>
      {/each}
      {#if query.trim() && !exact}
        <button type="button" class="opt new" class:act={active === opts.length - 2} onclick={() => create(false)}>{t('docs.createTag', { name: query.trim() })}</button>
        <button type="button" class="opt new" class:act={active === opts.length - 1} onclick={() => create(true)}>{t('docs.createPrivateTag', { name: query.trim() })}</button>
      {/if}
    </div>
  {/if}
  {#if error}<p class="error small">{error}</p>{/if}
</div>

<style>
  .picker {
    position: relative;
  }

  .field {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    /* So hoch wie die übrigen Felder (theme.css), damit es neben ihnen fluchtet. */
    min-height: var(--field-h);
    padding: 4px 8px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
  }

  .disabled .field {
    background: none;
    border-style: dashed;
  }

  .field input {
    /* Feld im Rahmen der Chips: keine feste Höhe der Felder (theme.css). */
    height: auto;
    flex: 1;
    min-width: 90px;
    width: auto;
    margin: 0;
    padding: 4px 2px;
    border: none;
    background: none;
  }

  /* Lage, Breite und Höhe setzt lib/floating.js (fest, am Ende der Seite). */
  .drop {
    max-height: 260px;
    overflow-y: auto;
    padding: 4px;
    box-shadow: var(--shadow);
  }

  .opt {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 7px 8px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .opt:hover,
  .opt.act {
    background: var(--surface-2);
  }

  .opt.new {
    color: var(--accent);
  }

  .without {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 0 7px;
    border: 1px solid var(--border);
    border-radius: 999px;
    font-size: 0.74rem;
    font-weight: 600;
    line-height: 1.5;
    white-space: nowrap;
  }

  .without button {
    padding: 0 2px;
    border: none;
    background: none;
    color: inherit;
    font-size: 0.8rem;
    line-height: 1;
  }

  .dot {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    flex: none;
  }

  .small {
    font-size: 0.78rem;
  }
</style>
