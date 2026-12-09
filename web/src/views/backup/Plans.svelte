<script>
  // Pläne: Liste mit Zustand und Zeitplan, Anlegen, sofort sichern, Bearbeiten. Ein Klick auf
  // einen Plan wählt ihn, die Detailleiste rechts (PlanPanel, wie in der Übersicht) zeigt Zustand,
  // Repositorys, Prüfen, Probe-Wiederherstellung, Löschen und den Verlauf der Läufe. "?new=1" in
  // der Adresse öffnet gleich den Dialog für einen neuen Plan, "?plan=&run=" wählt Plan und Lauf.
  import { onMount, onDestroy, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { planMenuItems } from './planmenu.js'
  import PlanDialog from './PlanDialog.svelte'
  import PlanPanel from './PlanPanel.svelte'
  import BackupBar from './BackupBar.svelte'
  import { getOverview, runPlan, planState, dotClass, relativeTime, scheduleText, backupPath, planIdsOfQuery } from '../../lib/backup.js'
  import { navigate, route } from '../../lib/router.svelte.js'
  import { loadPref, savePref } from '../../lib/theme.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  let { query = '' } = $props()

  let data = $state(null)
  let error = $state('')
  let editing = $state(null) // null, 'new' oder ein Plan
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
    // Wie die Übersicht: läuft etwas, öfter nachsehen, damit Zustand und Leiste mitgehen.
    const busy = data && data.plans.some((p) => p.running)
    timer = setTimeout(load, busy ? 2000 : 30000)
  }

  onMount(async () => {
    await load()
    if (route.current.rest.includes('new=1')) {
      editing = 'new'
      navigate(backupPath('plans'))
    }
  })
  onDestroy(() => {
    stopped = true
    clearTimeout(timer)
  })

  function select(id, run = 0) {
    selectedId = id
    expand = run ? { run } : null
    if (!panelOpen) {
      panelOpen = true
      savePref('backupDetail', true)
    }
  }

  function closePanel() {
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

  $effect(() => {
    const q = planIdsOfQuery(query)
    untrack(() => {
      if (q.plan) select(q.plan, q.run)
    })
  })

  async function start(plan) {
    try {
      const res = await runPlan(plan.id)
      select(plan.id, res.runId)
      load()
    } catch (err) {
      error = err?.code === 'running' ? t('backup.alreadyRunning') : errorText(err)
    }
  }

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
  let selected = $derived(data?.plans.find((p) => p.id === selectedId) || null)
  const repoName = (id) => data?.repositories.find((r) => r.id === id)?.name || '?'
  const stop = (e) => e.stopPropagation()
</script>

<BackupBar page="plans" newLabel={t('backup.plan.add')} onnew={() => (editing = 'new')}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
    <button class="bk-panel-btn" class:on={panelOpen} aria-pressed={panelOpen} title={t('backup.panel.toggle')} aria-label={t('backup.panel.toggle')} onclick={togglePanel}><Icon name="info" size={18} /></button>
  {/snippet}
</BackupBar>

<div class="bk-layout">
  <div class="bk-main">
    <p class="dim bk-small bk-intro">{t('backup.plan.intro')}</p>
    {#if error}<p class="error">{error}</p>{/if}

    {#if data}
      <div class="bk-list" use:listnav>
        {#each data.plans as plan (plan.id)}
          {@const st = planState(plan, data.recentRuns, now)}
          <div
            class="card bk-row bk-pick"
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
            <span class="bk-dot {dotClass(st)}" title={t('backup.state.' + st)}></span>
            <div class="bk-row-text">
              <strong>{plan.name}</strong>
              <span class="dim bk-small">
                {plan.mode === 'single' ? t('backup.plan.toRepo', { name: repoName(plan.repositoryId) }) : t('backup.plan.perFolderTo', { url: plan.base?.url || '' })}
              </span>
              <span class="dim bk-small">
                {scheduleText(plan.schedule, t, lang)}{plan.enabled && plan.nextRun ? ', ' + t('backup.nextRunAt', { when: relativeTime(plan.nextRun, lang, now) }) : ''}{plan.enabled ? '' : ', ' + t('backup.state.off')}
              </span>
              {#if plan.lastError && st === 'error'}<span class="error bk-small" style="margin: 0">{plan.lastError}</span>{/if}
            </div>
            <div class="bk-row-actions">
              <button title={t('backup.runNow')} aria-label={t('backup.runNow')} disabled={plan.running || !data.borgFound} onclick={(e) => { stop(e); start(plan) }}><Icon name="play" size={16} /></button>
              <button title={t('backup.edit')} aria-label={t('backup.edit')} onclick={(e) => { stop(e); editing = plan }}><Icon name="edit" size={16} /></button>
            </div>
          </div>
        {:else}
          <div class="card bk-empty dim">{t('backup.noPlans')}</div>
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

{#if editing && data}
  <PlanDialog
    plan={editing === 'new' ? null : editing}
    repositories={data.repositories}
    onclose={() => (editing = null)}
    onsaved={() => {
      editing = null
      load()
    }}
  />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}
