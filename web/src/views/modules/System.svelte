<script>
  // Seite des Moduls "System": Version, Stand der Jobs und Diagnose.
  import { onMount, onDestroy } from 'svelte'
  import { get, post, api } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { formatDateTime, formatBytes } from '../../lib/format.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  let { me } = $props()
  let version = $state('')
  let jobs = $state([])
  let error = $state('')
  let timer

  async function load() {
    try {
      jobs = await get('/m/system/jobs')
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  async function run(name) {
    try {
      await post(`/m/system/jobs/${encodeURIComponent(name)}/run`)
      setTimeout(load, 500)
    } catch (err) {
      error = errorText(err)
    }
  }

  // Diagnose: Log-, Hänger- und Absturzdateien aus data/logs (nur Administratoren).
  let diag = $state(null)
  let diagInfo = $state('')

  async function loadDiag() {
    if (!me.isAdmin) return
    try {
      diag = await get('/admin/diag')
    } catch {
      diag = null
    }
  }

  async function dumpNow() {
    try {
      const res = await post('/admin/diag/stacks')
      diagInfo = t('system.diagDumped', { name: res.name })
      await loadDiag()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeFile(name) {
    if (!(await askConfirm(t('system.diagConfirmDelete', { name })))) return
    try {
      await api('DELETE', '/admin/diag/file?' + new URLSearchParams({ name }))
      await loadDiag()
    } catch (err) {
      error = errorText(err)
    }
  }

  const fileUrl = (name) => '/api/admin/diag/file?' + new URLSearchParams({ name })

  // Kontextmenüs (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen wie die Knöpfe
  // eines Jobs (nur Administratoren) bzw. einer Diagnose-Datei.
  let ctx = $state(null)
  function showMenu(e, title, items, key = title) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title, items, key }
  }

  function jobMenu(e, job) {
    if (!me.isAdmin) return
    showMenu(e, job.name, [{ icon: 'play', label: t('system.run'), disabled: job.running, action: () => run(job.name) }])
  }

  function fileMenu(e, f) {
    showMenu(e, f.name, [
      { icon: 'download', label: t('system.diagDownload'), href: fileUrl(f.name) },
      { divider: true },
      { icon: 'trash', label: t('system.diagDelete'), danger: true, action: () => removeFile(f.name) },
    ], 'file:' + f.name)
  }

  onMount(async () => {
    version = (await get('/m/system/info').catch(() => ({}))).version ?? ''
    await Promise.all([load(), loadDiag()])
    timer = setInterval(() => {
      load()
      loadDiag()
    }, 10000)
  })
  onDestroy(() => clearInterval(timer))
</script>

<p class="dim">{t('system.version')}: {version}</p>

<h2>{t('system.jobs')}</h2>
{#if error}<p class="error">{error}</p>{/if}
<div class="list">
  {#each jobs as job (job.name)}
    <div class="card job hover-pick" class:ctx-on={ctx?.key === job.name} role="group" oncontextmenu={(e) => jobMenu(e, job)} use:longpress={() => jobMenu(null, job)}>
      <div class="info">
        <strong>{job.name}</strong>
        <span class="dim">{t('system.every', { n: Math.round(job.intervalSec / 60) })}</span>
        <span class:failed={job.lastStart && !job.lastOk} class="dim">
          {#if job.running}
            {t('system.running')}
          {:else if job.lastStart}
            {formatDateTime(job.lastStart)} {job.lastMessage}
          {:else}
            {t('system.never')}
          {/if}
        </span>
      </div>
      {#if me.isAdmin}
        <button onclick={() => run(job.name)} disabled={job.running}>{t('system.run')}</button>
      {/if}
    </div>
  {/each}
</div>

{#if diag}
  <h2>{t('system.diag')}</h2>
  <p class="dim">{t('system.diagHint')}</p>
  <div class="card diag-head">
    <span class:on={diag.config.enabled}>{diag.config.enabled ? t('system.diagOn') : t('system.diagOff')}</span>
    <span class="grow"></span>
    <button onclick={() => navigate('/m/settings')}>{t('system.diagSettings')}</button>
    <button onclick={dumpNow}>{t('system.diagDump')}</button>
  </div>
  {#if diagInfo}<p class="dim">{diagInfo}</p>{/if}
  {#if diag.lastHang}
    <p class="failed">{t('system.diagLastHang', { at: formatDateTime(diag.lastHang.at) })}: {diag.lastHang.reason}</p>
  {/if}
  <div class="list">
    {#each diag.files as f (f.name)}
      <div class="card job hover-pick" class:ctx-on={ctx?.key === 'file:' + f.name} role="group" oncontextmenu={(e) => fileMenu(e, f)} use:longpress={() => fileMenu(null, f)}>
        <div class="info">
          <strong>{f.name}</strong>
          <span class="dim">{t('system.diagKind.' + f.kind)}, {formatBytes(f.size)}, {formatDateTime(f.modified)}</span>
        </div>
        <div class="actions">
          <a class="button" href={fileUrl(f.name)} download>{t('system.diagDownload')}</a>
          <button onclick={() => removeFile(f.name)}>{t('system.diagDelete')}</button>
        </div>
      </div>
    {:else}
      <p class="dim">{t('system.diagNoFiles')}</p>
    {/each}
  </div>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .diag-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }

  .diag-head .grow {
    flex: 1;
  }

  .on {
    color: var(--accent);
    font-weight: 600;
  }

  .actions {
    display: flex;
    gap: 6px;
    flex: none;
  }

  .button {
    display: inline-flex;
    align-items: center;
    padding: 9px 14px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
  }

  h2 {
    margin-top: 24px;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .job {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }

  .info {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .failed {
    color: var(--danger);
  }
</style>
