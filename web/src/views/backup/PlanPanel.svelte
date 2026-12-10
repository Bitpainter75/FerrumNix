<script>
  // Detailleiste eines Plans (Übersicht und Pläne): Zustand, Ziel, Zeitplan, letzter und nächster
  // Lauf, letzte Prüfung, Repositorys, Knöpfe (sichern, prüfen, Probe, bearbeiten, löschen) und
  // der Verlauf der Läufe. Ein Klick auf einen Lauf klappt ihn auf (Fortschritt und Protokoll).
  // Ohne Plan zeigt sie einen Hinweis. Aufbau, Breite und Verhalten wie die Detailleiste der
  // Ablage: verstellbar am Rechner, Blatt von unten bis 1100 px.
  import { untrack, onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import Resizer from '../Resizer.svelte'
  import PlanDialog from './PlanDialog.svelte'
  import RunView from './RunView.svelte'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { listRuns, runPlan, checkPlan, testRestorePlan, deletePlan, planState, latestRun, dotClass, runClass, when, relativeTime, scheduleText, backupPath, fmtDuration, runDuration } from '../../lib/backup.js'
  import { formatBytes } from '../../lib/format.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  // plan: der gewählte Plan oder null; data: Antwort der Übersicht (Repositorys, letzte Läufe,
  // borgFound); expand: {run} mit dem Lauf, der aufgeklappt werden soll (Klick auf einen Lauf in der
  // Übersicht, gerade gestartet, Ziel eines Hinweises).
  let { plan = null, data, now = Date.now(), expand = null, onclose, onchange, ondeleted } = $props()

  let runs = $state([])
  let error = $state('')
  let loading = $state(false)
  let open = $state(0) // aufgeklappter Lauf
  let editing = $state(false)
  let busy = $state(false)
  let timer
  let stopped = false

  let lang = $derived(currentLanguage())
  let st = $derived(plan ? planState(plan, data?.recentRuns || [], now) : '')

  async function loadRuns(id) {
    clearTimeout(timer)
    loading = true
    try {
      const list = (await listRuns(id, 50)) || []
      if (stopped || id !== plan?.id) return
      runs = list
      error = ''
      // Läuft etwas, alle zwei Sekunden nachsehen; die Übersicht lädt dann ohnehin oft nach.
      if (list.some((r) => r.status === 'running')) timer = setTimeout(() => loadRuns(id), 2000)
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  }

  // Die Übersicht lädt regelmäßig nach und reicht dann ein neues Objekt desselben Plans herein;
  // über die abgeleiteten Werte wirken nur echte Änderungen (anderer Plan, anderer Stand).
  let planId = $derived(plan?.id || 0)
  let stateKey = $derived(plan ? `${plan.id}|${plan.running}|${plan.lastRun}|${plan.lastCheck}` : '')

  // Neu laden bei anderem Plan; aufgeklappt ist dann zunächst keiner.
  $effect(() => {
    const id = planId
    untrack(() => {
      runs = []
      open = 0
      error = ''
      if (id) loadRuns(id)
    })
  })

  // Einen bestimmten Lauf aufklappen ({run}, jedes Mal ein neues Objekt, damit derselbe Lauf
  // erneut greift); steht nach dem Wechsel des Plans, damit dieser ihn nicht gleich zuklappt.
  // Ist der Lauf noch nicht in der Liste (gerade gestartet), Liste nachladen.
  $effect(() => {
    const e = expand
    untrack(() => {
      if (!e?.run) return
      open = e.run
      if (plan && runs.length && !runs.some((r) => r.id === e.run)) loadRuns(plan.id)
    })
  })

  // Ändert sich der Stand des Plans (Lauf beginnt oder endet), den Verlauf auffrischen.
  $effect(() => {
    const key = stateKey
    untrack(() => {
      if (key && plan && runs.length) loadRuns(plan.id)
    })
  })

  onDestroy(() => {
    stopped = true
    clearTimeout(timer)
  })

  function reposOf(p) {
    const repos = data?.repositories || []
    return p.mode === 'single' ? repos.filter((r) => r.id === p.repositoryId) : repos.filter((r) => r.planId === p.id)
  }

  let repos = $derived(plan ? reposOf(plan) : [])
  let newest = $derived(repos.reduce((m, r) => Math.max(m, r.newestArchiveAt || 0), 0))
  let sizeOriginal = $derived(repos.reduce((s, r) => s + (r.sizeOriginal || 0), 0))
  let sizeDedup = $derived(repos.reduce((s, r) => s + (r.sizeDeduplicated || 0), 0))
  let archives = $derived(repos.reduce((s, r) => s + (r.archives || 0), 0))
  let lastCheckRun = $derived(plan ? latestRun(plan.id, data?.recentRuns || [], 'check') : null)
  let canRun = $derived(!!plan && !plan.running && !!data?.borgFound && !busy)

  // start beginnt einen Lauf (Sicherung, Prüfung oder Probe) und klappt ihn gleich auf.
  async function start(fn) {
    if (!plan) return
    busy = true
    error = ''
    try {
      const res = await fn(plan.id)
      open = res.runId
      await loadRuns(plan.id)
      onchange?.()
    } catch (err) {
      error = err?.code === 'running' ? t('backup.alreadyRunning') : errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove() {
    if (!(await askConfirm(t('backup.plan.deleteConfirm', { name: plan.name }), { danger: true }))) return
    try {
      await deletePlan(plan.id)
      ondeleted?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  function toggle(r) {
    open = open === r.id ? 0 : r.id
  }

  function goArchives(e, repo) {
    e.preventDefault()
    navigate(backupPath('archives', 'repo=' + repo.id))
  }
</script>

<aside class="details card bk-panel" class:empty={!plan} style={panelStyle('backup-detail')}>
  <Resizer name="backup-detail" side="right" label={t('panel.resize')} />
  <!-- Der Kopf bleibt stehen (auch im Blatt auf dem Handy), gerollt wird darunter; so bleibt
       auch der Griff an der Kante beim Rollen stehen. -->
  <header>
    <span class="ico"><Icon name="backup" /></span>
    <strong class="name" title={plan?.name || ''}>{plan ? plan.name : t('backup.panel.title')}</strong>
    {#if plan}<button class="close del" onclick={remove} title={t('backup.delete')} aria-label={t('backup.delete')}><Icon name="trash" /></button>{/if}
    <button class="close" onclick={onclose} aria-label={t('backup.close')}><Icon name="close" /></button>
  </header>
  <div class="scroll">

    {#if !plan}
      <p class="dim pad">{t('backup.panel.hint')}</p>
    {:else}
      <div class="pad state">
        <span class="bk-dot {dotClass(st)}"></span>
        <strong>{t('backup.state.' + st)}</strong>
      </div>
      {#if st === 'error' && plan.lastError}<p class="error msgline">{plan.lastError}</p>{/if}
      {#if error}<p class="error msgline">{error}</p>{/if}

      <!-- Knöpfe wie in den Detailleisten der Ablage und der Dokumente: oben die Hauptaktion,
           darunter die übrigen als Liste, jeder mit ganzer Beschriftung (vorher in zwei Spalten,
           "Probe-Wiederherstellung" war abgeschnitten). -->
      <div class="actions">
        <button class="accent" disabled={!canRun} onclick={() => start(runPlan)}><Icon name="play" size={16} />{t('backup.runNow')}</button>
        <button onclick={() => (editing = true)}><Icon name="edit" size={16} />{t('backup.edit')}</button>
      </div>
      <div class="more">
        <button disabled={!canRun} onclick={() => start(checkPlan)}><Icon name="check" size={16} />{t('backup.check.now')}</button>
        <button disabled={!canRun} onclick={() => start(testRestorePlan)}><Icon name="search" size={16} />{t('backup.testRestore.now')}</button>
      </div>

      <h4>{t('files.basicInfo')}</h4>
      <dl>
          <dt>{t('backup.panel.target')}</dt>
          <dd>{plan.mode === 'single' ? (repos[0]?.name || '?') : t('backup.plan.perFolderTo', { url: plan.base?.url || '' })}</dd>
          <dt>{t('backup.panel.schedule')}</dt>
          <dd>{scheduleText(plan.schedule, t, lang)}{plan.enabled ? '' : ', ' + t('backup.state.off')}</dd>
          <dt>{t('backup.lastRun')}</dt>
          <dd>{plan.lastRun ? relativeTime(plan.lastRun, lang, now) : t('backup.state.never')}</dd>
          <dt>{t('backup.nextRun')}</dt>
          <dd>{plan.enabled && plan.nextRun ? relativeTime(plan.nextRun, lang, now) : '-'}</dd>
          <dt>{t('backup.check.last')}</dt>
          <dd>
            {#if plan.lastCheck}
              {relativeTime(plan.lastCheck, lang, now)}{#if lastCheckRun && lastCheckRun.status !== 'ok'}{' '}<span class:error={lastCheckRun.status === 'failed'}>({t('backup.run.status.' + lastCheckRun.status)})</span>{/if}
            {:else}{t('backup.check.never')}{/if}
          </dd>
          <dt>{t('backup.newestArchive')}</dt>
          <dd>{newest ? relativeTime(newest, lang, now) : '-'}</dd>
          <dt>{t('backup.archives')}</dt>
          <dd>{archives}</dd>
          <dt>{t('backup.size.original')}</dt>
          <dd>{formatBytes(sizeOriginal)}</dd>
          <dt>{t('backup.size.deduplicated')}</dt>
          <dd>{formatBytes(sizeDedup)}</dd>
      </dl>

      {#if repos.length}
        <h4>{t('backup.nav.repositories')} <span class="dim">{repos.length}</span></h4>
        <ul class="repos">
            {#each repos as r (r.id)}
              <li>
                <a href={backupPath('archives', 'repo=' + r.id)} onclick={(e) => goArchives(e, r)} title={r.url}>{r.name}</a>
                <span class="dim bk-small">{r.archives || 0} {t('backup.archives')}</span>
              </li>
            {/each}
          </ul>
        {/if}

      <h4>{t('backup.panel.history')}</h4>
      <div class="runs" use:listnav={{ activate: false }}>
          {#each runs as r (r.id)}
            <div class="run" class:open={open === r.id}>
              <button class="run-row" data-nav onclick={() => toggle(r)} aria-expanded={open === r.id}>
                <span class="bk-dot {runClass(r.status)}"></span>
                <span class="run-text">
                  <span class="line1">
                    <strong>{t('backup.run.kind.' + (r.kind || 'backup'))}</strong>
                    <span class="dim">{t('backup.run.status.' + r.status)}</span>
                  </span>
                  <span class="dim bk-small">{when(r.startedAt)} / {fmtDuration(runDuration(r, now))}{r.repository ? ' / ' + r.repository : ''}</span>
                  {#if r.status === 'running'}
                    <span class="bk-small">{t('backup.run.step.' + r.step)}{r.progress ? ', ' + t('backup.progressLine', { files: r.progress.files ?? 0, size: formatBytes(r.progress.originalSize ?? 0) }) : ''}</span>
                  {:else if r.message}
                    <span class="bk-small msg" class:error={r.status === 'failed'}>{r.message}</span>
                  {/if}
                </span>
                <Icon name={open === r.id ? 'chevron-up' : 'chevron-down'} size={16} />
              </button>
              {#if open === r.id}
                <div class="run-body">
                  <RunView runId={r.id} compact onchange={() => { loadRuns(plan.id); onchange?.() }} />
                </div>
              {/if}
            </div>
          {:else}
            <p class="dim bk-small">{loading ? t('app.loading') : t('backup.noRuns')}</p>
          {/each}
      </div>
    {/if}
  </div>
</aside>

{#if editing && plan && data}
  <PlanDialog
    {plan}
    repositories={data.repositories}
    onclose={() => (editing = false)}
    onsaved={() => {
      editing = false
      onchange?.()
    }}
  />
{/if}

<style>
  .details {
    /* Breite verstellbar, höchstens 45 Prozent des Fensters (Verlauf und Protokoll brauchen Platz). */
    width: min(var(--panel-backup-detail, 400px), 45vw);
    flex: none;
    align-self: flex-start;
    position: sticky;
    top: var(--panel-top, var(--topbar));
    height: var(--panel-fill, calc(100dvh - var(--topbar) - var(--gap-edge)));
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0 0 12px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 8px 12px 14px;
    border-bottom: 1px solid var(--border);
  }

  .ico {
    display: inline-flex;
    color: var(--accent);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .close {
    display: inline-flex;
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  .pad {
    padding: 12px 14px;
  }

  .state {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-bottom: 0;
  }

  .msgline {
    margin: 8px 14px 0;
    font-size: 0.85rem;
  }

  /* Knöpfe wie in den Detailleisten der Ablage und der Dokumente (DocDetails: .actions als Reihe,
     .more als Liste darunter); jeder Knopf mit ganzer Beschriftung. */
  .actions,
  .more {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 12px 14px 0;
  }

  .more {
    flex-direction: column;
    align-items: flex-start;
  }

  .actions button,
  .more button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .del:hover {
    color: var(--danger);
  }

  /* Überschriften und Angaben genau wie in der Detailleiste der Ablage (files/Details.svelte). */
  h4 {
    margin: 16px 14px 8px;
    font-size: 0.95rem;
  }

  h4 .dim {
    font-weight: 400;
  }

  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0;
    padding: 0 14px;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .repos {
    list-style: none;
    margin: 0;
    padding: 0 14px;
    font-size: 0.9rem;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .repos li {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .repos a {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .runs {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 0 14px;
  }

  .run {
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    min-width: 0;
  }

  .run.open {
    border-color: var(--accent);
  }

  .run-row {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 8px 10px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .run-row:hover {
    background: var(--surface-2);
  }

  .run-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .run-text > * {
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .line1 {
    display: flex;
    gap: 8px;
    align-items: baseline;
  }

  .msg {
    white-space: nowrap;
  }

  .run.open .msg {
    white-space: normal;
  }

  .run-body {
    padding: 4px 10px 10px;
    border-top: 1px solid var(--border);
  }

  @media (max-width: 1100px) {
    .details {
      position: fixed;
      /* Über Player-Leiste und unterer Leiste stehen, nicht darunter. */
      inset: auto 0 calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      top: auto;
      z-index: 35;
      width: auto;
      height: auto;
      max-height: 75dvh;
      border-radius: var(--radius-lg) var(--radius-lg) 0 0;
      box-shadow: var(--shadow);
      padding-bottom: calc(12px + env(safe-area-inset-bottom));
    }

    /* Als Blatt von unten nur mit gewähltem Plan. */
    .details.empty {
      display: none;
    }

    .details :global(.resizer) {
      display: none;
    }
  }
</style>
