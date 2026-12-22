<script>
  // Listenansicht: eine Zeile je Eintrag mit Größe und Datum, auf dem Handy kompakt. Vorn ein
  // Auswahlkästchen je Zeile, im Kopf eines für alle. Ordnerzeilen nehmen gezogene Einträge an.
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import SelectBox from '../SelectBox.svelte'
  import { longpress } from './press.js'
  import FileBadge from './FileBadge.svelte'

  // ontoggle: Kästchen einer Zeile; ontoggleall: Kästchen im Kopf. Ohne ontoggle keine Kästchen.
  // dnd: { draggable, start(e, it), accepts(e, it), drop(e, it), end() } oder null.
  // onaux: Mittelklick auf eine Zeile (Reiter der Werkbank), sonst null.
  let {
    items,
    selected,
    onclick,
    ondblclick,
    oncontext,
    onlongpress,
    onmore,
    ontoggle = null,
    ontoggleall = null,
    dnd = null,
    showPlace = false,
    onaux = null,
  } = $props()

  // Gestaltung "Werkbank": dichte Zeilen mit Kürzel-Abzeichen statt Symbol.

  let selecting = $derived(selected.size > 0)
  let allSelected = $derived(items.length > 0 && items.every((i) => selected.has(i.key)))
  let dropKey = $state(null)

  const date = (s) => formatDateTime(new Date(s * 1000).toISOString())

  function onkey(e, it) {
    if (e.key === 'Enter') ondblclick(it)
    else if (e.key === ' ' && ontoggle) {
      e.preventDefault()
      ontoggle(it)
    }
  }

  function dragover(e, it) {
    if (!dnd || !it.isDir || !dnd.accepts(e, it)) return
    e.preventDefault()
    e.stopPropagation()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    dropKey = it.key
  }

  function drop(e, it) {
    if (dropKey !== it.key) return
    e.preventDefault()
    e.stopPropagation()
    dropKey = null
    dnd.drop(e, it)
  }
</script>

<div class="list" class:checks={!!ontoggle} class:selecting>
  <div class="row head">
    {#if ontoggle}
      <input
        class="check"
        type="checkbox"
        checked={allSelected}
        indeterminate={selecting && !allSelected}
        aria-label={t('select.all')}
        onclick={() => ontoggleall?.()}
      />
    {/if}
    <span>{t('files.name')}</span>
    <span class="size">{t('files.size')}</span>
    <span class="date">{t('files.modified')}</span>
    <span></span>
  </div>
  {#each items as it (it.key)}
    <div
      class="row item"
      class:sel={selected.has(it.key)}
      class:drop={dropKey === it.key}
      role="button"
      tabindex="0"
      data-nav-key={it.key}
      draggable={dnd?.draggable ?? false}
      onclick={(e) => onclick(e, it)}
      ondblclick={() => ondblclick(it)}
      onmousedown={(e) => onaux && e.button === 1 && e.preventDefault()}
      onauxclick={(e) => onaux && e.button === 1 && onaux(e, it)}
      oncontextmenu={(e) => oncontext(e, it)}
      onkeydown={(e) => onkey(e, it)}
      ondragstart={(e) => dnd?.start(e, it)}
      ondragend={() => dnd?.end()}
      ondragover={(e) => dragover(e, it)}
      ondragleave={() => dropKey === it.key && (dropKey = null)}
      ondrop={(e) => drop(e, it)}
      use:longpress={() => onlongpress(it)}
    >
      {#if ontoggle}
        <span class="check box">
          <SelectBox checked={selected.has(it.key)} label={t('select.item', { name: it.name })} onpick={(e) => (e.shiftKey && selecting ? onclick(e, it) : ontoggle(it))} />
        </span>
      {/if}
      <span class="name">
        <FileBadge item={it} />
        <span class="label">
          <span class="text">{it.name}</span>
          <span class="meta dim">
            {#if showPlace}{it.place}{:else}{it.isDir ? '' : formatBytes(it.size)} {date(it.mtime)}{/if}
          </span>
        </span>
      </span>
      <span class="size dim">{it.isDir ? '' : formatBytes(it.size)}</span>
      <span class="date dim">{date(it.mtime)}</span>
      <button class="more" title={t('files.actions')} onclick={(e) => { e.stopPropagation(); onmore(e, it) }}><Icon name="more" /></button>
    </div>
  {/each}
</div>

<style>
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 110px 160px 40px;
    align-items: center;
    gap: 8px;
    padding: 0 8px;
    border-radius: 8px;
    border: 1px solid transparent;
  }

  .checks .row {
    grid-template-columns: 24px minmax(0, 1fr) 110px 160px 40px;
  }

  .head {
    padding-top: 6px;
    padding-bottom: 6px;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .check.box {
    display: inline-flex;
  }

  .item {
    position: relative;
    cursor: default;
    user-select: none;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.sel {
    background: var(--accent-soft);
    border-color: var(--accent);
  }

  .item.drop {
    background: var(--accent-soft);
    border-color: var(--accent);
    border-style: dashed;
  }

  /* Kästchen: bei Mausberührung, während einer Auswahl und auf Geräten ohne Maus sichtbar; das
     im Kopf immer. */
  .check {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
    cursor: pointer;
  }

  .item .check {
    opacity: 0;
    transition: opacity 0.1s;
  }

  .item:hover .check,
  .item:focus-within .check,
  .item.sel .check,
  .selecting .item .check {
    opacity: 1;
  }

  @media (hover: none) {
    .item .check {
      opacity: 1;
    }
  }

  .name {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    padding: 9px 0;
  }



  .label {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .meta {
    display: none;
    font-size: 0.78rem;
  }

  .size,
  .date {
    font-size: 0.88rem;
    white-space: nowrap;
  }

  .size {
    text-align: right;
  }

  .more {
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  /* Gestaltung "Werkbank": dichtere Zeilen, Größe und Datum in Festbreitenschrift. */
  .item {
    min-height: 40px;
    border-radius: 6px;
  }

  .item .name {
    padding: 4px 0;
    gap: 10px;
  }

  .item.sel {
    border-color: transparent;
    box-shadow: inset 0 0 0 1px var(--accent);
  }

  .size,
  .date,
  .meta {
    font-family: var(--font-mono, monospace);
    color: var(--text-dim);
  }

  .size,
  .date {
    font-size: 0.8rem;
  }

  .more {
    padding: 4px;
  }

  @media (max-width: 720px) {
    .item {
      min-height: 48px;
    }

    .row {
      grid-template-columns: minmax(0, 1fr) 40px;
    }

    .checks .row {
      grid-template-columns: 24px minmax(0, 1fr) 40px;
    }

    .head,
    .size,
    .date {
      display: none;
    }

    .meta {
      display: block;
    }
  }
</style>
