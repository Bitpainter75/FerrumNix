<script>
  // Eingänge verwalten: einen Ordner als Eingang markieren oder die Markierung entfernen (der
  // Ordner bleibt). Der persönliche Eingang entsteht von selbst.
  import Dialog from '../files/Dialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import Icon from '../Icon.svelte'
  import { docData, reloadInboxes } from '../../lib/docstore.svelte.js'
  import { createInbox, deleteInbox } from '../../lib/docs.js'
  import { baseName } from '../../lib/files.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  // inline: als Inhalt der Seite "Eingänge" unter Verwalten; "Neu" kommt dann über add().
  let { areas, onclose, inline = false } = $props()

  export function add() {
    choosing = true
  }

  let error = $state('')
  let choosing = $state(false)

  async function chosen(area, path) {
    choosing = false
    if (!path) {
      error = t('docs.inboxNeedsFolder')
      return
    }
    const name = await askText(t('docs.inboxName'), baseName(path))
    if (!name) return
    error = ''
    try {
      await createInbox(area, path, name.trim())
      await reloadInboxes()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(inbox) {
    if (!(await askConfirm(t('docs.deleteInboxConfirm', { name: inbox.name })))) return
    try {
      await deleteInbox(inbox.id)
      await reloadInboxes()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines Eingangs (Rechtsklick, auf dem Handy langes Drücken) mit dem Knopf der
  // Zeile; nur mit dem Recht, ihn zu verwalten.
  let ctx = $state(null)
  function inboxMenu(e, inbox) {
    if (!inbox.canManage) return
    if (e) e.preventDefault()
    const items = [{ icon: 'close', label: t('files.remove'), action: () => remove(inbox) }]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : inbox.name, items }
  }
</script>

<Dialog title={t('docs.manageInboxes')} {onclose} {inline}>
  <p class="dim">{t('docs.inboxesHint')}</p>
  {#if error}<p class="error">{error}</p>{/if}
  {#each docData.inboxes as inbox (inbox.id)}
    <div class="row" role="group" oncontextmenu={(e) => inboxMenu(e, inbox)} use:longpress={() => inboxMenu(null, inbox)}>
      <Icon name={inbox.shared ? 'users' : 'folder'} size={18} />
      <div class="info">
        <span>{inbox.name}</span>
        <span class="dim small">{inbox.areaName} / {inbox.path}</span>
        {#if inbox.sharedRulesOnly}<span class="dim small">{t('docs.inboxSharedRules')}</span>{/if}
      </div>
      {#if inbox.canManage}<button class="plain" title={t('files.remove')} onclick={() => remove(inbox)}><Icon name="close" size={16} /></button>{/if}
    </div>
  {:else}
    <p class="dim">{t('docmanage.empty')}</p>
  {/each}
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
  {#snippet actions()}
    <button onclick={onclose}>{t('files.close')}</button>
    <button class="accent" onclick={() => (choosing = true)}><Icon name="plus" size={16} /> {t('docs.addInbox')}</button>
  {/snippet}
</Dialog>

{#if choosing}
  <MoveDialog
    {areas}
    startArea={areas.find((a) => a.own)?.id ?? areas[0]?.id}
    startPath=""
    copy={false}
    count={1}
    title={t('docs.chooseInboxFolder')}
    confirmLabel={t('docs.useFolder')}
    onclose={() => (choosing = false)}
    onconfirm={chosen}
  />
{/if}

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    word-break: break-all;
  }

  .small {
    font-size: 0.8rem;
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }
</style>
