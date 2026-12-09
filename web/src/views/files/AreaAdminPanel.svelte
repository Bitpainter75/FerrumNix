<script>
  // Inhalt der Bereichsverwaltung, nur für Administratoren: gemeinsame Bereiche anlegen, Ordner
  // des Servers einbinden, umbenennen, entfernen, neu einlesen, Zugriff auf die Wurzel eines
  // Bereichs vergeben. Dazu verwaiste Ordner: persönliche Ordner früher gelöschter Konten, die
  // als gemeinsamer Bereich übernommen oder gelöscht werden. Inhalt der Seite "Bereiche" der
  // Einstellungen (/m/areas, AreasPage.svelte); Hinweis und Werkzeuge stehen dort in der Leiste. Mit page zeigt der
  // Baustein Hinweis und "Alles neu einlesen" selbst.
  import { onMount } from 'svelte'
  import AclDialog from './AclDialog.svelte'
  import ServerFolderDialog from '../ServerFolderDialog.svelte'
  import { startPathFor } from '../../lib/serverfs.js'
  import Icon from '../Icon.svelte'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'
  import { get, api, post } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { formatBytes } from '../../lib/format.js'
  import { accessSummary, areaHasAccess } from '../../lib/areas.js'

  let { onchange, page = false } = $props()

  // Rechte für die Wurzel eines Bereichs: gelten für den ganzen Bereich und alle Unterordner.
  let aclArea = $state(null)
  let areas = $state([])
  let access = $state({})
  let error = $state('')
  let info = $state('')
  let name = $state('')
  let kind = $state('shared')
  let root = $state('')
  let orphans = $state([])
  let serverPick = $state(false)

  // Serverordner gewählt: Pfad übernehmen, ein leerer Name wird der Ordnername.
  function serverPicked(abs) {
    serverPick = false
    root = abs
    if (!name.trim()) name = abs.split('/').filter(Boolean).at(-1) || ''
  }

  const levelNames = () => ({ 1: t('files.levelRead'), 2: t('files.levelWrite'), 3: t('files.levelManage') })

  export async function load() {
    try {
      ;[areas, orphans] = await Promise.all([get('/m/files/admin/areas'), get('/m/files/admin/orphans')])
    } catch (err) {
      error = errorText(err)
    }
    loadAccess()
  }
  onMount(load)

  // Wer heute Zugriff hat: Rechte an der Wurzel je Bereich über GET /acl. Fehler lassen die
  // Angabe nur weg.
  async function loadAccess() {
    const next = {}
    await Promise.all(
      areas.filter(areaHasAccess).map(async (a) => {
        try {
          const q = new URLSearchParams({ area: String(a.id), path: '' })
          next[a.id] = accessSummary((await get(`/m/files/acl?${q}`)).entries)
        } catch {
          // ohne Angabe
        }
      }),
    )
    access = next
  }

  async function create(e) {
    e.preventDefault()
    error = ''
    try {
      await post('/m/files/admin/areas', kind === 'mount' ? { name, kind, root } : { name, kind })
      name = ''
      root = ''
      await load()
      onchange?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function rename(a) {
    const n = await askText(t('files.newName'), a.name)
    if (!n || n === a.name) return
    try {
      await post(`/m/files/admin/areas/${a.id}/rename`, { name: n })
      await load()
      onchange?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(a) {
    if (!(await askConfirm(t('files.areaDeleteConfirm', { name: a.name }), { danger: true }))) return
    try {
      await api('DELETE', `/m/files/admin/areas/${a.id}`)
      await load()
      onchange?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function adopt(o) {
    try {
      await post('/m/files/admin/orphans/adopt', { name: o.name })
      await load()
      onchange?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeOrphan(o) {
    // Endgültig: zur Bestätigung den Ordnernamen eintippen lassen.
    const typed = await askText(t('files.orphanDeleteConfirm', { name: o.name }))
    if (typed === null) return
    if (typed.trim() !== o.name) {
      error = t('files.orphanDeleteMismatch')
      return
    }
    try {
      await post('/m/files/admin/orphans/delete', { name: o.name })
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  export async function rescan() {
    try {
      await post('/m/files/admin/rescan')
      info = t('files.rescanStarted')
    } catch (err) {
      error = errorText(err)
    }
  }

  function closeAcl() {
    aclArea = null
    loadAccess()
  }

  // Kontextmenüs (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen wie die Knöpfe
  // eines Bereichs bzw. eines verwaisten Ordners. Bereiche ohne Knöpfe (persönliche) ohne Menü.
  let ctx = $state(null)
  function showMenu(e, title, items) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title, items }
  }

  function areaMenu(e, a) {
    if (!areaHasAccess(a)) return
    showMenu(e, a.name, [
      { icon: 'lock', label: t('files.areaAccess'), action: () => (aclArea = a) },
      { icon: 'edit', label: t('files.rename'), action: () => rename(a) },
      { divider: true },
      { icon: 'trash', label: t('files.areaDelete'), danger: true, action: () => remove(a) },
    ])
  }

  function orphanMenu(e, o) {
    showMenu(e, o.name, [
      { icon: 'folder-plus', label: t('files.orphanAdopt'), action: () => adopt(o) },
      { divider: true },
      { icon: 'trash', label: t('files.orphanDelete'), danger: true, action: () => removeOrphan(o) },
    ])
  }

  function summaryText(s) {
    if (!s) return ''
    if (!s.count) return t('files.areaAccessAdmins')
    return s.items.map((i) => `${i.name} (${levelNames()[i.level] || i.level})`).join(', ')
  }
</script>

{#if page}
  <div class="head">
    <p class="dim small">{t('files.areasHint')}</p>
    <button onclick={rescan}><Icon name="refresh" size={16} /> {t('files.rescan')}</button>
  </div>
{/if}
{#if error}<p class="error">{error}</p>{/if}
{#if info}<p class="dim">{info}</p>{/if}
{#each areas as a (a.id)}
  <div class="row" role="group" oncontextmenu={(e) => areaMenu(e, a)} use:longpress={() => areaMenu(null, a)}>
    <Icon name={a.kind === 'mount' ? 'server' : a.kind === 'personal' ? 'lock' : 'folder'} size={18} />
    <div class="info">
      <span>{a.name}</span>
      <span class="dim small">{t('files.kind.' + a.kind)} {a.path}</span>
      {#if areaHasAccess(a) && access[a.id]}
        <span class="small access" title={summaryText(access[a.id])}>
          <Icon name="users" size={14} />
          {summaryText(access[a.id])}
        </span>
      {/if}
    </div>
    {#if areaHasAccess(a)}
      <div class="actions">
        <button title={t('files.areaRights')} onclick={() => (aclArea = a)}><Icon name="lock" size={18} /><span class="label">{t('files.areaAccess')}</span></button>
        <button title={t('files.rename')} aria-label={t('files.rename')} onclick={() => rename(a)}><Icon name="edit" size={18} /></button>
        <button title={t('files.areaDelete')} aria-label={t('files.areaDelete')} onclick={() => remove(a)}><Icon name="trash" size={18} /></button>
      </div>
    {/if}
  </div>
{/each}

{#if orphans.length}
  <h3 class="orphans">{t('files.orphans')}</h3>
  <p class="dim small">{t('files.orphansHint')}</p>
  {#each orphans as o (o.name)}
    <div class="row" role="group" oncontextmenu={(e) => orphanMenu(e, o)} use:longpress={() => orphanMenu(null, o)}>
      <Icon name="folder" size={18} />
      <div class="info">
        <span>{o.name}</span>
        <span class="dim small">{t('files.orphanStats', { n: o.files, size: formatBytes(o.size) })}</span>
      </div>
      <div class="actions">
        <button onclick={() => adopt(o)}>{t('files.orphanAdopt')}</button>
        <button class="danger-text" title={t('files.orphanDelete')} aria-label={t('files.orphanDelete')} onclick={() => removeOrphan(o)}><Icon name="trash" size={18} /></button>
      </div>
    </div>
  {/each}
{/if}

<form class="create" onsubmit={create}>
  <h3>{t('files.areaNew')}</h3>
  <div class="kinds">
    <label class="radio"><input type="radio" bind:group={kind} value="shared" />{t('files.kind.shared')}</label>
    <label class="radio"><input type="radio" bind:group={kind} value="mount" />{t('files.kind.mount')}</label>
  </div>
  <label>{t('files.areaName')}<input bind:value={name} required maxlength="64" /></label>
  {#if kind === 'mount'}
    <label>{t('files.areaRoot')}
      <span class="root-row">
        <input bind:value={root} required placeholder="/volume1/Fotos" />
        <button type="button" onclick={() => (serverPick = true)}><Icon name="server" size={16} /> <span class="lbl">{t('fspick.buttonShort')}</span></button>
      </span>
    </label>
    <p class="dim small">{t('files.areaRootHint')}</p>
  {/if}
  <button class="accent">{t('files.areaCreate')}</button>
</form>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if serverPick}
  <ServerFolderDialog start={startPathFor(root)} onpick={serverPicked} onclose={() => (serverPick = false)} />
{/if}

{#if aclArea}
  <AclDialog area={aclArea} path="" onclose={closeAcl} />
{/if}

<style>
  .root-row {
    display: flex;
    gap: 8px;
    margin-top: 4px;
  }

  .root-row input {
    flex: 1;
    min-width: 0;
  }

  .root-row button {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text);
  }
  .head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 16px;
    justify-content: space-between;
    margin-bottom: 8px;
  }

  .head p {
    flex: 1 1 280px;
    margin: 0;
  }

  .row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .info {
    flex: 1 1 200px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    word-break: break-all;
  }

  .access {
    color: var(--text-dim);
    word-break: normal;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .access :global(svg) {
    vertical-align: -2px;
    margin-right: 4px;
  }

  .actions {
    display: flex;
    gap: 6px;
    margin-left: auto;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .small {
    font-size: 0.8rem;
  }

  button {
    padding: 6px 8px;
  }

  .create,
  .orphans {
    margin-top: 16px;
  }

  .danger-text {
    color: var(--danger);
  }

  h3 {
    font-size: 0.95rem;
  }

  .kinds {
    display: flex;
    gap: 16px;
    margin-bottom: 8px;
  }

  .radio {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text);
  }

  .radio input {
    width: auto;
    margin: 0;
  }
</style>
