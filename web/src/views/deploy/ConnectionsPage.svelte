<script>
  // Seite "Verbindungen" (nur Administratoren, /m/deploy/connections): SFTP-Server, die die rechte
  // Hälfte der Zwei-Fenster-Ansicht der Ablage öffnen kann. Anlegen und Bearbeiten im Dialog
  // (ein Eintrag der Liste), Entfernen mit Rückfrage. Die Ziele von "Auf Server übertragen"
  // stehen ebenfalls zur Wahl und werden dort verwaltet.
  import '../backup/backup.css'
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import ConnectionDialog from './ConnectionDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listConnections, deleteConnection, sourceText } from '../../lib/remote.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { loadDualState, saveDualState } from '../../lib/dualpane.js'

  let { icon = '' } = $props()
  let list = $state(null)
  let error = $state('')
  let editing = $state(null) // { connection } oder { connection: null }

  async function load() {
    try {
      list = (await listConnections()).connections || []
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(load)

  // openPane öffnet die Ablage in der Zwei-Fenster-Ansicht mit dieser Verbindung rechts.
  function openPane(c) {
    saveDualState({ ...loadDualState(), on: true, active: 1, remote: { ref: 'c' + c.id, path: '' } })
    navigate('/')
  }

  async function remove(c) {
    if (!(await askConfirm(t('connections.deleteConfirm', { name: c.name }), { danger: true }))) return
    try {
      await deleteConnection(c.id)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü einer Verbindung (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen
  // wie die Knöpfe der Zeile.
  let ctx = $state(null)
  function connMenu(e, c) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : c.name,
      key: c.id,
      items: [
        { icon: 'columns', label: t('connections.open'), action: () => openPane(c) },
        { icon: 'edit', label: t('backup.edit'), action: () => (editing = { connection: c }) },
        { divider: true },
        { icon: 'trash', label: t('backup.delete'), danger: true, action: () => remove(c) },
      ],
    }
  }
</script>

<PageBar icon={icon || 'link'} title={t('connections.title')} newLabel={t('connections.add')} onnew={() => (editing = { connection: null })}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</PageBar>
<p class="dim bk-small" style="margin-top: -4px">{t('connections.intro')}</p>
{#if error}<p class="error">{error}</p>{/if}

{#if list}
  <div class="bk-list">
    {#each list as c (c.id)}
      <div class="card bk-row hover-pick" class:ctx-on={ctx?.key === c.id} role="group" oncontextmenu={(e) => connMenu(e, c)} use:longpress={() => connMenu(null, c)}>
        <span class="bk-dot ok"></span>
        <div class="bk-row-text">
          <strong>{c.name}</strong>
          <span class="dim bk-small bk-mono">{sourceText(c)}{c.startPath ? ':' + c.startPath : ''}</span>
          <span class="dim bk-small">{c.auth === 'password' ? t('connections.authPassword') : t('connections.authKey')}</span>
          {#if c.hostKeyFingerprint}<span class="dim bk-small bk-mono">{c.hostKeyFingerprint}</span>{/if}
        </div>
        <div class="bk-row-actions">
          <button title={t('connections.open')} onclick={() => openPane(c)}><Icon name="columns" size={16} /></button>
          <button title={t('backup.edit')} onclick={() => (editing = { connection: c })}><Icon name="edit" size={16} /></button>
          <button title={t('backup.delete')} onclick={() => remove(c)}><Icon name="trash" size={16} /></button>
        </div>
      </div>
    {:else}
      <div class="card bk-empty dim">{t('connections.none')}</div>
    {/each}
  </div>
  <p class="dim bk-small">{t('connections.targetsHint')}</p>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editing}
  <ConnectionDialog
    connection={editing.connection}
    onclose={() => (editing = null)}
    onsaved={() => {
      editing = null
      load()
    }}
  />
{/if}
