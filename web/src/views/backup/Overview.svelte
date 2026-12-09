<script>
  // Übersicht der Sicherungen: je Plan eine Kachel mit Zustand, letztem und nächstem Lauf, Alter
  // des neuesten Archivs und Größe; laufende Läufe mit Fortschritt; die letzten Läufe. Läuft
  // etwas, wird alle zwei Sekunden nachgeladen, sonst alle 30 Sekunden. Ein Klick auf eine Kachel
  // wählt den Plan, die Detailleiste rechts (PlanPanel) zeigt ihn samt Verlauf; ein Klick auf
  // einen Lauf wählt seinen Plan und klappt den Lauf dort auf. Nur Läufe ohne Plan (Prüfung eines
  // Repositorys, Wiederherstellen) öffnen den Lauf-Dialog. "?plan=&run=" (Ziel der Hinweise)
  // wählt Plan und Lauf.
  import { onMount, onDestroy, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import PlanDialog from './PlanDialog.svelte'
  import { longpress } from '../files/press.js'
  import { planMenuItems } from './planmenu.js'
  import RunDialog from './RunDialog.svelte'
  import PlanPanel from './PlanPanel.svelte'
  import BackupBar from './BackupBar.svelte'
  import { getOverview, runPlan, planState, latestRun, dotClass, runClass, when, relativeTime, scheduleText, backupPath, planIdsOfQuery } from '../../lib/backup.js'
  import { formatBytes } from '../../lib/format.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { loadPref, savePref } from '../../lib/theme.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  let { query = '' } = $props()

  let data = $state(null)
  let error = $state('')
  let info = $state('')
  let openRun = $state(null)
  // Gewählter Plan und Lauf, der in der Detailleiste aufgeklappt sein soll; panelOpen ist je
  // Browser gemerkt (am Rechner, auf dem Handy erscheint die Leiste nur mit gewähltem Plan).
  let selectedId = $state(0)
  let expand = $state(null)
  let panelOpen = $state(loadPref('backupDetail', true))
  let now = $state(Date.now())
  let timer
  let stopped = false

  async function load() {
    clearTimeout(timer)
    try {
      data = await getOverview()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
    now = Date.now()
    if (stopped) return
    const busy = data && (data.plans.some((p) => p.running) || data.recentRuns.some((r) => r.status === 'running'))
    timer = setTimeout(load, busy ? 2000 : 30000)
  }

  onMount(load)
  onDestroy(() => {
    stopped = true
    clearTimeout(timer)
  })

  async function start(plan) {
    info = ''
    try {
      const res = await runPlan(plan.id)
      select(plan.id, res.runId)
      load()
    } catch (err) {
      error = err?.code === 'running' ? t('backup.alreadyRunning') : errorText(err)
    }
  }

  // select wählt einen Plan (und klappt wahlweise einen Lauf auf); die Leiste geht dabei auf.
  function select(id, run = 0) {
    selectedId = id
    expand = run ? { run } : null
    if (!panelOpen) {
      panelOpen = true
      savePref('backupDetail', true)
    }
  }

  function closePanel() {
    // Auf schmalen Bildschirmen ist die Leiste ein Blatt: Schließen hebt die Wahl auf.
    if (typeof matchMedia !== 'undefined' && matchMedia('(max-width: 1100px)').matches) {
      selectedId = 0
      return
    }
    panelOpen = false
    savePref('backupDetail', false)
  }

  function togglePanel() {
    panelOpen = !panelOpen
    savePref('backupDetail', panelOpen)
  }

  // openRunOf: Läufe eines Plans in der Detailleiste, alle anderen im Dialog.
  function openRunOf(r) {
    if (r.planId && planName[r.planId] !== undefined) select(r.planId, r.id)
    else openRun = { id: r.id, title: planName[r.planId] }
  }

  // Ziel eines Hinweises: Plan und Lauf aus der Abfrage, auch wenn die Seite schon offen ist.
  $effect(() => {
    const q = planIdsOfQuery(query)
    untrack(() => {
      if (q.plan) select(q.plan, q.run)
      else if (q.run) openRun = { id: q.run, title: '' }
    })
  })

  let selected = $derived(data?.plans.find((p) => p.id === selectedId) || null)

  // reposOf sind die Repositorys eines Plans: das eine bei "single", alle zugehörigen bei
  // "perFolder".
  function reposOf(plan) {
    const repos = data?.repositories || []
    return plan.mode === 'single' ? repos.filter((r) => r.id === plan.repositoryId) : repos.filter((r) => r.planId === plan.id)
  }

  function summary(plan) {
    const rs = reposOf(plan)
    return {
      count: rs.length,
      newest: rs.reduce((m, r) => Math.max(m, r.newestArchiveAt || 0), 0),
      original: rs.reduce((s, r) => s + (r.sizeOriginal || 0), 0),
      dedup: rs.reduce((s, r) => s + (r.sizeDeduplicated || 0), 0),
      archives: rs.reduce((s, r) => s + (r.archives || 0), 0),
    }
  }

  let editing = $state(null)
  // Kontextmenü eines Plans (Rechtsklick, auf dem Handy langes Drücken): wählt ihn und bietet
  // die Aktionen der Detailleiste (planmenu.js).
  let ctx = $state(null)
  function planMenu(e, plan) {
    e?.preventDefault()
    selectedId = plan.id
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : plan.name,
      items: planMenuItems(plan, {
        data,
        start: startWith,
        edit: (p) => (editing = p),
        deleted: () => {
          selectedId = 0
          load()
        },
        error: (msg) => (error = msg),
      }),
    }
  }
  async function startWith(plan, fn) {
    try {
      const res = await fn(plan.id)
      select(plan.id, res.runId)
      load()
    } catch (err) {
      error = err?.code === 'running' ? t('backup.alreadyRunning') : errorText(err)
    }
  }

  let lang = $derived(currentLanguage())
  let planName = $derived(Object.fromEntries((data?.plans || []).map((p) => [p.id, p.name])))
  let running = $derived((data?.recentRuns || []).filter((r) => r.status === 'running'))
  let finished = $derived((data?.recentRuns || []).filter((r) => r.status !== 'running'))

  // runLabel benennt einen Lauf: Plan (bei Prüfung und Probe mit Art dahinter), sonst die Art.
  function runLabel(r) {
    const kind = r.kind || 'backup'
    const name = planName[r.planId]
    if (kind === 'backup') return name || t('backup.restore.title')
    const k = t('backup.run.kind.' + kind)
    return name ? name + ' / ' + k : r.repository ? r.repository + ' / ' + k : k
  }

  function go(e, page) {
    e.preventDefault()
    navigate(backupPath(page))
  }
</script>

<BackupBar page="" newLabel={t('backup.plan.add')} onnew={() => navigate(backupPath('plans', 'new=1'))}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
    <button class="bk-panel-btn" class:on={panelOpen} aria-pressed={panelOpen} title={t('backup.panel.toggle')} aria-label={t('backup.panel.toggle')} onclick={togglePanel}><Icon name="info" size={18} /></button>
  {/snippet}
</BackupBar>

<div class="bk-layout">
<div class="bk-main">
{#if error}<p class="error">{error}</p>{/if}
{#if info}<p class="bk-info">{info}</p>{/if}

{#if data}
  {#if !data.borgFound}
    <p class="bk-note danger">{t('backup.borgMissing')}</p>
  {:else if data.borgVersion}
    <p class="dim bk-small" style="margin: 0 0 12px">{t('backup.borgVersion', { version: data.borgVersion })}</p>
  {/if}

  {#if !data.selfProtected}
    <p class="bk-note danger">
      <strong>{t('backup.self.missingTitle')}</strong><br />{t('backup.self.missing')}
      <a href={backupPath('plans', 'new=1')} onclick={(e) => go(e, 'plans?new=1')}>{t('backup.plan.add')}</a>
    </p>
  {:else if !data.secretKeyFile}
    <p class="bk-note warn">{t('backup.self.envKey')}</p>
  {/if}
  <p class="dim bk-small" style="margin: 0 0 12px">
    <Icon name="info" size={14} /> <a href={backupPath('guide')} onclick={(e) => go(e, 'guide')}>{t('backup.guide.title')}</a>
  </p>

  {#if running.length}
    <h2>{t('backup.runningNow')}</h2>
    <div class="bk-list" style="margin-bottom: 20px">
      {#each running as r (r.id)}
        <button class="card bk-row running-row" onclick={() => openRunOf(r)}>
          <span class="bk-dot running"></span>
          <span class="bk-row-text">
            <strong>{runLabel(r)}</strong>
            <span class="dim bk-small">{t('backup.run.step.' + r.step)}{r.repository ? ' / ' + r.repository : ''}</span>
            {#if r.progress}
              <span class="bk-small">{t('backup.progressLine', { files: r.progress.files ?? 0, size: formatBytes(r.progress.originalSize ?? 0) })}</span>
              {#if r.progress.path}<span class="bk-mono dim">{r.progress.path}</span>{/if}
            {/if}
            <span class="bk-progress"><span></span></span>
          </span>
        </button>
      {/each}
    </div>
  {/if}

  <div class="bk-head">
    <h2>{t('backup.nav.plans')}</h2>
    <a href={backupPath('plans')} onclick={(e) => go(e, 'plans')}>{t('backup.managePlans')}</a>
  </div>

  {#if data.plans.length === 0}
    <div class="card bk-empty">
      <p>{t('backup.noPlans')}</p>
      <p class="dim bk-small">{t('backup.noPlansHint')}</p>
      <div class="bk-actions" style="justify-content: center">
        <button onclick={() => navigate(backupPath('keys'))}><Icon name="key" size={16} /> {t('backup.nav.keys')}</button>
        <button onclick={() => navigate(backupPath('repositories'))}><Icon name="archive" size={16} /> {t('backup.nav.repositories')}</button>
        <button class="accent" onclick={() => navigate(backupPath('plans', 'new=1'))}><Icon name="plus" size={16} /> {t('backup.plan.add')}</button>
      </div>
    </div>
  {:else}
    <!-- Pfeiltasten (lib/listnav.js): Pläne wählen wie ein Klick, Läufe nur Fokus. -->
    <div class="bk-tiles" use:listnav={{ grid: true }}>
      {#each data.plans as plan (plan.id)}
        {@const st = planState(plan, data.recentRuns, now)}
        {@const sum = summary(plan)}
        <div
          class="card bk-tile bk-pick"
          class:sel={selectedId === plan.id}
          data-nav
          role="button"
          tabindex="0"
          aria-pressed={selectedId === plan.id}
          onclick={() => select(plan.id)}
          oncontextmenu={(e) => planMenu(e, plan)}
          use:longpress={() => planMenu(null, plan)}
          onkeydown={(e) => (e.key === 'Enter' || e.key === ' ') && e.target === e.currentTarget && (e.preventDefault(), select(plan.id))}
        >
          <div class="bk-tile-head">
            <span class="bk-dot {dotClass(st)}" title={t('backup.state.' + st)}></span>
            <strong>{plan.name}</strong>
            <span class="dim bk-small">{t('backup.state.' + st)}</span>
          </div>
          <dl class="bk-facts">
            <dt>{t('backup.lastRun')}</dt>
            <dd>{plan.lastRun ? relativeTime(plan.lastRun, lang, now) : t('backup.state.never')}</dd>
            <dt>{t('backup.nextRun')}</dt>
            <dd>{plan.enabled && plan.nextRun ? relativeTime(plan.nextRun, lang, now) : scheduleText(plan.schedule, t, lang)}</dd>
            <dt>{t('backup.newestArchive')}</dt>
            <dd>{sum.newest ? relativeTime(sum.newest, lang, now) : '-'}</dd>
            <dt>{t('backup.size.original')}</dt>
            <dd>{formatBytes(sum.original)}</dd>
            <dt>{t('backup.size.deduplicated')}</dt>
            <dd>{formatBytes(sum.dedup)}</dd>
            <dt>{t('backup.archives')}</dt>
            <dd>{sum.archives}{plan.mode === 'perFolder' ? ' ' + t('backup.inRepos', { n: sum.count }) : ''}</dd>
            <dt>{t('backup.check.last')}</dt>
            <dd>
              {#if plan.lastCheck}
                {@const lc = latestRun(plan.id, data.recentRuns, 'check')}
                {relativeTime(plan.lastCheck, lang, now)}{#if lc && lc.status !== 'ok'}{' '}<span class:error={lc.status === 'failed'}>({t('backup.run.status.' + lc.status)})</span>{/if}
              {:else}{t('backup.check.never')}{/if}
            </dd>
          </dl>
          {#if st === 'error' && plan.lastError}<p class="error bk-small" style="margin: 0">{plan.lastError}</p>{/if}
          <div class="bk-actions">
            <button class="accent" disabled={plan.running || !data.borgFound} onclick={(e) => { e.stopPropagation(); start(plan) }}>
              <Icon name="play" size={16} /> {t('backup.runNow')}
            </button>
          </div>
        </div>
      {/each}
    </div>
  {/if}

  <h2>{t('backup.recentRuns')}</h2>
  <div class="bk-list" use:listnav={{ activate: false }}>
    {#each finished as r (r.id)}
      <button class="card bk-row run-row" data-nav onclick={() => openRunOf(r)}>
        <span class="bk-dot {runClass(r.status)}"></span>
        <span class="bk-row-text">
          <strong>{runLabel(r)}</strong>
          <span class="dim bk-small">{when(r.startedAt)}{r.repository ? ' / ' + r.repository : ''}</span>
          {#if r.message}<span class="bk-small" class:error={r.status === 'failed'}>{r.message}</span>{/if}
        </span>
        <span class="dim bk-small">{t('backup.run.status.' + r.status)}</span>
      </button>
    {:else}
      <p class="dim">{t('backup.noRuns')}</p>
    {/each}
  </div>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}
</div>

{#if data && (panelOpen || selected)}
  <PlanPanel
    plan={selected}
    {data}
    {now}
    {expand}
    onclose={closePanel}
    onchange={load}
    ondeleted={() => {
      selectedId = 0
      load()
    }}
  />
{/if}
</div>

{#if openRun}
  <RunDialog runId={openRun.id} title={openRun.title} onclose={() => (openRun = null)} onchange={load} />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editing && data}
  <PlanDialog
    plan={editing}
    repositories={data.repositories}
    onclose={() => (editing = null)}
    onsaved={() => {
      editing = null
      load()
    }}
  />
{/if}

<style>
  .run-row,
  .running-row {
    width: 100%;
    text-align: left;
    color: var(--text);
    background: var(--surface);
  }

  .run-row .error {
    margin: 0;
  }
</style>
