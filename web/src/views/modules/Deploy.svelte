<script>
  // Seite "Auf Server übertragen" (nur Administratoren): Ziele mit Ordner, Server, Stand der
  // letzten Übertragung; Vorschau, sofort übertragen, Läufe, Bearbeiten, Entfernen. Mit
  // "?area=..&path=.." (aus dem Kontextmenü der Ablage) öffnet sie die Vorschau des Ziels dieses
  // Ordners bzw. ein neues Ziel dafür.
  import '../backup/backup.css'
  import { onMount, onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import Dialog from '../files/Dialog.svelte'
  import TargetDialog from '../deploy/TargetDialog.svelte'
  import PreviewDialog from '../deploy/PreviewDialog.svelte'
  import DeployRunDialog from '../deploy/DeployRunDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { get } from '../../lib/api.js'
  import {
    listTargets,
    deleteTarget,
    runTarget,
    listTargetRuns,
    folderOf,
    targetFor,
    stateClass,
    messageText,
    intervalText,
    serverText,
    sourceText,
  } from '../../lib/deploy.js'
  import { when, relativeTime } from '../../lib/backup.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  let { rest = '', icon = 'send', title = '' } = $props()

  let data = $state(null)
  let areas = $state([])
  let error = $state('')
  let editing = $state(null) // { target, area, path }
  let preview = $state(null) // Ziel
  let openRun = $state(null) // { id, title }
  let history = $state(null) // { target, runs }
  let timer

  async function load() {
    clearTimeout(timer)
    try {
      data = await listTargets()
      error = ''
      // Solange etwas läuft, den Stand öfter holen.
      if (data.targets.some((x) => x.runId)) timer = setTimeout(load, 3000)
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(async () => {
    areas = (await get('/m/files/areas').catch(() => [])) || []
    await load()
    const folder = folderOf(rest)
    if (folder && data) {
      const tg = targetFor(data.targets, folder.area, folder.path)
      if (tg) preview = tg
      else editing = { target: null, area: folder.area, path: folder.path }
      navigate('/m/deploy')
    }
  })
  onDestroy(() => clearTimeout(timer))

  function areaLabel(a) {
    if (!a) return ''
    if (a.own) return t('files.myFiles')
    if (a.kind === 'personal') return t('files.sharedBy', { name: a.ownerName })
    return a.name
  }

  async function start(target) {
    if (target.deleteExtra && !(await askConfirm(t('deploy.runConfirmDelete', { name: target.name }), { danger: true, okLabel: t('deploy.runNow') }))) return
    preview = null
    try {
      const res = await runTarget(target.id)
      openRun = { id: res.runId, title: target.name }
      load()
    } catch (err) {
      error = err?.code === 'running' ? t('deploy.alreadyRunning') : errorText(err)
    }
  }

  // Aus der Vorschau heraus: die Änderungen sind gesehen, keine zweite Rückfrage.
  async function startFromPreview(target) {
    preview = null
    try {
      const res = await runTarget(target.id)
      openRun = { id: res.runId, title: target.name }
      load()
    } catch (err) {
      error = err?.code === 'running' ? t('deploy.alreadyRunning') : errorText(err)
    }
  }

  async function showHistory(target) {
    try {
      history = { target, runs: await listTargetRuns(target.id, 50) }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(target) {
    if (!(await askConfirm(t('deploy.deleteConfirm', { name: target.name }), { danger: true }))) return
    try {
      await deleteTarget(target.id)
      await load()
    } catch (err) {
      error = err?.code === 'running' ? t('deploy.alreadyRunning') : errorText(err)
    }
  }

  // Kontextmenü eines Ziels (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen wie
  // die Knöpfe der Zeile, mit denselben Sperren während eines Laufs.
  let ctx = $state(null)
  function targetMenu(e, x) {
    e?.preventDefault()
    const busy = !!x.runId
    const items = []
    if (busy) items.push({ icon: 'eye', label: t('deploy.showRun'), action: () => (openRun = { id: x.runId, title: x.name }) })
    items.push(
      { icon: 'search', label: t('deploy.preview.action'), disabled: busy || !data.rcloneFound, action: () => (preview = x) },
      { icon: 'deploy', label: t('deploy.runNow'), disabled: busy || !data.rcloneFound, action: () => start(x) },
      { icon: 'clock', label: t('deploy.runs'), action: () => showHistory(x) },
      { icon: 'edit', label: t('backup.edit'), disabled: busy, action: () => (editing = { target: x }) },
      { divider: true },
      { icon: 'trash', label: t('backup.delete'), danger: true, disabled: busy, action: () => remove(x) },
    )
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : x.name, items, key: x.id }
  }

  let lang = $derived(currentLanguage())
  const stateOf = (x) => (x.runId ? 'running' : x.state)
</script>

<PageBar {icon} title={title || t('deploy.title')} newLabel={t('deploy.add')} onnew={() => (editing = { target: null, area: 0, path: '' })}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</PageBar>
<p class="dim bk-small bk-intro">{t('deploy.intro')}</p>
{#if error}<p class="error">{error}</p>{/if}
{#if data && !data.rcloneFound}<p class="bk-note warn">{t('deploy.rcloneMissing')}</p>{/if}

{#if data}
  <div class="bk-list">
    {#each data.targets as x (x.id)}
      {@const st = stateOf(x)}
      <div class="card bk-row hover-pick" class:ctx-on={ctx?.key === x.id} role="group" oncontextmenu={(e) => targetMenu(e, x)} use:longpress={() => targetMenu(null, x)}>
        <span class="bk-dot {stateClass(st)}" title={t('deploy.state.' + st)}></span>
        <div class="bk-row-text">
          <strong>{x.name}</strong>
          <span class="dim bk-small"><Icon name="folder" size={12} /> {sourceText(areas, x.areaId, x.path, areaLabel)}</span>
          <span class="dim bk-small bk-mono">{serverText(x)}</span>
          <span class="dim bk-small">
            {intervalText(x.intervalMinutes, t)}{x.intervalMinutes && x.nextRun ? ', ' + t('deploy.nextRunAt', { when: relativeTime(x.nextRun, lang) }) : ''}{x.lastRun
              ? ', ' + t('deploy.lastRunAt', { when: when(x.lastRun) })
              : ''}{x.deleteExtra ? ', ' + t('deploy.deletesExtra') : ''}
          </span>
          {#if x.lastError && (st === 'failed' || st === 'warning')}<span class="error bk-small" style="margin: 0">{messageText(x.lastError, t)}</span>{/if}
        </div>
        <div class="bk-row-actions">
          {#if x.runId}
            <button title={t('deploy.showRun')} onclick={() => (openRun = { id: x.runId, title: x.name })}><Icon name="eye" size={16} /></button>
          {/if}
          <button title={t('deploy.preview.action')} disabled={!!x.runId || !data.rcloneFound} onclick={() => (preview = x)}><Icon name="search" size={16} /></button>
          <button title={t('deploy.runNow')} disabled={!!x.runId || !data.rcloneFound} onclick={() => start(x)}><Icon name="deploy" size={16} /></button>
          <button title={t('deploy.runs')} onclick={() => showHistory(x)}><Icon name="clock" size={16} /></button>
          <button title={t('backup.edit')} disabled={!!x.runId} onclick={() => (editing = { target: x })}><Icon name="edit" size={16} /></button>
          <button title={t('backup.delete')} disabled={!!x.runId} onclick={() => remove(x)}><Icon name="trash" size={16} /></button>
        </div>
      </div>
    {:else}
      <div class="card bk-empty dim">{t('deploy.none')}</div>
    {/each}
  </div>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if editing}
  <TargetDialog
    target={editing.target}
    area={editing.area}
    path={editing.path}
    {areas}
    {areaLabel}
    onclose={() => (editing = null)}
    onsaved={() => {
      editing = null
      load()
    }}
  />
{/if}

{#if preview}
  <PreviewDialog target={preview} onclose={() => (preview = null)} onrun={startFromPreview} />
{/if}

{#if history}
  <Dialog title={t('deploy.runsOf', { name: history.target.name })} onclose={() => (history = null)} wide>
    <div class="bk-list" use:listnav={{ activate: false }}>
      {#each history.runs as r (r.id)}
        <button class="hist" data-nav onclick={() => (openRun = { id: r.id, title: history.target.name })}>
          <span class="bk-dot {stateClass(r.status)}"></span>
          <span class="bk-row-text">
            <span>{when(r.startedAt)} <span class="dim">{t('deploy.run.status.' + r.status)}</span></span>
            <span class="dim bk-small">
              {r.kind === 'preview' ? t('deploy.preview.title') : t('deploy.run.summary', { files: r.stats?.transfers ?? 0, deletes: r.stats?.deletes ?? 0 })}
            </span>
            {#if r.message}<span class="bk-small">{messageText(r.message, t)}</span>{/if}
          </span>
        </button>
      {:else}
        <p class="dim">{t('deploy.noRuns')}</p>
      {/each}
    </div>
  </Dialog>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if openRun}
  <DeployRunDialog runId={openRun.id} title={openRun.title} onclose={() => (openRun = null)} onchange={load} />
{/if}

<style>
  .hist {
    display: flex;
    align-items: center;
    gap: 10px;
    text-align: left;
    background: none;
  }
</style>
