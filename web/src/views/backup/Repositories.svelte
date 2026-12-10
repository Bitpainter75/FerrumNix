<script>
  // Repositorys: Liste mit Zahlen und Zustand; vorhandene einbinden, neue anlegen, prüfen,
  // Schlüssel exportieren, Archive ansehen, Eintrag entfernen (das Repository selbst bleibt).
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import BackupBar from './BackupBar.svelte'
  import RepoDialog from './RepoDialog.svelte'
  import RunDialog from './RunDialog.svelte'
  import Menu from '../Menu.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listRepositories, getOverview, checkRepository, verifyRepository, deleteRepository, keyExportUrl, relativeTime, when, backupPath } from '../../lib/backup.js'
  import { formatBytes } from '../../lib/format.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'

  let repos = $state(null)
  let plans = $state([])
  let error = $state('')
  let info = $state('')
  let dialog = $state(null) // { repo } oder { init }
  let checking = $state(0)
  let openRun = $state(null)

  // borg check als Lauf mit Protokoll; full liest zusätzlich alle Daten (dauert lange, bei einer
  // Storage Box viel Verkehr).
  async function verify(r, full) {
    try {
      const res = await verifyRepository(r.id, full)
      openRun = { id: res.runId, title: r.name + ' / ' + t('backup.check.title') }
    } catch (err) {
      error = errorText(err)
    }
  }

  const verifyItems = (r) => [
    { icon: 'check', label: t('backup.check.quick'), action: () => verify(r, false) },
    { icon: 'search', label: t('backup.check.full'), action: () => verify(r, true) },
  ]

  async function load() {
    try {
      repos = await listRepositories()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(async () => {
    await load()
    plans = (await getOverview().catch(() => null))?.plans || []
  })

  async function check(r) {
    checking = r.id
    info = ''
    try {
      const res = await checkRepository(r.id)
      repos = repos.map((x) => (x.id === r.id ? res : x))
      info = res.lastError ? '' : t('backup.repo.checkOk', { name: r.name })
    } catch (err) {
      error = errorText(err)
    } finally {
      checking = 0
    }
  }

  async function remove(r) {
    if (!(await askConfirm(t('backup.repo.deleteConfirm', { name: r.name }), { danger: true }))) return
    try {
      await deleteRepository(r.id)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  function repoState(r) {
    if (r.lastError && (!r.lastOk || r.lastOk < r.lastCheck)) return 'error'
    if (r.lastOk) return 'ok'
    return 'idle'
  }

  // Kontextmenü eines Repositorys (Rechtsklick, auf dem Handy langes Drücken): dieselben
  // Aktionen wie die Knöpfe der Zeile.
  let ctx = $state(null)
  function repoMenu(e, r) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : r.name,
      key: r.id,
      items: [
        { icon: 'clock', label: t('backup.nav.archives'), action: () => navigate(backupPath('archives', 'repo=' + r.id)) },
        { icon: 'refresh', label: t('backup.repo.check'), disabled: checking === r.id, action: () => check(r) },
        ...verifyItems(r),
        { icon: 'key', label: t('backup.repo.keyExport'), href: keyExportUrl(r.id) },
        { icon: 'edit', label: t('backup.edit'), action: () => (dialog = { repo: r }) },
        { divider: true },
        { icon: 'trash', label: t('backup.repo.remove'), danger: true, action: () => remove(r) },
      ],
    }
  }

  let lang = $derived(currentLanguage())
  const planName = (id) => plans.find((p) => p.id === id)?.name || ''
</script>

<BackupBar
  page="repositories"
  newLabel={t('backup.repo.new')}
  newItems={[
    { icon: 'plus', label: t('backup.repo.create'), action: () => (dialog = { init: true }) },
    { icon: 'link', label: t('backup.repo.attach'), action: () => (dialog = { init: false }) },
  ]}
>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</BackupBar>
<p class="dim bk-small bk-intro">{t('backup.repo.intro')}</p>
{#if error}<p class="error">{error}</p>{/if}
{#if info}<p class="bk-info">{info}</p>{/if}

{#if repos}
  <div class="bk-list">
    {#each repos as r (r.id)}
      {@const st = repoState(r)}
      <div class="card bk-row hover-pick" class:ctx-on={ctx?.key === r.id} role="group" oncontextmenu={(e) => repoMenu(e, r)} use:longpress={() => repoMenu(null, r)}>
        <span class="bk-dot {st}"></span>
        <div class="bk-row-text">
          <strong>{r.name}</strong>
          <span class="bk-mono dim">{r.url}</span>
          <span class="bk-small">
            {t('backup.repo.stats', { n: r.archives ?? 0, original: formatBytes(r.sizeOriginal ?? 0), dedup: formatBytes(r.sizeDeduplicated ?? 0) })}{r.newestArchiveAt ? ', ' + t('backup.repo.newest', { when: relativeTime(r.newestArchiveAt, lang) }) : ''}
          </span>
          {#if r.planId}<span class="dim bk-small">{t('backup.repo.ofPlan', { name: planName(r.planId) })}</span>{/if}
          {#if st === 'error'}<span class="error bk-small" style="margin: 0">{r.lastError}</span>
          {:else if r.lastCheck}<span class="dim bk-small">{t('backup.repo.lastCheck', { when: when(r.lastCheck) })}</span>{/if}
        </div>
        <div class="bk-row-actions">
          <button title={t('backup.nav.archives')} onclick={() => navigate(backupPath('archives', 'repo=' + r.id))}><Icon name="clock" size={16} /></button>
          <button title={t('backup.repo.check')} disabled={checking === r.id} onclick={() => check(r)}><Icon name="refresh" size={16} /></button>
          <Menu items={verifyItems(r)} align="right" header={t('backup.check.now')} label={t('backup.check.now')}>
            {#snippet trigger()}<span class="menu-btn" title={t('backup.check.now')}><Icon name="check" size={16} /></span>{/snippet}
          </Menu>
          <a title={t('backup.repo.keyExport')} href={keyExportUrl(r.id)} download><Icon name="key" size={16} /></a>
          <button title={t('backup.edit')} onclick={() => (dialog = { repo: r })}><Icon name="edit" size={16} /></button>
          <button title={t('backup.repo.remove')} onclick={() => remove(r)}><Icon name="trash" size={16} /></button>
        </div>
      </div>
    {:else}
      <div class="card bk-empty dim">{t('backup.repo.none')}</div>
    {/each}
  </div>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if openRun}
  <RunDialog runId={openRun.id} title={openRun.title} onclose={() => (openRun = null)} onchange={load} />
{/if}

{#if dialog}
  <RepoDialog
    repo={dialog.repo || null}
    init={!!dialog.init}
    onclose={() => (dialog = null)}
    onsaved={() => {
      dialog = null
      load()
    }}
  />
{/if}

<style>
  /* Auslöser des Menüs "Jetzt prüfen" wie die Knöpfe daneben (Rahmen, Fläche, Abstand). */
  .menu-btn {
    display: inline-flex;
    align-items: center;
    padding: 7px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }

  .menu-btn:hover {
    border-color: var(--accent);
  }
</style>
