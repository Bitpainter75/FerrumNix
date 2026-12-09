<script>
  // Ein Eintrag im Seitenbaum der Wiki-Ansicht: Seite oder Kapitel (Ordner, mit eigener Seite,
  // falls es dort index.md gibt). Aufklappen per Pfeil, aktive Seite in Akzentfarbe mit Linie
  // links, senkrechte Führungslinien je Ebene. Ziehen mit der Maus: obere oder untere Hälfte
  // sortiert davor oder dahinter, die Mitte eines Kapitels legt hinein. Ohne drag, oncontext und
  // onadd ist der Baum nur zum Lesen (so im Leselayout veröffentlichter Seiten); mit hrefFor wird
  // die Seite ein echter Link (neuer Tab, Adresse kopieren), der Klick bleibt bei onselect.
  import Self from './WikiTreeNode.svelte'
  import Icon from '../Icon.svelte'
  import { longpress } from '../files/press.js'

  let { node, depth = 0, current, open, ontoggle, onselect, oncontext = null, onadd = null, drag = null, canWrite = false, hrefFor = null } = $props()

  let isOpen = $derived(open.has(node.path))
  let active = $derived(current && (node.page === current || node.path === current))
  let hasKids = $derived(!!node.children?.length)
  let drop = $state('')

  // Langes Drücken nur mit oncontext (im Leselayout veröffentlichter Seiten nicht): ruft denselben
  // Handler wie der Rechtsklick, ohne Position erscheint das Menü als Blatt von unten.
  const sheetEvent = { preventDefault() {}, clientX: null, clientY: null }
  function pressIf(el, cb) {
    const a = cb ? longpress(el, cb) : null
    return { update: (c) => a?.update(c), destroy: () => a?.destroy() }
  }

  function click() {
    if (node.page) onselect(node)
    else ontoggle(node.path)
  }

  function dragstart(e) {
    if (!canWrite || !drag) return
    drag.start(node)
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('application/x-ferrumnix-wiki', node.path)
  }

  function where(e) {
    const r = e.currentTarget.getBoundingClientRect()
    const y = (e.clientY - r.top) / r.height
    if (node.isDir && y > 0.3 && y < 0.7) return 'into'
    return y < 0.5 ? 'before' : 'after'
  }

  function dragover(e) {
    if (!drag?.active || !drag.allowed(node)) return
    e.preventDefault()
    drop = where(e)
  }

  function dropped(e) {
    if (!drag?.active) return
    e.preventDefault()
    const w = where(e)
    drop = ''
    drag.finish(node, w)
  }
</script>

<li class="node" style:--depth={depth}>
  <div
    class="row"
    class:active
    class:drop-before={drop === 'before'}
    class:drop-after={drop === 'after'}
    class:drop-into={drop === 'into'}
    role="treeitem"
    aria-selected={!!active}
    aria-expanded={hasKids ? isOpen : undefined}
    tabindex="-1"
    draggable={canWrite && drag ? 'true' : 'false'}
    ondragstart={dragstart}
    ondragend={() => drag?.end()}
    ondragover={dragover}
    ondragleave={() => (drop = '')}
    ondrop={dropped}
    oncontextmenu={(e) => oncontext?.(e, node)}
    use:pressIf={oncontext ? () => oncontext(sheetEvent, node) : null}
  >
    {#if hasKids || node.isDir}
      <button class="chev" class:open={isOpen} onclick={() => ontoggle(node.path)} aria-label="toggle" tabindex="-1"><Icon name="chevron-right" size={14} /></button>
    {:else}
      <span class="chev-space"></span>
    {/if}
    {#if hrefFor && node.page}
      <a class="label" href={hrefFor(node)} onclick={(e) => { e.preventDefault(); click() }} title={node.title}>{node.title}</a>
    {:else}
      <button class="label" onclick={click} title={node.title}>{node.title}</button>
    {/if}
    {#if canWrite && onadd}
      <button class="add" onclick={() => onadd(node)} title="+" tabindex="-1"><Icon name="plus" size={14} /></button>
    {/if}
  </div>
  {#if hasKids && isOpen}
    <ul class="kids" role="group">
      {#each node.children as child (child.path)}
        <Self node={child} depth={depth + 1} {current} {open} {ontoggle} {onselect} {oncontext} {onadd} {drag} {canWrite} {hrefFor} />
      {/each}
    </ul>
  {/if}
</li>

<style>
  .node {
    list-style: none;
  }

  .row {
    position: relative;
    display: flex;
    align-items: center;
    gap: 2px;
    min-height: 30px;
    padding-right: 4px;
    border-radius: 6px;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.active {
    background: var(--accent-soft);
  }

  .row.active::before {
    content: '';
    position: absolute;
    left: 0;
    top: 5px;
    bottom: 5px;
    width: 3px;
    border-radius: 2px;
    background: var(--accent);
  }

  .row.active .label {
    color: var(--accent);
    font-weight: 600;
  }

  .row.drop-before {
    box-shadow: inset 0 2px 0 var(--accent);
  }

  .row.drop-after {
    box-shadow: inset 0 -2px 0 var(--accent);
  }

  .row.drop-into {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }

  .chev,
  .chev-space {
    flex: none;
    width: 22px;
    height: 22px;
  }

  .chev {
    display: inline-grid;
    place-items: center;
    padding: 0;
    border: none;
    border-radius: 4px;
    background: none;
    color: var(--text-dim);
    transition: transform 0.12s;
  }

  .chev.open {
    transform: rotate(90deg);
  }

  .label {
    flex: 1;
    min-width: 0;
    padding: 4px 4px;
    overflow: hidden;
    border: none;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: 0.92rem;
    text-align: left;
    text-decoration: none;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }

  .add {
    display: none;
    flex: none;
    padding: 3px;
    border: none;
    border-radius: 4px;
    background: none;
    color: var(--text-dim);
  }

  .row:hover .add {
    display: inline-flex;
  }

  .add:hover,
  .chev:hover {
    background: var(--surface-3);
    color: var(--text);
  }

  /* Führungslinie je Ebene. */
  .kids {
    margin: 0 0 0 10px;
    padding: 0 0 0 6px;
    border-left: 1px solid var(--border);
  }

  @media (hover: none) {
    .add {
      display: inline-flex;
    }
  }
</style>
