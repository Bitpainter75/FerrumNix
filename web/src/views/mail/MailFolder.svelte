<script>
  // Ein Ordner im Ordnerbaum des Mail-Clients, mit Unterordnern. Sonderordner haben eigene
  // Symbole und übersetzte Namen; ungelesene stehen fett mit Zahl. Mails lassen sich mit der
  // Maus auf einen Ordner ziehen (Verschieben).
  import Self from './MailFolder.svelte'
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { mailDragType } from '../../lib/mailclient.js'
  import { longpress } from '../files/press.js'

  let { node, depth = 0, current = '', onpick, ondropmails, oncontext } = $props()

  const icons = { inbox: 'inbox', sent: 'send', drafts: 'edit', trash: 'trash', junk: 'alert', archive: 'archive' }
  let open = $state(true)
  let over = $state(false)

  let label = $derived(node.special ? t('mailclient.folder.' + node.special) : node.name)

  function dragover(e) {
    if (node.noSelect || node.path === current || !e.dataTransfer?.types?.includes(mailDragType)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = e.ctrlKey || e.metaKey ? 'copy' : 'move'
    over = true
  }

  function drop(e) {
    over = false
    const raw = e.dataTransfer?.getData(mailDragType)
    if (!raw) return
    e.preventDefault()
    try {
      ondropmails?.(node.path, JSON.parse(raw), e.ctrlKey || e.metaKey)
    } catch {
      // fremde Daten: nichts tun
    }
  }
</script>

<div class="node">
  <button
    class="item"
    class:here={node.path === current}
    class:over
    class:muted={node.noSelect}
    style:padding-left={12 + depth * 14 + 'px'}
    onclick={() => !node.noSelect && onpick?.(node.path)}
    oncontextmenu={(e) => oncontext?.(e, node)}
    use:longpress={() => oncontext?.(null, node)}
    ondragover={dragover}
    ondragleave={() => (over = false)}
    ondrop={drop}
    title={node.path}
  >
    {#if node.children.length}
      <span class="tw" role="presentation" onclick={(e) => { e.stopPropagation(); open = !open }}><Icon name={open ? 'chevron-down' : 'chevron-right'} size={14} /></span>
    {:else}
      <span class="tw"></span>
    {/if}
    <Icon name={icons[node.special] || 'folder'} size={17} />
    <span class="name" class:unread={node.unseen > 0}>{label}</span>
    {#if node.unseen > 0}<span class="count">{node.unseen}</span>{/if}
  </button>
  {#if open}
    {#each node.children as c (c.path)}
      <Self node={c} depth={depth + 1} {current} {onpick} {ondropmails} {oncontext} />
    {/each}
  {/if}
</div>

<style>
  .item {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 100%;
    padding: 6px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .item.over {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }

  .item.muted {
    color: var(--text-dim);
    cursor: default;
  }

  .tw {
    display: inline-flex;
    width: 14px;
    flex: none;
    color: var(--text-dim);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .name.unread {
    font-weight: 700;
  }

  .count {
    color: var(--accent);
    font-size: 0.8rem;
    font-weight: 600;
  }
</style>
