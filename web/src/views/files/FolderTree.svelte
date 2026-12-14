<script>
  // Ein Knoten im Ordnerbaum der linken Leiste. Unterordner werden erst beim Aufklappen geladen.
  // Liegt der aktuelle Ordner darunter, klappt der Knoten von selbst auf. Gezogene Einträge lassen
  // sich auf einem Knoten ablegen; bleibt man beim Ziehen kurz darüber, klappt er auf.
  import { untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import FolderTree from './FolderTree.svelte'
  import { get } from '../../lib/api.js'
  import { joinPath, isWithin } from '../../lib/files.js'
  import { longpress } from './press.js'

  // dropTarget: { accepts(e, area, path), drop(e, area, path) } oder null.
  // oncontext(e, { area, path, name }) öffnet das Kontextmenü, beim langen Drücken mit e = null.
  // reveal: { area, path } klappt den Baum bis zu diesem Ordner auf (etwa nach "Neuer Ordner").
  let { area, path, name, icon = 'folder', depth = 0, current, onnavigate, version = 0, dropTarget = null, oncontext = null, reveal = null } = $props()

  let over = $state(false)
  let expandTimer

  let open = $state(false)
  let children = $state(null)

  let here = $derived(current && current.area === area && current.path === path)
  let onTrail = $derived(current && current.area === area && isWithin(current.path, path) && current.path !== path)

  async function load() {
    try {
      const q = new URLSearchParams({ area: String(area), path })
      const res = await get(`/m/files/list?${q}`)
      children = res.entries.filter((e) => e.isDir).map((e) => e.name)
    } catch {
      children = []
    }
  }

  // Auf dem Weg zum aktuellen Ordner aufklappen.
  $effect(() => {
    if ((onTrail || (here && depth === 0)) && !untrack(() => open)) {
      open = true
      if (untrack(() => children) === null) load()
    }
  })

  $effect(() => {
    if (!reveal || reveal.area !== area || !isWithin(reveal.path, path)) return
    untrack(() => {
      if (open) return
      open = true
      if (children === null) load()
    })
  })

  // Nach Änderungen (neuer Ordner, Umbenennen) geladene Unterordner neu holen.
  $effect(() => {
    version
    if (untrack(() => children) !== null) load()
  })

  function dragover(e) {
    if (!dropTarget || !dropTarget.accepts(e, area, path)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    if (!over) {
      over = true
      clearTimeout(expandTimer)
      expandTimer = setTimeout(() => {
        if (over && !open) {
          open = true
          if (children === null) load()
        }
      }, 700)
    }
  }

  function dragleave() {
    over = false
    clearTimeout(expandTimer)
  }

  function drop(e) {
    if (!over) return
    e.preventDefault()
    dragleave()
    dropTarget.drop(e, area, path)
  }

  function toggle(e) {
    e.stopPropagation()
    open = !open
    if (open && children === null) load()
  }
</script>

<div class="node">
  <div
    class="row"
    class:here
    class:over
    role="treeitem"
    aria-selected={here}
    tabindex="-1"
    style:padding-left={8 + depth * 14 + 'px'}
    ondragover={dragover}
    ondragleave={dragleave}
    ondrop={drop}
    oncontextmenu={(e) => oncontext?.(e, { area, path, name })}
    use:longpress={() => oncontext?.(null, { area, path, name })}
  >
    <button class="twisty" class:open aria-label="toggle" onclick={toggle} disabled={children !== null && children.length === 0}>
      {#if children === null || children.length > 0}<Icon name="chevron-right" size={14} />{/if}
    </button>
    <button class="label" onclick={() => onnavigate(area, path)}>
      <Icon name={icon} size={18} />
      <span>{name}</span>
    </button>
  </div>
  {#if open && children}
    {#each children as child (child)}
      <FolderTree {area} path={joinPath(path, child)} name={child} depth={depth + 1} {current} {onnavigate} {version} {dropTarget} {oncontext} {reveal} />
    {/each}
  {/if}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    border-radius: 999px;
    padding-right: 8px;
  }

  .row.over {
    outline: 1px dashed var(--accent);
    background: var(--accent-soft);
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .twisty {
    display: inline-flex;
    width: 22px;
    height: 22px;
    flex: none;
    align-items: center;
    justify-content: center;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
    transition: transform 0.12s;
  }

  .twisty.open {
    transform: rotate(90deg);
  }

  .twisty:disabled {
    opacity: 1;
  }

  .label {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 4px;
    border: none;
    background: none;
    color: inherit;
    text-align: left;
  }

  .label span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
