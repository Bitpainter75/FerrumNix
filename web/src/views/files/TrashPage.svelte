<script>
  import { instance } from '../../lib/instance.svelte.js'
  // Papierkorb als Seite der Ablage: alle Bereiche (/m/files/trash) oder einer (?area=). Einträge
  // wiederherstellen oder endgültig löschen, einzeln oder über die Auswahl; nach der eingestellten
  // Zahl von Tagen leert er sich von selbst. Die Werkzeuge in der Leiste (Bereich, Aktualisieren,
  // Leeren) stehen in Files.svelte und rufen load() bzw. emptyAll() auf.
  import Icon from '../Icon.svelte'
  import SelectionBar from '../SelectionBar.svelte'
  import { get, post } from '../../lib/api.js'
  import { runFileOp } from '../../lib/progress.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { baseName, parentPath } from '../../lib/files.js'
  import { setHeaderActions } from '../../lib/headerbar.svelte.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'

  // area: der Bereich ({id, ...}) oder null für alle Bereiche zusammen; areas alle sichtbaren
  // Bereiche (Namen der Einträge); areaLabel(a) der Name eines Bereichs für die Anzeige; onchange nach
  // Wiederherstellen (Ordnerbaum neu); ongo(area, path) öffnet den Ordner eines Eintrags;
  // count wird mit der Zahl der Einträge gefüllt (für "Papierkorb leeren").
  let { area = null, areas = [], areaLabel, onchange, ongo, count = $bindable(0) } = $props()

  let items = $state(null)
  let error = $state('')
  let notice = $state('')
  let selected = $state(new Set())
  let busy = $state(false)

  export async function load() {
    try {
      items = await get(area ? `/m/files/trash?area=${area.id}` : '/m/files/trash?all=1')
      error = ''
    } catch (err) {
      error = errorText(err)
      items = []
    }
    const ids = new Set(items.map((it) => it.id))
    selected = new Set([...selected].filter((id) => ids.has(id)))
  }

  // Neu laden, sobald ein anderer Bereich gewählt ist.
  $effect(() => {
    area?.id
    items = null
    selected = new Set()
    notice = ''
    load()
  })

  $effect(() => {
    count = items?.length ?? 0
  })

  // Einträge nacheinander wiederherstellen; belegte Namen bekommen "Name (2)" wie bisher.
  async function restore(list) {
    busy = true
    const skipped = []
    try {
      for (const it of list) {
        const res = await post(`/m/files/trash/${it.id}/restore`)
        // Rechte und Freigabelinks kommen mit zurück; eine veröffentlichte Seite nur, wenn ihre
        // Adresse noch frei ist.
        if (res?.sitesSkipped?.length) skipped.push(...res.sitesSkipped)
      }
      notice = skipped.length ? t('files.restoreSitesSkipped', { slugs: skipped.join(', ') }) : t('files.trashRestored', { n: list.length })
      error = ''
    } catch (err) {
      error = errorText(err)
    }
    busy = false
    await load()
    onchange?.()
  }

  async function removeList(list, confirmText) {
    if (!(await askConfirm(confirmText, { danger: true }))) return
    busy = true
    // Ein Auftrag für alle Einträge; dauert er, zeigt die Statusanzeige den Fortschritt und die
    // Fehler (progress.svelte.js).
    try {
      const res = await runFileOp('/m/files/trash/delete', { ids: list.map((it) => it.id) })
      notice = ''
      error = res?.errors?.length && !res.inCard ? t('files.someFailed', { n: res.errors.length }) : ''
    } catch (err) {
      error = errorText(err)
    }
    busy = false
    await load()
  }

  function remove(list) {
    const text = list.length === 1 ? t('files.deleteForeverConfirm', { name: list[0].origPath }) : t('files.trashDeleteConfirm', { n: list.length })
    return removeList(list, text)
  }

  // Papierkorb leeren: alle Einträge, die das Konto sieht (der Server zeigt nur, was es am
  // ursprünglichen Ort schreiben durfte).
  export function emptyAll() {
    if (!items?.length) return
    return removeList(items, area ? t('files.trashEmptyConfirm', { n: items.length, area: areaLabel(area) }) : t('files.trashEmptyAllConfirm', { n: items.length }))
  }

  let selectedItems = $derived((items || []).filter((it) => selected.has(it.id)))
  let allSelected = $derived(!!items?.length && selected.size === items.length)

  // Pfeiltasten (lib/listnav.js): wählen nur die Zeile unter dem Zeiger, Umschalt einen Bereich;
  // Strg bewegt nur den Fokus, Enter schaltet die Zeile um wie ein Klick.
  const nav = {
    activate: (el) => (selected = new Set([Number(el.dataset.nav)])),
    range: (a, el, els) => (selected = new Set(rangeOf(els, a, el).map((x) => Number(x.dataset.nav)))),
  }

  function toggle(it) {
    const next = new Set(selected)
    if (next.has(it.id)) next.delete(it.id)
    else next.add(it.id)
    selected = next
  }

  function toggleAll() {
    selected = allSelected ? new Set() : new Set(items.map((it) => it.id))
  }

  $effect(() => {
    setHeaderActions('trash', selected.size > 0 ? selActions : null)
    return () => setHeaderActions('trash', null)
  })

  // Kontextmenü (Rechtsklick, auf dem Handy langes Drücken) mit den Aktionen von Zeile und
  // Auswahlleiste. Ein nicht gewählter Eintrag wird zuvor allein gewählt, langes Drücken ergänzt
  // die Auswahl.
  let ctx = $state(null)
  function itemMenu(e, it) {
    if (e) {
      e.preventDefault()
      if (!selected.has(it.id)) selected = new Set([it.id])
    } else if (!selected.has(it.id)) selected = new Set([...selected, it.id])
    const list = (items || []).filter((x) => selected.has(x.id))
    const one = list.length <= 1
    const entries = []
    if (one) {
      entries.push({ icon: 'folder', label: t('files.trashShowPlace'), action: () => ongo?.(it.area, parentPath(it.origPath)) })
      entries.push({ divider: true })
    }
    entries.push({ icon: 'restore', label: t('files.restore'), disabled: busy, action: () => restore(list) })
    entries.push({ divider: true })
    entries.push({ icon: 'trash', label: t('files.deleteForever'), danger: true, disabled: busy, action: () => remove(list) })
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : one ? baseName(it.origPath) : t('files.selected', { n: list.length }), items: entries }
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
  const place = (it) => {
    const p = parentPath(it.origPath)
    return areaLabel(areas.find((a) => a.id === it.area) ?? area) + (p ? ' / ' + p : '')
  }
