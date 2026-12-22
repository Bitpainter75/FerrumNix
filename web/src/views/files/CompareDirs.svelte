<script module>
  // Stand je Paar von Ordnern, damit "Zurück" aus dem Dateivergleich wieder genau hier landet
  // (Ergebnis, Filter, aufgeklappte Ordner, Auswahl, Rollposition). Nur im Speicher dieses Fensters und
  // nur für Zurück und Vorwärts; wer den Vergleich neu öffnet, bekommt einen frischen.
  const memo = new Map()
</script>

<script>
  // Zwei Ordner samt Unterordnern vergleichen: Baum mit zwei Spalten, je Eintrag nur links, nur
  // rechts, gleich oder verschieden (Größe, Zeit, mit "Inhalt vergleichen" die Prüfsumme). Kopieren
  // nach rechts oder links, Löschen je Seite in den Papierkorb; danach vergleicht die Seite nur den
  // betroffenen Teil neu. Auf dem Handy eine Liste mit Kennzeichen und den Aktionen über ein Menü.
  import { onMount, onDestroy, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { api, post } from '../../lib/api.js'
  import { runFileOp } from '../../lib/progress.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { baseName, joinPath, Level } from '../../lib/files.js'
  import { arrival } from '../../lib/router.svelte.js'
  import {
    compareFilters,
    visibleRows,
    visibleSelection,
    summarize,
    subFor,
    commonSub,
    mergeSubtree,
    copyPlan,
    copyTargets,
    topmost,
    canCopy,
    canDeleteSide,
  } from '../../lib/compare.js'

  // left, right: {area, path, name, place, info}; onopenfile(entry) öffnet den Dateivergleich eines
  // Eintrags; onbar(snippet) setzt die Werkzeuge der Leiste; onchanged nach Kopieren oder Löschen
  // (Ordnerbaum der Ablage neu).
  let { left, right, onopenfile, onbar, onchanged } = $props()

  // Die Seite legt die Komponente je Paar neu an ({#key}): die Orte gelten für ihre ganze Lebenszeit.
  const fixed = untrack(() => ({
    key: JSON.stringify([left.area, left.path, right.area, right.path]),
    canWriteLeft: left.info.level >= Level.write,
    canWriteRight: right.info.level >= Level.write,
    roots: { left: { area: left.area, path: left.path }, right: { area: right.area, path: right.path } },
  }))
  const { key, canWriteLeft, canWriteRight, roots } = fixed
  const saved = untrack(() => arrival.current.kind) === 'pop' ? memo.get(key) : null

  let entries = $state(saved?.entries ?? null)
  let filter = $state(saved?.filter ?? 'all')
  let content = $state(saved?.content ?? false)
  let expanded = $state(new Set(saved?.expanded ?? []))
  let selected = $state(new Set(saved?.selected ?? []))
  let truncated = $state(saved?.truncated ?? false)
  let timedOut = $state(saved?.timedOut ?? false)
  let loading = $state(false)
  // Der gemerkte Stand ist vom letzten Mal: bis der neue da ist, nur ansehen, nichts kopieren oder löschen.
  let stale = $state(!!saved?.entries)
  let renewing = $state(false)
  let busy = $state(false)
  let error = $state('')
  let notice = $state('')
  let ctx = $state(null)
  let anchor = saved?.anchor ?? null
  let listEl = $state()
  let shown = $state(saved?.shown ?? 2000)
  let ctrl = null


  let rows = $derived(entries ? visibleRows(entries, filter, expanded) : [])
  let counts = $derived(entries ? summarize(entries) : null)
  let selEntries = $derived(visibleSelection(rows, selected))
  let locked = $derived(busy || loading || stale)

  function remember() {
    memo.set(key, {
      entries,
      filter,
      content,
      expanded: [...expanded],
      selected: [...selected],
      truncated,
      timedOut,
      anchor,
      shown,
      scroll: listEl?.scrollTop ?? 0,
    })
  }

  async function request(sub) {
    ctrl?.abort()
    ctrl = typeof AbortController === 'undefined' ? null : new AbortController()
    const signal = ctrl?.signal
    const fetchWithSignal = (url, init) => fetch(url, { ...init, signal })
    return api('POST', '/m/files/compare/dirs', { left: roots.left, right: roots.right, content, sub }, fetchWithSignal)
  }

  // quiet: im Hintergrund, die gemerkte Liste bleibt so lange stehen.
  let run = 0
  async function load(quiet = false) {
    const mine = ++run
    loading = !quiet
    renewing = quiet
    error = ''
    notice = ''
    try {
      const res = await request('')
      if (mine !== run) return
      entries = res.entries
      stale = false
      truncated = res.truncated
      timedOut = res.timedOut
      selected = new Set([...selected].filter((p) => entries.some((e) => e.path === p)))
    } catch (err) {
      if (mine === run && err?.name !== 'AbortError') error = errorText(err)
    } finally {
      if (mine === run) {
        loading = false
        renewing = false
        remember()
      }
    }
  }

  function cancel() {
    ctrl?.abort()
    loading = false
  }

  // Nach einer Aktion nur den betroffenen Teilbaum neu vergleichen.
  async function recompare(paths) {
    const sub = commonSub(paths.map((p) => subFor(entries, p)))
    try {
      const res = await request(sub)
      entries = sub === '' ? res.entries : mergeSubtree(entries, sub, res.entries)
      if (res.truncated) truncated = true
      selected = new Set([...selected].filter((p) => entries.some((e) => e.path === p)))
    } catch (err) {
      if (err?.name !== 'AbortError') error = errorText(err)
    }
    remember()
  }

  onMount(() => {
    load(!!entries)
    if (entries && saved?.scroll)
      requestAnimationFrame(() => {
        if (listEl) listEl.scrollTop = saved.scroll
      })
  })

  onDestroy(() => {
    remember()
    run++ // der abgebrochene Lauf merkt sich nichts mehr (die Rollposition wäre weg)
    ctrl?.abort()
  })

  function setContent(on) {
    content = on
    load()
  }

  function toggle(e) {
    const s = new Set(expanded)
    if (s.has(e.path)) s.delete(e.path)
    else s.add(e.path)
    expanded = s
    remember()
  }

  function expandAll(open) {
    expanded = open ? new Set(entries.filter((e) => e.isDir).map((e) => e.path)) : new Set()
    remember()
  }

  // Klick wählt (Strg ergänzt, Umschalt bis hierher), Doppelklick öffnet.
  function click(ev, e) {
    const paths = rows.map((r) => r.entry.path)
    if (ev.shiftKey && anchor && paths.includes(anchor)) {
      const [a, b] = [paths.indexOf(anchor), paths.indexOf(e.path)].sort((x, y) => x - y)
      selected = new Set(paths.slice(a, b + 1))
    } else if (ev.ctrlKey || ev.metaKey) {
      const s = new Set(selected)
      if (s.has(e.path)) s.delete(e.path)
      else s.add(e.path)
      selected = s
      anchor = e.path
    } else {
      selected = new Set([e.path])
      anchor = e.path
    }
  }

  function openEntry(e) {
    if (e.isDir && e.reason !== 'type') toggle(e)
    else if (!e.isDir && e.left && e.right) {
      remember()
      onopenfile?.(e)
    }
  }

  function menuFor(e) {
    if (!selected.has(e.path)) selected = new Set([e.path])
    return actionItems(selEntries, e)
  }

  function actionItems(list, e = null) {
    const items = []
    if (e && !e.isDir && e.left && e.right) items.push({ icon: 'diff', label: t('compare.compareFiles'), action: () => openEntry(e) })
    if (e && e.isDir && e.reason !== 'type') items.push({ icon: 'folder', label: expanded.has(e.path) ? t('compare.collapse') : t('compare.expand'), action: () => toggle(e) })
    if (items.length) items.push({ divider: true })
    items.push(
      { icon: 'to-right', label: t('compare.copyRight'), disabled: locked || !canWriteRight || !list.some((x) => canCopy(x, true)), action: () => copySel(true, list) },
      { icon: 'to-left', label: t('compare.copyLeft'), disabled: locked || !canWriteLeft || !list.some((x) => canCopy(x, false)), action: () => copySel(false, list) },
      { divider: true },
      { icon: 'trash', label: t('compare.deleteLeft'), danger: true, disabled: locked || !canWriteLeft || !list.some((x) => canDeleteSide(x, true)), action: () => deleteSel(true, list) },
      { icon: 'trash', label: t('compare.deleteRight'), danger: true, disabled: locked || !canWriteRight || !list.some((x) => canDeleteSide(x, false)), action: () => deleteSel(false, list) },
    )
    return items
  }

  function contextAt(ev, e) {
    ev?.preventDefault()
    const coarse = !ev || (typeof matchMedia !== 'undefined' && matchMedia('(pointer: coarse)').matches)
    ctx = { x: coarse ? null : ev.clientX, y: coarse ? null : ev.clientY, title: baseName(e.path), items: menuFor(e) }
  }

  async function copySel(toRight, list = selEntries) {
    const targets = copyTargets(entries, list, toRight)
    if (!targets.length) {
      notice = t('compare.nothingToCopy')
      return
    }
    const plans = targets.map((e) => ({ e, plan: copyPlan(entries, e, toRight, roots) }))
    const replacing = plans.filter((p) => p.plan.replaces).length
    const msg = replacing
      ? t(toRight ? 'compare.confirmReplaceRight' : 'compare.confirmReplaceLeft', { n: targets.length, m: replacing })
      : t(toRight ? 'compare.confirmCopyRight' : 'compare.confirmCopyLeft', { n: targets.length })
    if (!(await askConfirm(msg, { danger: replacing > 0, okLabel: t(toRight ? 'compare.copyRight' : 'compare.copyLeft') }))) return
    busy = true
    error = ''
    notice = ''
    try {
      // Ordner, die auf der Zielseite fehlen, von oben nach unten anlegen.
      const made = new Set()
      for (const { plan } of plans) {
        for (const m of plan.missing) {
          const k = m.parent + '/' + m.name
          if (made.has(k)) continue
          made.add(k)
          try {
            await post('/m/files/mkdir', { area: plan.toArea, path: m.parent, name: m.name })
          } catch (err) {
            if (err.code !== 'exists') throw err
          }
        }
      }
      // Je Zielordner ein Kopiervorgang; was drüben schon liegt, ersetzt er (das Alte geht in den
      // Papierkorb).
      const groups = new Map()
      for (const { plan } of plans) {
        const k = plan.toDir
        if (!groups.has(k)) groups.set(k, { plan, paths: [], resolutions: {} })
        const g = groups.get(k)
        g.paths.push(plan.fromPath)
        if (plan.replaces) g.resolutions[plan.fromPath] = { action: 'replace' }
      }
      let failed = 0
      for (const g of groups.values()) {
        const res = await runFileOp('/m/files/move', { area: g.plan.fromArea, paths: g.paths, toArea: g.plan.toArea, toPath: g.plan.toDir, copy: true, resolutions: g.resolutions })
        if (!res?.inCard) failed += res?.errors?.length ?? 0
      }
      notice = failed ? t('files.someFailed', { n: failed }) : t('compare.copied', { n: targets.length })
    } catch (err) {
      error = errorText(err)
    }
    busy = false
    await recompare(targets.map((e) => e.path))
    onchanged?.()
  }

  async function deleteSel(leftSide, list = selEntries) {
    const targets = topmost(list).filter((e) => canDeleteSide(e, leftSide))
    if (!targets.length) return
    const msg =
      targets.length === 1
        ? t(leftSide ? 'compare.confirmDeleteOneLeft' : 'compare.confirmDeleteOneRight', { name: baseName(targets[0].path) })
        : t(leftSide ? 'compare.confirmDeleteLeft' : 'compare.confirmDeleteRight', { n: targets.length })
    if (!(await askConfirm(msg, { danger: true, okLabel: t('files.delete') }))) return
    const root = leftSide ? roots.left : roots.right
    busy = true
    error = ''
    notice = ''
    try {
      const res = await runFileOp('/m/files/delete', { area: root.area, paths: targets.map((e) => joinPath(root.path, e.path)) })
      if (res?.errors?.length && !res.inCard) error = t('files.someFailed', { n: res.errors.length })
      else notice = t('compare.deleted', { n: targets.length })
    } catch (err) {
      error = errorText(err)
    }
    busy = false
    await recompare(targets.map((e) => e.path))
    onchanged?.()
  }

  const statusIcon = { same: 'check', differs: 'diff', left: 'to-left', right: 'to-right' }

  function reasonText(e) {
    if (e.status === 'same') return t('compare.status.same')
    if (e.status === 'left') return t('compare.status.left')
    if (e.status === 'right') return t('compare.status.right')
    return t('compare.reason.' + (e.reason || 'content'))
  }

  function onkey(ev) {
    if (ev.target?.closest?.('input, textarea, [contenteditable], .menu, dialog')) return
    if (ev.key === 'Escape' && selected.size) selected = new Set()
  }

  $effect(() => {
    onbar?.(barTools)
    return () => onbar?.(null)
  })

  let filterItems = $derived(compareFilters.map((f) => ({ label: t('compare.filter.' + f), active: filter === f, action: () => ((filter = f), remember()) })))
</script>

<svelte:window onkeydown={onkey} />

{#snippet barTools()}
  <button title={t('compare.content')} class:on={content} onclick={() => setContent(!content)}><Icon name="check-square" size={18} /><span class="lbl">{t('compare.content')}</span></button>
  <button title={t('compare.expandAll')} onclick={() => expandAll(true)} disabled={!entries}><Icon name="expand" size={18} /></button>
  <button title={t('compare.collapseAll')} onclick={() => expandAll(false)} disabled={!entries}><Icon name="collapse" size={18} /></button>
  <button title={t('files.refresh')} onclick={() => load()}><Icon name="refresh" size={18} /></button>
{/snippet}

<div class="cdirs">
  <div class="top">
    <div class="filters card" role="radiogroup" aria-label={t('compare.filterLabel')}>
      {#each filterItems as f, i (i)}
        <button class="fchip" class:on={f.active} role="radio" aria-checked={f.active} onclick={f.action}>
          {f.label}
          {#if counts}
            <span class="n">{compareFilters[i] === 'all' ? counts.same + counts.differs + counts.left + counts.right : compareFilters[i] === 'diff' ? counts.differs + counts.left + counts.right : counts[compareFilters[i]]}</span>
          {/if}
        </button>
      {/each}
    </div>
    <div class="acts">
      <button disabled={locked || !canWriteRight || !selEntries.some((x) => canCopy(x, true))} onclick={() => copySel(true)} title={t('compare.copyRight')}><Icon name="to-right" size={16} /><span class="lbl">{t('compare.copyRight')}</span></button>
      <button disabled={locked || !canWriteLeft || !selEntries.some((x) => canCopy(x, false))} onclick={() => copySel(false)} title={t('compare.copyLeft')}><Icon name="to-left" size={16} /><span class="lbl">{t('compare.copyLeft')}</span></button>
      <button class="danger" disabled={locked || !canWriteLeft || !selEntries.some((x) => canDeleteSide(x, true))} onclick={() => deleteSel(true)} title={t('compare.deleteLeft')}><Icon name="trash" size={16} /><span class="lbl">{t('compare.deleteLeft')}</span></button>
      <button class="danger" disabled={locked || !canWriteRight || !selEntries.some((x) => canDeleteSide(x, false))} onclick={() => deleteSel(false)} title={t('compare.deleteRight')}><Icon name="trash" size={16} /><span class="lbl">{t('compare.deleteRight')}</span></button>
    </div>
  </div>
  {#if error}<p class="error">{error}</p>{/if}
  {#if notice && !error}<p class="notice">{notice}</p>{/if}
  {#if renewing}<p class="notice"><span class="spin"></span> {t('compare.running')}</p>{/if}
  {#if truncated}<p class="warn"><Icon name="alert" size={16} /> {timedOut ? t('compare.timedOut') : t('compare.truncated')}</p>{/if}

  <div class="heads">
    <div class="h"><span class="tag">{t('compare.left')}</span> <strong>{left.name}</strong> <small>{left.place}</small></div>
    <div class="h mid"></div>
    <div class="h"><span class="tag">{t('compare.right')}</span> <strong>{right.name}</strong> <small>{right.place}</small></div>
  </div>

  <div class="list card" bind:this={listEl} role="tree" aria-label={t('compare.title')} onscroll={() => (memo.get(key) ? (memo.get(key).scroll = listEl.scrollTop) : null)}>
    {#if loading}
      <div class="loading"><span class="spin"></span>{t('compare.running')} <button class="small" onclick={cancel}>{t('files.cancel')}</button></div>
    {:else if entries && !rows.length}
      <p class="empty"><Icon name="check" size={18} /> {entries.length ? t('compare.noMatch') : t('compare.dirsEmpty')}</p>
    {/if}
    {#if !loading}
      {#each rows.slice(0, shown) as r (r.entry.path)}
        {@const e = r.entry}
        <div
          class="row st-{e.status}"
          class:on={selected.has(e.path)}
          role="treeitem"
          aria-selected={selected.has(e.path)}
          aria-expanded={e.isDir ? r.open : undefined}
          tabindex="-1"
          onclick={(ev) => click(ev, e)}
          ondblclick={() => openEntry(e)}
          onkeydown={(ev) => (ev.key === 'Enter' ? openEntry(e) : ev.key === ' ' ? (ev.preventDefault(), click(ev, e)) : null)}
          oncontextmenu={(ev) => contextAt(ev, e)}
          use:longpress={() => contextAt(null, e)}
        >
          {#each ['left', 'right'] as side, si (side)}
            {@const s = e[side]}
            {#if si === 1}
              <span class="mark" title={reasonText(e)}><Icon name={statusIcon[e.status]} size={15} /></span>
            {/if}
            <span class="cell side-{side}" style="padding-left: {8 + r.depth * 16}px">
              {#if e.isDir && r.hasKids && e.reason !== 'type'}
                <button class="tw plain" aria-label={r.open ? t('compare.collapse') : t('compare.expand')} onclick={(ev) => (ev.stopPropagation(), toggle(e))}><Icon name={r.open ? 'chevron-down' : 'chevron-right'} size={14} /></button>
              {:else}
                <span class="tw"></span>
              {/if}
              {#if s}
                <Icon name={s.isDir ? 'folder' : 'file'} size={16} />
                <span class="nm">{baseName(e.path)}</span>
                {#if !s.isDir}
                  <span class="sz" class:hi={e.reason === 'size'}>{formatBytes(s.size)}</span>
                  <span class="tm" class:hi={e.reason === 'time'}>{formatDateTime(s.mtime * 1000)}</span>
                {/if}
              {/if}
            </span>
          {/each}
          <span class="phone-status">{reasonText(e)}</span>
          <button class="more plain" aria-label={t('compare.actions')} onclick={(ev) => (ev.stopPropagation(), contextAt(null, e))}><Icon name="more" size={16} /></button>
        </div>
      {/each}
      {#if rows.length > shown}
        <button class="more-rows" onclick={() => ((shown += 2000), remember())}>{t('compare.showMore', { n: rows.length - shown })}</button>
      {/if}
    {/if}
  </div>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .cdirs {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .top {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
    justify-content: space-between;
  }

  .filters {
    display: flex;
    gap: 2px;
    padding: 3px;
    overflow-x: auto;
  }

  .fchip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: none;
    background: none;
    padding: 5px 10px;
    border-radius: 6px;
    white-space: nowrap;
    color: var(--text);
  }

  .fchip.on {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .fchip .n {
    font-size: 0.78rem;
    color: var(--text-dim);
  }

  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .acts button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .heads,
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 30px minmax(0, 1fr) 30px;
    align-items: center;
  }

  .heads {
    padding: 0 6px;
    font-size: 0.85rem;
  }

  .h {
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .h small {
    color: var(--text-dim);
  }

  .heads .h:last-child {
    grid-column: 3;
  }

  .tag {
    font-size: 0.72rem;
    color: var(--text-dim);
    text-transform: uppercase;
  }

  .list {
    flex: 1;
    min-height: 200px;
    overflow: auto;
    padding: 4px 0;
  }

  .row {
    min-height: 30px;
    cursor: default;
    border-bottom: 1px solid color-mix(in srgb, var(--border) 50%, transparent);
    user-select: none;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.on {
    background: var(--accent-soft);
  }

  .cell {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    padding-right: 8px;
  }

  .cell :global(svg) {
    flex: none;
    color: var(--text-dim);
  }

  .nm {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sz,
  .tm {
    flex: none;
    font-size: 0.78rem;
    color: var(--text-dim);
    white-space: nowrap;
  }

  .hi {
    color: var(--accent);
    font-weight: 600;
  }

  .tw {
    width: 18px;
    flex: none;
    display: inline-flex;
    justify-content: center;
    padding: 0;
  }

  .mark {
    display: flex;
    justify-content: center;
  }

  .st-same .mark {
    color: #3fb950;
  }

  .st-differs .mark {
    color: var(--accent);
  }

  .st-left .mark,
  .st-right .mark {
    color: #4f8cf0;
  }

  .st-differs .nm {
    color: var(--accent);
  }

  .st-left .nm,
  .st-right .nm {
    color: #4f8cf0;
  }

  .more {
    padding: 4px;
    justify-self: center;
  }

  .phone-status {
    display: none;
  }

  .loading,
  .empty {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 16px;
    color: var(--text-dim);
    margin: 0;
  }

  .more-rows {
    margin: 10px auto;
    display: block;
  }

  .notice,
  .warn {
    margin: 0;
    color: var(--text-dim);
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .warn {
    color: var(--accent);
  }

  .small {
    padding: 4px 8px;
  }

  .spin {
    width: 14px;
    height: 14px;
    border: 2px solid var(--border);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  @media (max-width: 900px) {
    .heads {
      display: none;
    }

    .row {
      grid-template-columns: 24px minmax(0, 1fr) 32px;
      grid-template-rows: auto auto;
      padding: 4px 0;
    }

    /* Auf dem Handy eine Zeile je Eintrag: Kennzeichen, Name (von der Seite, auf der es ihn gibt),
       darunter der Status; die Aktionen über das Menü am Ende. */
    .row .side-right {
      display: none;
    }

    .mark {
      grid-row: 1 / span 2;
      grid-column: 1;
    }

    .row .cell {
      grid-column: 2;
    }

    .st-right .side-left {
      display: none;
    }

    .st-right .side-right {
      display: flex;
    }

    .tm {
      display: none;
    }

    .phone-status {
      display: block;
      grid-column: 2;
      font-size: 0.75rem;
      color: var(--text-dim);
      padding-left: 34px;
    }

    .more {
      grid-row: 1 / span 2;
      grid-column: 3;
    }

    .lbl {
      display: none;
    }
  }
</style>
