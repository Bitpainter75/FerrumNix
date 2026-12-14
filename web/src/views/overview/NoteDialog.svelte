<script>
  // Einstellung des Notizzettels: welche Datei der Ablage er zeigt. Eine vorhandene Markdown-
  // oder Textdatei wählen, eine neue in einem Ordner anlegen lassen (entsteht beim ersten
  // Speichern) oder zurück zur Vorgabe im eigenen Bereich.
  import Dialog from '../files/Dialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askText } from '../../lib/ask.svelte.js'
  import { joinPath } from '../../lib/files.js'
  import { notePlace } from '../../lib/widgets.js'
  import { widgets, saveWidgetConfig } from '../../lib/widgetstore.svelte.js'

  let { areas = [], onclose } = $props()

  let picking = $state('')
  let error = $state('')

  let defaultNote = $derived(widgets.config?.noteDefault || 'Notizen/Pinnwand.md')
  let place = $derived(notePlace(widgets.config, areas))
  let areaName = $derived.by(() => {
    const a = (areas || []).find((x) => x.id === place.area)
    return a ? (a.own ? t('files.myFiles') : a.name) : ''
  })

  const isNote = (name) => /\.(md|markdown|txt)$/i.test(name)

  async function store(area, path) {
    error = ''
    const own = (areas || []).find((a) => a.own)?.id
    try {
      await saveWidgetConfig({ noteArea: area === own ? 0 : area, notePath: path })
      onclose?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  function picked(area, path) {
    picking = ''
    store(area, path)
  }

  async function folderChosen(area, dir) {
    picking = ''
    let name = await askText(t('note.newName'), defaultNote.split('/').pop())
    name = (name || '').trim()
    if (!name) return
    if (!isNote(name)) name += '.md'
    store(area, joinPath(dir, name))
  }
</script>

<Dialog title={t('note.settingsTitle')} {onclose}>
  <p class="dim small">{t('note.hint')}</p>
  <div class="current">
    <Icon name="file-text" size={18} />
    <span class="grow">
      <span class="dim small">{areaName}</span>
      <span class="path">{place.path}</span>
    </span>
  </div>
  {#if error}<p class="error">{error}</p>{/if}
  <div class="choices">
    <button disabled={!areas?.length} onclick={() => (picking = 'file')}><Icon name="file" size={16} /> {t('note.pickFile')}</button>
    <button disabled={!areas?.length} onclick={() => (picking = 'folder')}><Icon name="folder-plus" size={16} /> {t('note.newIn')}</button>
    <button onclick={() => store(0, '')}><Icon name="restore" size={16} /> {t('note.default', { path: defaultNote })}</button>
  </div>
  {#snippet actions()}
    <button onclick={() => onclose?.()}>{t('widgets.cancel')}</button>
  {/snippet}
</Dialog>

{#if picking === 'file'}
  <MoveDialog
    {areas}
    startArea={place.area}
    startPath=""
    title={t('note.pickFile')}
    pick={isNote}
    onpick={(area, path) => picked(area, path)}
    onclose={() => (picking = '')}
  />
{:else if picking === 'folder'}
  <MoveDialog
    {areas}
    startArea={place.area}
    startPath=""
    title={t('note.newIn')}
    confirmLabel={t('note.chooseFolder')}
    onconfirm={folderChosen}
    onclose={() => (picking = '')}
  />
{/if}

<style>
  .small {
    font-size: 0.85rem;
  }

  .current {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .grow {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }

  .path {
    overflow-wrap: anywhere;
  }

  .choices {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    margin-top: 12px;
  }

  .choices button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
</style>
