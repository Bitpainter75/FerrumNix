<script>
  // Seite "Musikordner" bzw. "Bücherordner": welche Ordner der Ablage eine Bibliothek einliest
  // (mit Unterordnern). Laden und Speichern kommen als Props, Vorgabe sind die Musikordner.
  // Hinzufügen über die Ordnerwahl der Ablage, Entfernen je Eintrag; jede Änderung wird gleich
  // gespeichert. Ordner, die es nicht mehr gibt oder die nicht lesbar sind, bleiben mit Hinweis.
  // Darunter die Ordner, die ein Administrator zugewiesen hat: nicht entfernbar, aber je Konto
  // ein- und ausblendbar; ohne Leserecht zählen sie nicht.
  // Administratoren verwalten hier zusätzlich die Zuweisungen dieser Art (kind): alle Zuweisungen
  // mit Zielen und Hinweisen, "Für wen" ändern, entfernen, neuen Ordner zuweisen; ein eigener
  // Ordner lässt sich mit einem Knopf direkt zuweisen.
  import { onMount } from 'svelte'
  import PageBar from '../PageBar.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import LibraryTargetsDialog from './LibraryTargetsDialog.svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { get } from '../../lib/api.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { getRoots, putRoots, rootLabel, addRoot } from '../../lib/music.js'
  import {
    hiddenIds,
    listLibRoots,
    createLibRoot,
    updateLibRoot,
    deleteLibRoot,
    targetsOf,
    rootState,
    assignmentAt,
  } from '../../lib/libroots.js'

  let {
    onchange,
    load = getRoots,
    store = putRoots,
    kind = 'music',
    isAdmin = false,
    title = t('roots.title'),
    hint = t('roots.hint'),
    none = t('roots.none'),
  } = $props()

  let roots = $state([])
  let assigned = $state([])
  let areas = $state([])
  // picking: '' zu, 'own' eigener Ordner, 'assign' Ordner zuweisen (nur Administratoren)
  let picking = $state('')
  let error = $state('')
  let loaded = $state(false)

  // Verwaltung (nur Administratoren): alle Zuweisungen dieser Art, Konten und Gruppen für die
  // Ziele. admin bleibt null, wenn sie nicht geladen werden konnte; dann gilt die Ansicht der Konten.
  let admin = $state(null)
  let users = $state([])
  let groups = $state([])
  // editing: {id?, area, path, label, targets}
  let editing = $state(null)

  onMount(async () => {
    try {
      const [r, a] = await Promise.all([load(), get('/m/files/areas')])
      roots = r.roots || []
      assigned = r.assigned || []
      areas = a || []
    } catch (err) {
      error = errorText(err)
    } finally {
      loaded = true
    }
    if (isAdmin) {
      try {
        ;[users, groups] = await Promise.all([get('/m/accounts/users'), get('/m/accounts/groups')])
        await loadAdmin()
      } catch (err) {
        error = errorText(err)
      }
    }
  })

  async function loadAdmin() {
    admin = (await listLibRoots(kind)).roots || []
  }

  // reload holt nach einer Änderung an den Zuweisungen beide Listen neu.
  async function reload() {
    await loadAdmin()
    const r = await load()
    roots = r.roots || []
    assigned = r.assigned || []
    onchange?.(roots, assigned)
  }

  // save speichert die eigenen Ordner und, wenn übergeben, die Ausblendungen.
  async function save(next, hidden) {
    error = ''
    try {
      const res = await store(next, hidden)
      roots = res.roots || []
      assigned = res.assigned || []
      onchange?.(roots, assigned)
    } catch (err) {
      error = errorText(err)
    }
  }

  function setShown(id, shown) {
    const hidden = hiddenIds(assigned).filter((x) => x !== id)
    save(roots, shown ? hidden : [...hidden, id])
  }

  function chosen(area, path) {
    const mode = picking
    picking = ''
    if (mode === 'assign') {
      const found = assignmentAt(admin, area, path)
      if (found) edit(found)
      else editing = { area, path: path || '', label: rootLabel({ area, path }, areas), targets: { all: true, groups: [], users: [] } }
      return
    }
    save(addRoot(roots, area, path))
  }

  // assignOwn: einen eigenen Ordner zuweisen bzw. die vorhandene Zuweisung bearbeiten.
  function assignOwn(r) {
    const found = assignmentAt(admin, r.area, r.path)
    if (found) edit(found)
    else editing = { area: r.area, path: r.path || '', label: rootLabel(r, areas), targets: { all: true, groups: [], users: [] } }
  }

  function edit(r) {
    editing = { id: r.id, area: r.area, path: r.path, label: rootLabel(r, areas), targets: targetsOf(r) }
  }

  async function saveTargets(targets) {
    if (editing.id) await updateLibRoot(editing.id, targets)
    else await createLibRoot(kind, editing.area, editing.path, targets)
    editing = null
    error = ''
    try {
      await reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(r) {
    if (!(await askConfirm(t('libroots.confirmRemove', { name: rootLabel(r, areas) })))) return
    error = ''
    try {
      await deleteLibRoot(r.id)
      await reload()
    } catch (err) {
      error = errorText(err)
    }
  }

  function names(list) {
    return list.map((p) => p.name).join(', ')
  }

  function targetText(r) {
    const parts = []
    if (r.all) parts.push(t('libroots.allUsers'))
    if (r.groups.length) parts.push(t('libroots.groupsList', { names: names(r.groups) }))
    if (r.users.length) parts.push(t('libroots.usersList', { names: names(r.users) }))
    return parts.join('; ')
  }

  // Für Administratoren: gilt eine Zuweisung auch für das eigene Konto, steht sie in assigned.
  const mine = (id) => assigned.find((a) => a.id === id)

  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  function showMenu(e, title, items) {
    e?.preventDefault?.()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title, items }
  }

  // Schalter "Anzeigen" als Menüeintrag: Kästchen gesetzt oder leer wie in der Zeile.
  function showItem(id, hidden) {
    return { icon: hidden ? 'box' : 'check-square', label: t('libroots.show'), action: () => setShown(id, hidden) }
  }

  // Kontextmenü eines eigenen Ordners: zuweisen (nur Administratoren) und entfernen.
  function ownMenu(e, r, i) {
    const items = []
    if (admin) {
      const shared = assignmentAt(admin, r.area, r.path)
      items.push({ icon: 'users', label: shared ? t('libroots.targets') : t('libroots.assignOwn'), action: () => assignOwn(r) }, { divider: true })
    }
    items.push({ icon: 'close', label: t('roots.remove'), danger: true, action: () => save(roots.filter((_, j) => j !== i)) })
    showMenu(e, rootLabel(r, areas), items)
  }

  // Kontextmenü einer Zuweisung in der Verwaltung: Ziele, Anzeigen (gilt sie für das eigene
  // Konto) und entfernen.
  function adminMenu(e, r) {
    const own = mine(r.id)
    const items = [{ icon: 'users', label: t('libroots.targets'), action: () => edit(r) }]
    if (own) items.push(showItem(r.id, own.hidden))
    items.push({ divider: true }, { icon: 'trash', label: t('libroots.remove'), danger: true, action: () => remove(r) })
    showMenu(e, rootLabel(r, areas), items)
  }
</script>

<PageBar icon="folder" {title} newLabel={t('roots.add')} onnew={areas.length ? () => (picking = 'own') : null}>
  {#snippet tools()}
    {#if admin}
      <button class="tool-trigger" disabled={!areas.length} onclick={() => (picking = 'assign')} title={t('libroots.add')}><Icon name="users" size={18} /><span class="lbl">{t('libroots.add')}</span></button>
    {/if}
  {/snippet}
</PageBar>

<div class="page">
  <p class="dim small">{hint}</p>
  {#if loaded && !roots.length && !assigned.length && !admin?.length}<p class="dim">{none}</p>{/if}
  <ul class="roots">
    {#each roots as r, i (r.area + ':' + r.path)}
      {@const shared = admin ? assignmentAt(admin, r.area, r.path) : null}
      <li class:bad={!r.ok} oncontextmenu={(e) => ownMenu(e, r, i)} use:longpress={() => ownMenu(null, r, i)}>
        <Icon name="folder" size={16} />
        <span class="grow">
          {rootLabel(r, areas)}
          {#if !r.ok}<span class="small warn">{' '}{t('roots.missing')}</span>{/if}
          {#if shared}<span class="small dim">{' '}{t('libroots.isAssigned')}</span>{/if}
        </span>
        {#if admin}
          <button
            class="ib"
            title={shared ? t('libroots.targets') : t('libroots.assignOwn')}
            aria-label={shared ? t('libroots.targets') : t('libroots.assignOwn')}
            onclick={() => assignOwn(r)}><Icon name="users" size={14} /></button>
        {/if}
        <button class="ib" title={t('roots.remove')} aria-label={t('roots.remove')} onclick={() => save(roots.filter((_, j) => j !== i))}><Icon name="close" size={14} /></button>
      </li>
    {/each}
  </ul>

  {#if admin}
    <h3 class="sub">{t('libroots.adminTitle')}</h3>
    <p class="dim small">{t('libroots.dialogHint')}</p>
    {#if !admin.length}<p class="dim small">{t('libroots.none')}</p>{/if}
    <ul class="roots">
      {#each admin as r (r.id)}
        {@const st = rootState(r)}
        {@const own = mine(r.id)}
        <li class="assign" class:off={own?.hidden} oncontextmenu={(e) => adminMenu(e, r)} use:longpress={() => adminMenu(null, r)}>
          <div class="line">
            <Icon name="folder" size={16} />
            <span class="grow">{rootLabel(r, areas)}</span>
            {#if own}
              <label class="show" title={t('libroots.showHint')}>
                <input type="checkbox" checked={!own.hidden} onchange={(e) => setShown(r.id, e.currentTarget.checked)} />
                {t('libroots.show')}
              </label>
            {/if}
          </div>
          <div class="detail">
            <div class="small dim">{targetText(r) || t('libroots.nobody')}</div>
            {#if st === 'folder'}
              <div class="small warn">{t('libroots.folderMissing')}</div>
            {:else if st === 'none' && targetText(r)}
              <div class="small warn">{t('libroots.nobody')}</div>
            {:else if st === 'rights'}
              <div class="small warn">{t('libroots.missingRights', { n: r.missing.length, total: r.accounts })}: {names(r.missing)}</div>
            {:else if st === 'ok'}
              <div class="small ok">{t('libroots.allCanRead', { n: r.accounts })}</div>
            {/if}
            <div class="acts">
              <button onclick={() => edit(r)}><Icon name="users" size={14} /> {t('libroots.targets')}</button>
              <button class="danger" onclick={() => remove(r)}>{t('libroots.remove')}</button>
            </div>
          </div>
        </li>
      {/each}
    </ul>
  {:else if assigned.length}
    <h3 class="sub">{t('libroots.assignedTitle')}</h3>
    <p class="dim small">{t('libroots.assignedHint')}</p>
    <ul class="roots">
      {#each assigned as a (a.id)}
        <li class:bad={!a.ok} class:off={a.hidden} oncontextmenu={(e) => showMenu(e, rootLabel(a, areas), [showItem(a.id, a.hidden)])} use:longpress={() => showMenu(null, rootLabel(a, areas), [showItem(a.id, a.hidden)])}>
          <Icon name="folder" size={16} />
          <span class="grow">
            {rootLabel(a, areas)}
            <span class="small dim">{' '}{t('libroots.byAdmin')}</span>
            {#if !a.ok}<span class="small warn">{' '}{t('libroots.noRight')}</span>{/if}
          </span>
          <label class="show">
            <input type="checkbox" checked={!a.hidden} onchange={(e) => setShown(a.id, e.currentTarget.checked)} />
            {t('libroots.show')}
          </label>
        </li>
      {/each}
    </ul>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}
  <div class="btns">
    <button disabled={!areas.length} onclick={() => (picking = 'own')}><Icon name="plus" size={14} /> {t('roots.add')}</button>
    {#if admin}
      <button disabled={!areas.length} onclick={() => (picking = 'assign')}><Icon name="users" size={14} /> {t('libroots.add')}</button>
    {/if}
  </div>
</div>

{#if picking}
  <MoveDialog
    {areas}
    startArea={picking === 'assign' ? areas.find((a) => a.kind !== 'personal')?.id || areas[0]?.id : areas.find((a) => a.own)?.id || areas[0]?.id}
    startPath=""
    title={picking === 'assign' ? t('libroots.add') : t('roots.add')}
    confirmLabel={t('roots.choose')}
    minLevel={1}
    onconfirm={chosen}
    onclose={() => (picking = '')}
  />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editing}
  <LibraryTargetsDialog label={editing.label} initial={editing.targets} {users} {groups} onsave={saveTargets} onclose={() => (editing = null)} />
{/if}

<style>
  .page {
    max-width: 860px;
  }

  .roots {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin: 10px 0;
    padding: 0;
    list-style: none;
  }

  .roots li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 6px;
    background: var(--surface-2);
  }

  .roots li.assign {
    flex-direction: column;
    align-items: stretch;
    gap: 2px;
    padding: 8px;
  }

  .line {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .detail {
    padding-left: 24px;
  }

  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }

  .acts button {
    padding: 4px 10px;
    font-size: 0.85rem;
  }

  .roots li.bad,
  .roots li.off {
    opacity: 0.75;
  }

  .sub {
    margin: 16px 0 4px;
    font-size: 1rem;
  }

  .show {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    white-space: nowrap;
  }

  .show input {
    width: auto;
    margin: 0;
  }

  .small {
    font-size: 0.85rem;
  }

  .detail .small {
    margin-top: 2px;
  }

  .warn {
    color: var(--danger);
  }

  .ok {
    color: var(--ok);
  }

  .danger:hover:not(:disabled) {
    border-color: var(--danger);
    color: var(--danger);
  }

  .grow {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .btns {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
</style>