</script>

{#snippet selActions()}
  <SelectionBar label={t('files.selected', { n: selected.size })} onclear={() => (selected = new Set())}>
    <button data-prio="1" disabled={busy} title={t('files.restore')} onclick={() => restore(selectedItems)}><Icon name="restore" size={16} /><span class="lbl">{t('files.restore')}</span></button>
    <button data-prio="2" class="danger" disabled={busy} title={t('files.deleteForever')} onclick={() => remove(selectedItems)}><Icon name="trash" size={16} /><span class="lbl">{t('files.deleteForever')}</span></button>
    <button data-prio="3" title={t('select.all')} onclick={toggleAll}><Icon name="check-square" size={16} /><span class="lbl">{allSelected ? t('select.none') : t('select.all')}</span></button>
  </SelectionBar>
{/snippet}

<div class="trash">
  <p class="dim hint">{t('files.trashHint', { n: instance.trashDays || 30 })}</p>
  {#if error}<p class="error">{error}</p>{/if}
  {#if notice}<p class="notice">{notice}</p>{/if}

  {#if items && items.length === 0}
    <div class="empty dim">
      <Icon name="trash" size={44} />
      <p>{t('files.trashEmpty')}</p>
    </div>
  {:else if items}
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th class="sel"><input type="checkbox" checked={allSelected} aria-label={t('select.all')} onchange={toggleAll} /></th>
            <th>{t('files.name')}</th>
            <th class="desk">{t('files.trashOrigin')}</th>
            <th class="desk">{t('files.trashDeletedAt')}</th>
            <th class="desk num">{t('files.size')}</th>
            <th class="act"></th>
          </tr>
        </thead>
        <tbody use:listnav={nav}>
          {#each items as it (it.id)}
            <tr class:on={selected.has(it.id)} data-nav={it.id} onclick={() => toggle(it)} oncontextmenu={(e) => itemMenu(e, it)} use:longpress={() => itemMenu(null, it)}>
              <td class="sel"><input type="checkbox" checked={selected.has(it.id)} aria-label={t('select.item', { name: baseName(it.origPath) })} onclick={(e) => e.stopPropagation()} onchange={() => toggle(it)} /></td>
              <td>
                <div class="name">
                  <Icon name={it.isDir ? 'folder' : 'file'} size={18} />
                  <span class="text">
                    <span class="title">{baseName(it.origPath)}</span>
                    <span class="dim small phone">{place(it)}</span>
                    <span class="dim small phone">{when(it.deletedAt)}{it.deletedBy ? ', ' + it.deletedBy : ''}, {formatBytes(it.size)}</span>
                  </span>
                </div>
              </td>
              <td class="desk">
                <button class="link" title={t('files.trashShowPlace')} onclick={(e) => { e.stopPropagation(); ongo?.(it.area, parentPath(it.origPath)) }}>{place(it)}</button>
              </td>
              <td class="desk nowrap">{when(it.deletedAt)}{#if it.deletedBy}<span class="dim small by">{it.deletedBy}</span>{/if}</td>
              <td class="desk num nowrap">{formatBytes(it.size)}</td>
              <td class="act nowrap">
                <button disabled={busy} title={t('files.restore')} aria-label={t('files.restore')} onclick={(e) => { e.stopPropagation(); restore([it]) }}><Icon name="restore" size={18} /></button>
                <button disabled={busy} title={t('files.deleteForever')} aria-label={t('files.deleteForever')} onclick={(e) => { e.stopPropagation(); remove([it]) }}><Icon name="trash" size={18} /></button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .hint {
    margin: 4px 4px 12px;
  }

  .notice {
    padding: 8px 12px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 80px 16px;
    text-align: center;
  }

  .table-wrap {
    overflow-x: auto;
  }

  table {
    width: 100%;
    border-collapse: collapse;
  }

  th {
    text-align: left;
    font-weight: 600;
    font-size: 0.82rem;
    color: var(--text-dim);
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }

  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  tbody tr {
    cursor: pointer;
  }

  tbody tr:hover {
    background: var(--surface-2);
  }

  tbody tr.on {
    background: var(--accent-soft);
  }

  .sel {
    width: 32px;
  }

  .name {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }

  .name :global(svg) {
    flex: none;
    color: var(--text-dim);
  }

  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .title {
    word-break: break-word;
  }

  .link {
    border: none;
    background: none;
    font: inherit;
    color: var(--text-dim);
    text-align: left;
    word-break: break-word;
    padding: 0;
  }

  .link:hover {
    color: var(--accent);
    text-decoration: underline;
  }

  .by {
    margin-left: 6px;
  }

  .num {
    text-align: right;
  }

  .nowrap {
    white-space: nowrap;
  }

  .act {
    width: 1%;
    text-align: right;
  }

  .act button {
    padding: 6px 8px;
  }

  .small {
    font-size: 0.8rem;
  }

  .phone {
    display: none;
  }

  @media (max-width: 900px) {
    .desk {
      display: none;
    }

    .phone {
      display: block;
    }
  }
</style>
