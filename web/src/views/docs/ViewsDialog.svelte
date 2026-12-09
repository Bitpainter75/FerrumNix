<script>
  // Gespeicherte Ansichten verwalten: Reihenfolge (Ziehen mit der Maus, Knöpfe für Finger),
  // in der linken Leiste zeigen ja oder nein, umbenennen, löschen.
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { docData, reloadViews } from '../../lib/docstore.svelte.js'
  import { orderViews, updateView, deleteView, moveView } from '../../lib/docviews.js'

  // inline: als Inhalt der Seite "Ansichten" unter Verwalten.
  let { onclose, inline = false } = $props()

  // Eigene Kopie der Liste, nachgeführt, sobald die Ansichten (neu) geladen sind.
  let list = $state([])
  $effect(() => {
    list = docData.views.map((v) => ({ ...v }))
  })
  let error = $state('')
  let dragIndex = $state(-1)

  async function persistOrder(next) {
    list = next
    try {
      await orderViews(next.map((v) => v.id))
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function toggleSidebar(v) {
    try {
      await updateView(v.id, { showInSidebar: !v.showInSidebar })
      v.showInSidebar = !v.showInSidebar
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function rename(v) {
    const name = await askText(t('docviews.name'), v.name)
    if (!name?.trim()) return
    try {
      await updateView(v.id, { name: name.trim() })
      v.name = name.trim()
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(v) {
    if (!(await askConfirm(t('docviews.confirmDelete', { name: v.name })))) return
    try {
      await deleteView(v.id)
      list = list.filter((x) => x.id !== v.id)
      await reloadViews()
    } catch (err) {
      error = errorText(err)
    }
  }

  function drop(i) {
    if (dragIndex < 0 || dragIndex === i) return
    const next = [...list]
    const [moved] = next.splice(dragIndex, 1)
    next.splice(i, 0, moved)
    dragIndex = -1
    persistOrder(next)
  }

  // Kontextmenü einer Ansicht (Rechtsklick, auf dem Handy langes Drücken) mit Schalter und
  // Knöpfen der Zeile.
  let ctx = $state(null)
  function viewMenu(e, v, i) {
    if (e) e.preventDefault()
    const items = [
      { icon: v.showInSidebar ? 'check-square' : 'sidebar', label: t('docviews.inSidebar'), action: () => toggleSidebar(v) },
      { icon: 'chevron-up', label: t('docviews.up'), disabled: i === 0, action: () => persistOrder(moveView(list, i, -1)) },
      { icon: 'chevron-down', label: t('docviews.down'), disabled: i === list.length - 1, action: () => persistOrder(moveView(list, i, 1)) },
      { icon: 'edit', label: t('docviews.rename'), action: () => rename(v) },
      { divider: true },
      { icon: 'trash', label: t('docviews.delete'), danger: true, action: () => remove(v) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : v.name, items }
  }
</script>

<Dialog title={t('docviews.manage')} {onclose} {inline}>
  {#if error}<p class="error">{error}</p>{/if}
  {#if list.length === 0}<p class="dim">{t('docviews.none')}</p>{/if}
  <ul class="views">
    {#each list as v, i (v.id)}
      <li
        draggable="true"
        class:dragging={dragIndex === i}
        ondragstart={() => (dragIndex = i)}
        ondragend={() => (dragIndex = -1)}
        ondragover={(e) => e.preventDefault()}
        ondrop={(e) => { e.preventDefault(); drop(i) }}
        oncontextmenu={(e) => viewMenu(e, v, i)}
        use:longpress={() => viewMenu(null, v, i)}
      >
        <span class="grip"><Icon name="grip" size={16} /></span>
        <span class="name">{v.name}</span>
        <label class="side" title={t('docviews.inSidebar')}>
          <input type="checkbox" checked={v.showInSidebar} onchange={() => toggleSidebar(v)} />
          <span>{t('docviews.inSidebar')}</span>
        </label>
        <button class="icon" disabled={i === 0} onclick={() => persistOrder(moveView(list, i, -1))} title={t('docviews.up')}><Icon name="chevron-up" size={16} /></button>
        <button class="icon" disabled={i === list.length - 1} onclick={() => persistOrder(moveView(list, i, 1))} title={t('docviews.down')}><Icon name="chevron-down" size={16} /></button>
        <button class="icon" onclick={() => rename(v)} title={t('docviews.rename')}><Icon name="edit" size={16} /></button>
        <button class="icon" onclick={() => remove(v)} title={t('docviews.delete')}><Icon name="trash" size={16} /></button>
      </li>
    {/each}
  </ul>
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</Dialog>

<style>
  .views {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 4px;
    border-bottom: 1px solid var(--border);
  }

  li.dragging {
    opacity: 0.5;
  }

  .grip {
    display: inline-flex;
    color: var(--text-dim);
    cursor: grab;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .side {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin: 0;
    font-size: 0.82rem;
  }

  .icon {
    display: inline-flex;
    padding: 5px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .icon:disabled {
    opacity: 0.3;
  }

  @media (max-width: 520px) {
    .side span {
      display: none;
    }
  }
</style>
