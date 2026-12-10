<script>
  // Archive eines Repositorys: Liste, ein Archiv als Dateibaum (Ebene für Ebene geladen),
  // Mehrfachauswahl, Wiederherstellen in einen neuen Ordner der Ablage, Archiv löschen. Liste und
  // Ebenen kommen aus dem Zwischenspeicher des Servers und zusätzlich aus archiveMemo (Zurück aus
  // einem Vergleich zeigt die Liste sofort); Aktualisieren in der Leiste holt neu bei Borg.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import BackupBar from './BackupBar.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import RunDialog from './RunDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listRepositories, listArchives, listArchive, deleteArchive, restoreArchive, minimalSelection, childName, when, backupPath, relativeTime, archiveMemo, memoKey, remember, forgetRepo } from '../../lib/backup.js'
  import { get } from '../../lib/api.js'
  import { formatBytes } from '../../lib/format.js'
  import { askConfirm, askChoice } from '../../lib/ask.svelte.js'
  import { previousArchive, orderPair, diffPath } from '../../lib/backupdiff.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'

  let { repoId = 0 } = $props()

  let repos = $state([])
  let archives = $state(null)
  let error = $state('')
  let info = $state('')
  let archive = $state(null) // geöffnetes Archiv
  let children = $state({}) // Pfad im Archiv: Liste der Einträge
  let expanded = $state(new Set())
  let loading = $state(new Set())
  let selected = $state(new Set())
  let areas = $state([])
  let restoring = $state(false)
  let openRun = $state(null)
  // Stand der Liste bzw. der zuletzt geladenen Ebene: {cachedAt, busy}
  let listStand = $state(null)
  let dirStand = $state(null)
  let lang = $derived(currentLanguage())
  // Jede Minute neu zeichnen, damit "vor 3 Min." mitläuft.
  let tick = $state(Date.now())
  onMount(() => {
    const id = setInterval(() => (tick = Date.now()), 60000)
    return () => clearInterval(id)
  })

  onMount(async () => {
    try {
      repos = await listRepositories()
    } catch (err) {
      error = errorText(err)
      return
    }
    // Erst nach einer Wahl laden (Patrick, 2026-12-01): das Auflisten dauert bei einer Storage
    // Box einige Sekunden. Ein Link mit repo= (etwa aus der Liste der Repositorys) lädt sofort.
    if (repoId) loadArchives()
  })

  // loadArchives zeigt einen Stand aus dem Speicher der Seite sofort und fragt danach den Server
  // (ohne fresh aus seinem Zwischenspeicher, also ohne Borg).
  async function loadArchives(fresh = false) {
    const id = repoId
    const key = memoKey(id)
    const memo = fresh ? null : archiveMemo.get(key)
    if (memo) {
      archives = memo.archives
      listStand = memo.stand
    } else if (!fresh) {
      archives = null
    }
    try {
      const res = await listArchives(id, fresh)
      if (id !== repoId) return
      const list = (res.archives || []).sort((a, b) => String(b.start).localeCompare(String(a.start)))
      const stand = { cachedAt: res.cachedAt, busy: res.busy }
      remember(key, { archives: list, stand })
      archives = list
      listStand = stand
      error = ''
    } catch (err) {
      if (!memo) archives = []
      error = errorText(err)
    }
  }

  async function loadDir(path, fresh = false) {
    const name = archive.name
    const key = memoKey(repoId, name, path)
    const memo = fresh ? null : archiveMemo.get(key)
    if (memo) {
      children = { ...children, [path]: memo.entries }
      dirStand = memo.stand
      return
    }
    loading = new Set([...loading, path])
    try {
      const res = await listArchive(repoId, name, path, fresh)
      const list = res.entries || []
      list.sort((a, b) => (a.type === 'd') !== (b.type === 'd') ? (a.type === 'd' ? -1 : 1) : a.path.localeCompare(b.path))
      const stand = { cachedAt: res.cachedAt, busy: res.busy }
      remember(key, { entries: list, stand })
      if (archive?.name !== name) return
      children = { ...children, [path]: list }
      dirStand = stand
    } catch (err) {
      error = errorText(err)
    } finally {
      const l = new Set(loading)
      l.delete(path)
      loading = l
    }
  }

  // refresh holt neu bei Borg: im geöffneten Archiv die Wurzel (ein Aufruf liefert die Ebenen
  // darunter mit) und danach die aufgeklappten Ordner, sonst die Liste.
  async function refresh() {
    if (!archive) {
      await loadArchives(true)
      return
    }
    await loadDir('', true)
    for (const p of expanded) {
      archiveMemo.delete(memoKey(repoId, archive.name, p))
      await loadDir(p)
    }
  }

  function standText(stand) {
    if (!stand?.cachedAt) return ''
    void tick
    return t('backup.archive.asOf', { when: relativeTime(stand.cachedAt, lang) }) + (stand.busy ? ' ' + t('backup.archive.busy') : '')
  }

  function openArchive(a) {
    archive = a
    children = {}
    expanded = new Set()
    selected = new Set()
    info = ''
    dirStand = null
    loadDir('')
  }

  function toggle(e) {
    const s = new Set(expanded)
    if (s.has(e.path)) s.delete(e.path)
    else {
      s.add(e.path)
      if (!children[e.path]) loadDir(e.path)
    }
    expanded = s
  }

  function select(path, on) {
    const s = new Set(selected)
    if (on) s.add(path)
    else s.delete(path)
    selected = s
  }

  // Ein Eintrag gilt als gewählt, wenn er selbst oder ein Elternordner gewählt ist.
  function isSelected(path) {
    for (const p of selected) if (path === p || path.startsWith(p + '/')) return true
    return false
  }

  // rows ist der sichtbare Baum als flache Liste mit Tiefe.
  function rows(path, depth, out = []) {
    for (const e of children[path] || []) {
      out.push({ e, depth })
      if (e.type === 'd' && expanded.has(e.path)) rows(e.path, depth + 1, out)
    }
    return out
  }

  let visible = $derived(archive ? rows('', 0) : [])
  let top = $derived(children[''] || [])
  let allTop = $derived(top.length > 0 && top.every((e) => selected.has(e.path)))
  let chosen = $derived(minimalSelection([...selected]))

  function toggleAll() {
    selected = allTop ? new Set() : new Set(top.map((e) => e.path))
  }

  async function startRestore() {
    if (!areas.length) areas = await get('/m/files/areas').catch(() => [])
    restoring = true
  }

  async function doRestore(areaId, path) {
    restoring = false
    try {
      const res = await restoreArchive(repoId, archive.name, chosen, areaId, path)
      openRun = { id: res.runId, title: t('backup.restore.title') }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(a) {
    if (!(await askConfirm(t('backup.archive.deleteConfirm', { name: a.name }), { danger: true, okLabel: t('backup.archive.delete') }))) return
    try {
      await deleteArchive(repoId, a.name)
      forgetRepo(repoId)
      if (archive?.name === a.name) archive = null
      info = t('backup.archive.deleted', { name: a.name })
      await loadArchives()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Unterschied zum vorherigen Archiv derselben Reihe bzw. zu einem frei gewählten.
  function diffPrevious(a) {
    const prev = previousArchive(archives, a)
    if (prev) navigate(diffPath(repoId, prev.name, a.name))
  }

  async function compareWith(a) {
    const others = archives.filter((x) => x.name !== a.name)
    if (!others.length) return
    const i = await askChoice(t('backup.diff.compareTitle'), t('backup.diff.compareText', { name: a.name }),
      others.map((x) => x.name + (x.start ? ' (' + fmtStart(x.start) + ')' : '')), { okLabel: t('backup.diff.compare') })
    if (i < 0) return
    const [o, n] = orderPair(a, others[i])
    navigate(diffPath(repoId, o.name, n.name))
  }

  // Kontextmenüs (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen wie die Knöpfe
  // einer Archivzeile bzw. das Kästchen eines Eintrags im geöffneten Archiv.
  let ctx = $state(null)
  function showMenu(e, title, items, key = title) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : title, items, key }
  }

  function archiveMenu(e, a) {
    const prev = previousArchive(archives, a)
    showMenu(e, a.name, [
      { icon: 'folder', label: t('backup.archive.open'), action: () => openArchive(a) },
      { icon: 'diff', label: t('backup.diff.toPrevious'), disabled: !prev, action: () => diffPrevious(a) },
      { icon: 'columns', label: t('backup.diff.compareWith'), disabled: archives.length < 2, action: () => compareWith(a) },
      { divider: true },
      { icon: 'trash', label: t('backup.archive.delete'), danger: true, action: () => remove(a) },
    ])
  }

  // Eintrag im Archiv: wählen bzw. abwählen und nur diesen Eintrag wiederherstellen. Ist ein
  // Elternordner gewählt, lässt sich der Eintrag wie beim Kästchen nicht einzeln abwählen.
  function entryMenu(ev, e) {
    const own = selected.has(e.path)
    const inherited = isSelected(e.path) && !own
    showMenu(ev, childName(e.path), [
      own
        ? { icon: 'check', label: t('select.none'), action: () => select(e.path, false) }
        : { icon: 'check', label: t('select.item', { name: childName(e.path) }), disabled: inherited, action: () => select(e.path, true) },
      {
        icon: 'restore',
        label: t('backup.restore.button', { n: 1 }),
        action: () => {
          selected = new Set([e.path])
          startRestore()
        },
      },
    ])
  }

  const fmtStart = (s) => (typeof s === 'number' ? when(s) : s ? new Date(s).toLocaleString() : '')
  let ownArea = $derived(areas.find((a) => a.own) ?? areas[0])
</script>

<BackupBar page="archives" tools={repos.length ? repoTools : null} detail={archive?.name || ''} onback={archive ? () => (archive = null) : null} />
{#snippet repoTools()}
  <select value={repoId || 0} onchange={(e) => navigate(backupPath('archives', 'repo=' + e.currentTarget.value))} aria-label={t('backup.plan.repository')} title={t('backup.plan.repository')}>
    {#if !repoId}<option value={0} disabled>{t('backup.choose')}</option>{/if}
    {#each repos as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
  </select>
  {#if repoId}<button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={refresh}><Icon name="refresh" size={18} /></button>{/if}
{/snippet}
{#if error}<p class="error">{error}</p>{/if}
{#if info}<p class="bk-info">{info}</p>{/if}

{#if !repos.length && !error}
  <div class="card bk-empty dim">{t('backup.repo.none')}</div>
{:else if archive}
  <div class="card browse">
    <div class="bk-tile-head">
      <span class="dim bk-small">{fmtStart(archive.start)}</span>
      {#if standText(dirStand)}<span class="dim bk-small" style="margin-left: auto">{standText(dirStand)}</span>{/if}
    </div>
    <div class="tree-head">
      <label class="bk-check"><input type="checkbox" checked={allTop} onchange={toggleAll} />{t('backup.archive.selectAll')}</label>
      <span class="dim bk-small">{t('backup.archive.selected', { n: chosen.length })}</span>
    </div>
    <div class="tree" use:listnav={{ activate: false }}>
      {#each visible as { e, depth } (e.path)}
        {@const sel = isSelected(e.path)}
        <div class="node" class:sel style:padding-left={8 + depth * 18 + 'px'} role="group" oncontextmenu={(ev) => entryMenu(ev, e)} use:longpress={() => entryMenu(null, e)}>
          <input type="checkbox" checked={sel} disabled={sel && !selected.has(e.path)} onchange={(ev) => select(e.path, ev.currentTarget.checked)} aria-label={childName(e.path)} />
          {#if e.type === 'd'}
            <button class="exp" data-nav onclick={() => toggle(e)} aria-expanded={expanded.has(e.path)}>
              <span class="chev" class:open={expanded.has(e.path)}><Icon name="chevron-right" size={14} /></span>
              <Icon name="folder" size={18} />
              <span class="nm">{childName(e.path)}</span>
              {#if loading.has(e.path)}<span class="dim bk-small">...</span>{/if}
            </button>
          {:else}
            <span class="exp leaf" data-nav>
              <Icon name={e.type === 'l' ? 'link' : 'file'} size={18} />
              <span class="nm">{childName(e.path)}</span>
            </span>
            <span class="dim bk-small sz">{formatBytes(e.size ?? 0)}</span>
          {/if}
        </div>
      {:else}
        <p class="dim" style="padding: 8px">{loading.has('') ? t('app.loading') : t('backup.archive.empty')}</p>
      {/each}
    </div>
    <div class="bk-actions sticky-foot" style="margin-top: 12px">
      <button onclick={() => remove(archive)}><Icon name="trash" size={16} /> {t('backup.archive.delete')}</button>
      <button class="accent" disabled={!chosen.length} onclick={startRestore}><Icon name="restore" size={16} /> {t('backup.restore.button', { n: chosen.length })}</button>
    </div>
  </div>
{:else if archives}
  {#if standText(listStand)}<p class="dim bk-small stand">{standText(listStand)}</p>{/if}
  <div class="bk-list" use:listnav={{ activate: false }}>
    {#each archives as a (a.name)}
      {@const prev = previousArchive(archives, a)}
      <div class="card bk-row hover-pick" class:ctx-on={ctx?.key === a.name} role="group" oncontextmenu={(e) => archiveMenu(e, a)} use:longpress={() => archiveMenu(null, a)}>
        <Icon name="archive" size={20} />
        <button class="bk-row-text open" data-nav onclick={() => openArchive(a)}>
          <strong class="bk-mono">{a.name}</strong>
          <span class="dim bk-small">
            {fmtStart(a.start)}{a.stats ? ', ' + t('backup.archive.stats', { files: a.stats.files ?? 0, original: formatBytes(a.stats.originalSize ?? 0), dedup: formatBytes(a.stats.deduplicatedSize ?? 0) }) : ''}
          </span>
        </button>
        <div class="bk-row-actions">
          <button disabled={!prev} title={prev ? t('backup.diff.toPreviousTitle', { name: prev.name }) : t('backup.diff.noPrevious')} onclick={() => diffPrevious(a)}><Icon name="diff" size={16} /> <span class="lbl">{t('backup.diff.toPrevious')}</span></button>
          <button disabled={archives.length < 2} title={t('backup.diff.compareWith')} aria-label={t('backup.diff.compareWith')} onclick={() => compareWith(a)}><Icon name="columns" size={16} /></button>
          <button title={t('backup.archive.open')} onclick={() => openArchive(a)}><Icon name="folder" size={16} /></button>
          <button title={t('backup.archive.delete')} onclick={() => remove(a)}><Icon name="trash" size={16} /></button>
        </div>
      </div>
    {:else}
      <div class="card bk-empty dim">{t('backup.archive.none')}</div>
    {/each}
  </div>
{:else if repos.length && !repoId}
  <div class="card bk-empty dim">{t('backup.archive.pickRepo')}</div>
{:else if repos.length}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if restoring && ownArea}
  <MoveDialog
    {areas}
    startArea={ownArea.id}
    startPath=""
    copy={false}
    count={chosen.length}
    title={t('backup.restore.to')}
    confirmLabel={t('backup.restore.here')}
    onclose={() => (restoring = false)}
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
  .stand {
    margin: 0 0 8px;
  }

  .open {
    border: none;
    background: none;
    padding: 0;
    text-align: left;
    color: var(--text);
  }

  .tree-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin: 12px 0 6px;
  }

  .tree-head label {
    margin: 0;
  }

  .tree {
    max-height: calc(100dvh - 330px - var(--foot-offset, 0px));
    min-height: 160px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .node {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px 4px 8px;
    border-bottom: 1px solid var(--border);
  }

  .node.sel {
    background: var(--accent-soft);
  }

  .node input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .exp {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 6px;
    border: none;
    background: none;
    padding: 4px 2px;
    color: var(--text);
    text-align: left;
  }

  .leaf {
    padding-left: 22px;
  }

  .chev {
    display: inline-flex;
    transition: transform 0.15s;
  }

  .chev.open {
    transform: rotate(90deg);
  }

  .nm {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sz {
    flex: none;
  }

  .bk-row-actions button {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  @media (max-width: 900px) {
    .bk-row-actions .lbl {
      display: none;
    }
  }
</style>
