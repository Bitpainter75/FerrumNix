<script>
  // Unterschied zwischen zwei Archiven eines Repositorys (eigene Seite unter
  // /m/backup/archives/diff?repo&older&newer). Der Vergleich läuft auf dem Server im Hintergrund
  // (borg diff) und liegt danach im Zwischenspeicher. Oben die Zahlen, darunter die Ordner mit
  // den meisten Änderungen (ein Klick grenzt auf den Ordner ein), dann die Einträge mit Art,
  // Pfad und Größenänderung; geänderte Dateien lassen sich aus einem der beiden Archive in einen
  // neuen Ordner der Ablage wiederherstellen.
  import { onDestroy, onMount, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import BackupBar from './BackupBar.svelte'
  import ToolMenu from '../ToolMenu.svelte'
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import MoveDialog from '../files/MoveDialog.svelte'
  import RunDialog from './RunDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { backupPath, backupError, restoreArchive, when, fmtDuration } from '../../lib/backup.js'
  import { startDiff, getDiff, cancelDiff, diffEntries, diffTree, changeKinds, sizeChange, crumbs, relPath, restoreSources, barShare } from '../../lib/backupdiff.js'
  import { get } from '../../lib/api.js'
  import { formatBytes } from '../../lib/format.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  let { repoId = 0, older = '', newer = '' } = $props()

  const pageSize = 200

  let diff = $state(null)
  let error = $state('')
  let timer = null
  let root = $state(null) // oberster Ordner mit Änderungen (Ordner darüber entfallen)
  let dir = $state('')
  let tree = $state(null)
  let items = $state([])
  let total = $state(0)
  let loadingList = $state(false)
  let changes = $state([]) // gewählte Arten, leer heißt alle
  let sortKey = $state('path')
  let desc = $state(false)
  // Sortierung je Konto gemerkt (viewprefs, Schlüssel backup:diff).
  const sortPref = useSectionViewPref('backup:diff', { view: 'list', sort: 'path', desc: false }, (p) => {
    sortKey = p.sort
    desc = p.desc
  })
  let query = $state('')
  let areas = $state([])
  let restoring = $state(null) // {archive, path}
  let openRun = $state(null)
  let current = $state('') // gewählter Eintrag
  let seq = 0

  $effect(() => useSectionSearch('backup-diff', () => t('search.in', { area: t('backup.diff.title') }), (v) => {
    query = v
  }))

  onMount(start)
  onDestroy(() => clearTimeout(timer))

  async function start() {
    error = ''
    diff = null
    if (!repoId || !older || !newer) {
      error = t('backup.diff.missing')
      return
    }
    try {
      diff = await startDiff(repoId, older, newer)
      follow()
    } catch (err) {
      error = backupError(err, errorText)
    }
  }

  // follow fragt den Stand ab, solange der Vergleich läuft.
  function follow() {
    clearTimeout(timer)
    if (diff?.status === 'running') {
      timer = setTimeout(async () => {
        try {
          diff = await getDiff(diff.id)
        } catch (err) {
          error = backupError(err, errorText)
          return
        }
        follow()
      }, 1000)
    } else if (diff?.status === 'ok') {
      loadRoot()
    }
  }

  async function stop() {
    try {
      await cancelDiff(diff.id)
      diff = await getDiff(diff.id)
    } catch (err) {
      error = backupError(err, errorText)
    }
  }

  async function loadRoot() {
    try {
      const tr = await diffTree(diff.id, { auto: true })
      root = tr.dir
      dir = tr.dir
    } catch (err) {
      error = backupError(err, errorText)
    }
  }

  // Baum und Liste neu laden, wenn sich Ordner, Filter, Suche oder Sortierung ändern.
  $effect(() => {
    if (root === null || diff?.status !== 'ok') return
    const params = { dir, change: [...changes], q: query.trim() }
    const sort = { sortKey, desc }
    untrack(() => reload(params, sort))
  })

  async function reload(params, sort) {
    const n = ++seq
    loadingList = true
    try {
      const [tr, page] = await Promise.all([
        diffTree(diff.id, params),
        diffEntries(diff.id, { ...params, sort: sort.sortKey, desc: sort.desc, offset: 0, limit: pageSize }),
      ])
      if (n !== seq) return
      tree = tr
      items = page.items
      total = page.total
      error = ''
    } catch (err) {
      if (n === seq) error = backupError(err, errorText)
    } finally {
      if (n === seq) loadingList = false
    }
  }

  async function more() {
    const n = seq
    loadingList = true
    try {
      const page = await diffEntries(diff.id, { dir, change: [...changes], q: query.trim(), sort: sortKey, desc, offset: items.length, limit: pageSize })
      if (n !== seq) return
      items = [...items, ...page.items]
      total = page.total
    } catch (err) {
      error = backupError(err, errorText)
    } finally {
      if (n === seq) loadingList = false
    }
  }

  function toggleChange(c) {
    changes = changes.includes(c) ? changes.filter((x) => x !== c) : [...changes, c]
  }

  let filterItems = $derived([
    ...changeKinds.map((c) => ({ label: t('backup.diff.change.' + c), active: changes.includes(c), action: () => toggleChange(c) })),
    { divider: true },
    { icon: 'close', label: t('backup.diff.filterAll'), action: () => (changes = []) },
  ])

  // Die Kacheln der Zahlen filtern: ein Klick zeigt nur diese Arten, ein zweiter wieder alle.
  const only = (...kinds) => changes.length === kinds.length && kinds.every((k) => changes.includes(k))
  function setOnly(kinds) {
    changes = only(...kinds) ? [] : kinds
  }

  function pickSort(id) {
    if (sortKey === id) desc = !desc
    else {
      sortKey = id
      desc = id === 'size'
    }
    sortPref.save({ sort: sortKey, desc })
  }

  async function askRestore(entry, which) {
    if (!areas.length) areas = await get('/m/files/areas').catch(() => [])
    restoring = { archive: which === 'older' ? older : newer, path: entry.path }
  }

  async function doRestore(areaId, path) {
    const r = restoring
    restoring = null
    try {
      const res = await restoreArchive(repoId, r.archive, [r.path], areaId, path)
      openRun = { id: res.runId, title: t('backup.restore.title') }
    } catch (err) {
      error = backupError(err, errorText)
    }
  }

  // Kontextmenü eines Eintrags (Rechtsklick, auf dem Handy langes Drücken): wählt ihn wie ein
  // Klick und bietet die Knöpfe zum Wiederherstellen. Ohne Quelle nur die Wahl.
  let ctx = $state(null)
  function entryMenu(ev, e) {
    ev?.preventDefault()
    current = e.path
    const src = restoreSources(e)
    const items = []
    if (src.older) items.push({ icon: 'restore', label: t('backup.diff.restoreOlder'), action: () => askRestore(e, 'older') })
    if (src.newer) items.push({ icon: 'restore', label: t('backup.diff.restoreNewer'), action: () => askRestore(e, 'newer') })
    if (!items.length) return
    ctx = { x: ev ? ev.clientX : null, y: ev ? ev.clientY : null, title: ev ? '' : relPath(e.path, dir).name, items }
  }

  function back() {
    navigate(backupPath('archives', 'repo=' + repoId))
  }

  let s = $derived(diff?.summary)
  let others = $derived(s ? s.mode + s.owner + s.time + s.other : 0)
  let trail = $derived(root === null ? [] : crumbs(root, dir, t('backup.diff.allFolders')))
  let maxFolder = $derived(tree ? Math.max(1, ...tree.folders.map((f) => f.counts.total)) : 1)
  let ownArea = $derived(areas.find((a) => a.own) ?? areas[0])
  let filtered = $derived(changes.length > 0)
  const statusText = (d) => (d.message === 'archive_missing' ? t('backup.diff.archiveMissing') : d.status === 'cancelled' ? t('backup.diff.cancelled') : t('backup.diff.failed', { message: d.message || '' }))
</script>

<BackupBar page="archives" detail={t('backup.diff.title')} onback={back} tools={diff?.status === 'ok' ? diffTools : null} />
{#snippet diffTools()}
  <ToolMenu icon="filter" label={t('filter.title')} items={filterItems} highlight={filtered} />
  <SortMenu fields={[{ id: 'path', label: t('backup.diff.sortPath') }, { id: 'size', label: t('backup.diff.sortSize') }]} key={sortKey} {desc} onpick={pickSort} />
{/snippet}

{#if error}<p class="error">{error}</p>{/if}

<div class="card bk-row pair">
  <Icon name="diff" size={20} />
  <dl class="bk-facts names">
    <dt>{t('backup.diff.older')}</dt><dd class="bk-mono">{older}</dd>
    <dt>{t('backup.diff.newer')}</dt><dd class="bk-mono">{newer}</dd>
    {#if diff?.status === 'ok' && diff.finishedAt}<dt>{t('backup.diff.compared')}</dt><dd>{when(diff.finishedAt)}</dd>{/if}
  </dl>
</div>

{#if diff?.status === 'running'}
  <div class="card running">
    <div class="bk-progress"><span></span></div>
    <p>{t('backup.diff.running', { n: diff.entries, time: fmtDuration(diff.elapsed) })}</p>
    <p class="dim bk-small">{t('backup.diff.runningHint')}</p>
    <div class="bk-actions"><button onclick={stop}><Icon name="close" size={16} /> {t('backup.diff.cancel')}</button></div>
  </div>
{:else if diff && diff.status !== 'ok'}
  <div class="card running">
    <p class="error">{statusText(diff)}</p>
    <div class="bk-actions"><button onclick={start}><Icon name="refresh" size={16} /> {t('backup.diff.retry')}</button></div>
  </div>
{:else if diff?.status === 'ok' && s}
  <div class="sums">
    <button class="card sum added" class:on={only('added')} onclick={() => setOnly(['added'])}><strong>{s.added}</strong><span>{t('backup.diff.sumAdded')}</span>{#if s.dirsAdded}<small class="dim">{t('backup.diff.dirs', { n: s.dirsAdded })}</small>{/if}</button>
    <button class="card sum removed" class:on={only('removed')} onclick={() => setOnly(['removed'])}><strong>{s.removed}</strong><span>{t('backup.diff.sumRemoved')}</span>{#if s.dirsRemoved}<small class="dim">{t('backup.diff.dirs', { n: s.dirsRemoved })}</small>{/if}</button>
    <button class="card sum modified" class:on={only('modified')} onclick={() => setOnly(['modified'])}><strong>{s.modified}</strong><span>{t('backup.diff.sumModified')}</span></button>
    <button class="card sum" class:on={only('mode', 'owner', 'time', 'other')} onclick={() => setOnly(['mode', 'owner', 'time', 'other'])}><strong>{others}</strong><span>{t('backup.diff.sumOther')}</span></button>
    <div class="card sum"><strong>+{formatBytes(s.bytesAdded)}</strong><span>{t('backup.diff.bytesAdded')}</span></div>
    <div class="card sum"><strong>-{formatBytes(s.bytesRemoved)}</strong><span>{t('backup.diff.bytesRemoved')}</span></div>
  </div>
  {#if diff.truncated}<p class="bk-note warn">{t('backup.diff.truncated', { n: diff.entries })}</p>{/if}

  {#if diff.entries === 0}
    <div class="card bk-empty dim">{t('backup.diff.none')}</div>
  {:else}
    <div class="card where">
      <nav class="trail" aria-label={t('backup.diff.folders')}>
        {#each trail as c, i (c.path)}
          {#if i > 0}<span class="dim">/</span>{/if}
          <button class="crumb" class:current={c.path === dir} onclick={() => (dir = c.path)}>{c.name}</button>
        {/each}
      </nav>
      {#if tree?.folders.length}
        <div class="folders" use:listnav={{ activate: false }}>
          {#each tree.folders as f (f.path)}
            <button class="folder" data-nav onclick={() => (dir = f.path)} title={f.path}>
              <Icon name="folder" size={18} />
              <span class="fname">{f.name}</span>
              {#if f.change === 'added' || f.change === 'removed'}<span class="badge {f.change}">{t('backup.diff.change.' + f.change)}</span>{/if}
              <span class="bar"><span style:width={barShare(f.counts.total, maxFolder) + '%'}></span></span>
              <span class="chips">
                {#if f.counts.added}<span class="chip added" title={t('backup.diff.sumAdded')}>+{f.counts.added}</span>{/if}
                {#if f.counts.removed}<span class="chip removed" title={t('backup.diff.sumRemoved')}>-{f.counts.removed}</span>{/if}
                {#if f.counts.modified}<span class="chip modified" title={t('backup.diff.sumModified')}>{f.counts.modified}</span>{/if}
                {#if f.counts.other}<span class="chip" title={t('backup.diff.sumOther')}>{f.counts.other}</span>{/if}
              </span>
            </button>
          {/each}
        </div>
        {#if tree.truncated}<p class="dim bk-small">{t('backup.diff.foldersTruncated')}</p>{/if}
      {/if}
    </div>

    <div class="card list">
      <div class="list-head">
        <strong>{t('backup.diff.entries', { n: total })}</strong>
        {#if loadingList}<span class="dim bk-small">{t('app.loading')}</span>{/if}
      </div>
      <div class="rows" role="listbox" aria-label={t('backup.diff.title')} use:listnav={{ activate: (el) => (current = el.dataset.path) }}>
        {#each items as e (e.path)}
          {@const rp = relPath(e.path, dir)}
          {@const src = restoreSources(e)}
          <div class="entry" class:sel={current === e.path} data-nav data-path={e.path} tabindex="-1" role="option" aria-selected={current === e.path} onclick={() => (current = e.path)} onkeydown={() => {}} oncontextmenu={(ev) => entryMenu(ev, e)} use:longpress={() => entryMenu(null, e)}>
            <span class="badge {e.change}">{t('backup.diff.change.' + e.change)}</span>
            <Icon name={e.isDir ? 'folder' : e.isLink ? 'link' : 'file'} size={16} />
            <span class="path" title={e.path}>
              <span class="ename">{rp.name}</span>
              {#if rp.folder}<span class="dim bk-small efolder">{rp.folder}</span>{/if}
              {#if e.newMode}<span class="dim bk-small">{t('backup.diff.modeChange', { old: e.oldMode, new: e.newMode })}</span>{/if}
              {#if e.newOwner}<span class="dim bk-small">{t('backup.diff.ownerChange', { old: e.oldOwner, new: e.newOwner })}</span>{/if}
            </span>
            <span class="size bk-small">{sizeChange(e, formatBytes)}</span>
            <span class="acts">
              {#if src.older}<button title={t('backup.diff.restoreOlder')} aria-label={t('backup.diff.restoreOlder')} onclick={(ev) => { ev.stopPropagation(); askRestore(e, 'older') }}><Icon name="restore" size={16} /><span class="lbl">{t('backup.diff.olderShort')}</span></button>{/if}
              {#if src.newer}<button title={t('backup.diff.restoreNewer')} aria-label={t('backup.diff.restoreNewer')} onclick={(ev) => { ev.stopPropagation(); askRestore(e, 'newer') }}><Icon name="restore" size={16} /><span class="lbl">{t('backup.diff.newerShort')}</span></button>{/if}
            </span>
          </div>
        {:else}
          <p class="dim" style="padding: 8px">{loadingList ? t('app.loading') : t('backup.diff.noMatch')}</p>
        {/each}
      </div>
      {#if items.length < total}
        <div class="bk-actions more"><button disabled={loadingList} onclick={more}>{t('backup.diff.more', { n: total - items.length })}</button></div>
      {/if}
    </div>
  {/if}
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if restoring && ownArea}
  <MoveDialog
    {areas}
    startArea={ownArea.id}
    startPath=""
    copy={false}
    count={1}
    title={t('backup.restore.to')}
    confirmLabel={t('backup.restore.here')}
    onclose={() => (restoring = null)}
    onconfirm={doRestore}
  />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if openRun}
  <RunDialog runId={openRun.id} title={openRun.title} onclose={() => (openRun = null)} />
{/if}

<style>
  .pair {
    margin-bottom: 12px;
  }

  .names {
    flex: 1;
    margin: 0;
  }

  .running {
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .running p {
    margin: 0;
  }

  .sums {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 8px;
    margin-bottom: 12px;
  }

  .sum {
    padding: 10px 14px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  button.sum {
    text-align: left;
    color: var(--text);
    cursor: pointer;
  }

  button.sum:hover,
  button.sum.on {
    border-color: var(--accent);
  }

  .sum strong {
    font-size: 1.3rem;
    white-space: nowrap;
  }

  .sum.added strong {
    color: var(--ok);
  }

  .sum.removed strong {
    color: var(--danger);
  }

  .sum.modified strong {
    color: var(--accent);
  }

  .where,
  .list {
    padding: 12px 14px;
    margin-bottom: 12px;
  }

  .trail {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    margin-bottom: 8px;
  }

  .crumb {
    border: none;
    background: none;
    padding: 2px 4px;
    color: var(--text-dim);
  }

  .crumb.current {
    color: var(--text);
    font-weight: 600;
  }

  .folders {
    display: flex;
    flex-direction: column;
    max-height: 280px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .folder {
    display: flex;
    align-items: center;
    gap: 8px;
    border: none;
    border-bottom: 1px solid var(--border);
    border-radius: 0;
    background: none;
    padding: 6px 10px;
    color: var(--text);
    text-align: left;
    min-width: 0;
  }

  .folder:hover,
  .folder:focus-visible {
    background: var(--accent-soft);
  }

  .fname {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .bar {
    flex: 1;
    min-width: 40px;
    height: 6px;
    border-radius: 3px;
    background: var(--surface-3);
    overflow: hidden;
  }

  .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
  }

  .chips {
    display: flex;
    gap: 4px;
    flex: none;
  }

  .chip,
  .badge {
    font-size: 0.78rem;
    padding: 1px 6px;
    border-radius: 6px;
    background: var(--surface-3);
    color: var(--text-dim);
    white-space: nowrap;
  }

  .chip.added,
  .badge.added {
    background: color-mix(in srgb, var(--ok) 20%, transparent);
    color: var(--ok);
  }

  .chip.removed,
  .badge.removed {
    background: color-mix(in srgb, var(--danger) 20%, transparent);
    color: var(--danger);
  }

  .chip.modified,
  .badge.modified {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .list-head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 8px;
  }

  .rows {
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .entry {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    min-width: 0;
    outline: none;
  }

  .entry.sel,
  .entry:focus-visible {
    background: var(--accent-soft);
  }

  .entry .badge {
    flex: none;
    min-width: 76px;
    text-align: center;
  }

  .path {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .path > * {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .size {
    flex: none;
    font-family: var(--font-mono);
    white-space: nowrap;
  }

  .acts {
    flex: none;
    display: flex;
    gap: 4px;
  }

  .acts button {
    padding: 4px 8px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .more {
    margin-top: 10px;
  }

  @media (max-width: 900px) {
    .entry {
      flex-wrap: wrap;
    }
    .path {
      flex-basis: calc(100% - 130px);
    }
    .size,
    .acts {
      margin-left: auto;
    }
  }
</style>
