<script>
  // Beobachten: privat je Konto. GitHub-Releases (Hinweis und Dateien nach Muster in die Ablage)
  // und Seiten (Vergleich eines Bereichs, wahlweise nur bei einem Stichwort). Links die eigene
  // Leiste mit den Filtern, in der Mitte die Liste, rechts das Detail der gewählten Beobachtung
  // (auf dem Handy als eigene Ansicht). Die Adresse hält die gewählte fest (/m/watch/<id>), so
  // führen auch Links aus Hinweisen direkt hin.
  import { useSectionSearch, focusSearch, setSearchText } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import { onMount, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import HeaderSlot from '../HeaderSlot.svelte'
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import RowActions from '../RowActions.svelte'
  import WatchDialog from '../watch/WatchDialog.svelte'
  import WatchDetail from '../watch/WatchDetail.svelte'
  import { longpress } from '../files/press.js'
  import { listnav } from '../../lib/listnav.js'
  import { get } from '../../lib/api.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { instance } from '../../lib/instance.svelte.js'
  import { relativeTime } from '../../lib/backup.js'
  import {
    listWatches,
    updateWatch,
    deleteWatch,
    checkWatch,
    markSeen,
    seenItems,
    leaveWatches,
    parseWatchRest,
    watchPath,
    filters,
    filterWatches,
    sortWatches,
    watchSortFields,
    defaultWatchDesc,
    watchState,
    watchForm,
    watchBody,
    defaultInterval,
    sourceUrl,
    watchTarget,
    openSource,
  } from '../../lib/watch.js'

  let { me, onLogout, rest } = $props()

  let watches = $state([])
  let loaded = $state(false)
  let areas = $state([])
  let error = $state('')
  // Filter wie beim letzten Verlassen (lib/sectionmemory.js).
  const kept = openSection('watch')
  let filter = $state(kept?.filter || 'all')
  let query = $state(kept?.q || '')
  let dialog = $state(null)
  // Sortierung der Liste, je Konto gemerkt (viewprefs, Schlüssel watch); die früher nur im
  // Browser gemerkte Wahl (fnx-watch-sort) dient als Vorgabe, bis der Server einen Stand hat.
  const savedSort = (() => {
    try {
      const v = JSON.parse(localStorage.getItem('fnx-watch-sort') || 'null')
      if (v && watchSortFields.includes(v.key)) return v
    } catch {
      // Vorgabe
    }
    return { key: 'changed', desc: true }
  })()
  let sortKey = $state(savedSort.key)
  let sortDesc = $state(!!savedSort.desc)
  const sortPref = useSectionViewPref('watch', { view: 'list', sort: savedSort.key, desc: !!savedSort.desc }, (p) => {
    sortKey = p.sort
    sortDesc = p.desc
  })
  let ctx = $state(null)
  let drawer = $state(false)
  let checking = $state(new Set())
  // Zählt hoch, wenn das Detail seinen Verlauf neu laden soll (nach einer Prüfung).
  let version = $state(0)

  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('watch', () => t('search.in', { area: t('watch.title') }), (v) => {
    query = v
  }, () => query))

  keepSection('watch', () => ({ path: watchPath(), state: { filter, q: query } }))

  function clearFilters() {
    filter = 'all'
    query = ''
    setSearchText('')
  }
  // Ein Link aus einer Mitteilung zeigt die Beobachtung in der ganzen Liste.
  onSectionLink('watch', clearFilters)

  let filterChips = $derived([
    ...(query.trim() ? [{ icon: 'search', label: t('bookmarks.searchFor', { q: query.trim() }), clear: () => ((query = ''), setSearchText('')) }] : []),
    ...(filter !== 'all' ? [{ icon: filterIcons[filter], label: t('watch.filter.' + filter), clear: () => (filter = 'all') }] : []),
  ])

  let loc = $derived(parseWatchRest(rest))
  let lang = $derived(currentLanguage())
  let selected = $derived(loc.id ? watches.find((w) => w.id === loc.id) : null)
  let interval = $derived(instance.watchDefaultMinutes || defaultInterval)
  let counts = $derived(Object.fromEntries(filters.map((f) => [f, filterWatches(watches, f).length])))
  let unseen = $derived(watches.filter((w) => w.unseen).length)
  // Reihenfolge und Filter "Ungesehen" nach dem Stand beim Laden: Öffnen markiert eine Beobachtung
  // als gesehen, die Zeile soll dabei aber nicht wegspringen oder aus der Liste fallen. Erst
  // Aktualisieren ordnet neu.
  let unseenAtLoad = $state(new Set())
  let ordered = $derived(watches.map((w) => ({ ...w, unseen: w.unseen || unseenAtLoad.has(w.id), _w: w })))
  let shown = $derived(
    filterWatches(ordered, filter)
      .filter((w) => !query.trim() || matchesQuery(w, query.trim().toLowerCase()))
      .slice(),
  )
  let sorted = $derived(sortWatches(shown, sortKey, sortDesc).map((w) => w._w))
  let sortFieldItems = $derived(watchSortFields.map((f) => ({ id: f, label: t('watch.sortBy.' + f) })))

  function setSort(key) {
    if (key === sortKey) sortDesc = !sortDesc
    else {
      sortKey = key
      sortDesc = defaultWatchDesc(key)
    }
    sortPref.save({ sort: sortKey, desc: sortDesc })
  }

  function matchesQuery(w, q) {
    return [w.name, w.current, w.release?.repo, w.page?.url].some((s) => (s || '').toLowerCase().includes(q))
  }

  // keep: beim stillen Neuladen jede Minute bleiben Einträge, die beim letzten Ordnen ungesehen
  // waren, für die Reihenfolge ungesehen (sonst spränge die gerade geöffnete Zeile verzögert).
  async function load(keep = false) {
    try {
      watches = (await listWatches()) || []
      const now = watches.filter((w) => w.unseen).map((w) => w.id)
      const ids = new Set(watches.map((w) => w.id))
      unseenAtLoad = new Set([...now, ...(keep ? [...unseenAtLoad].filter((id) => ids.has(id)) : [])])
      error = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      loaded = true
    }
  }

  onMount(() => {
    load()
    get('/m/files/areas')
      .then((a) => (areas = a || []))
      .catch(() => {})
    // Zeiten und Zustände frisch halten, ohne die Seite neu zu laden.
    const timer = setInterval(() => load(true), 60000)
    return () => clearInterval(timer)
  })

  // Eine Beobachtung, die es nicht (mehr) gibt: zurück zur Liste.
  $effect(() => {
    if (loc.id && loaded && !selected) untrack(() => navigate(watchPath(), { replace: true }))
  })

  // Öffnen setzt "gesehen".
  $effect(() => {
    const w = selected
    if (!w?.unseen) return
    untrack(() => {
      markSeen(w.id)
        .then(() => (watches = watches.map((x) => (x.id === w.id ? { ...x, unseen: false } : x))))
        .catch(() => {})
    })
  })

  // Verlassen des Bereichs setzt die gezeigten Beobachtungen auf gesehen, innerhalb des Bereichs bleiben
  // sie markiert. Auf dem Handy zählt die Liste erst, wenn sie zu sehen war (ein Hinweis öffnet
  // gleich das Detail). leave ist kein Zustand: gelesen wird er beim Abbau der Seite.
  let listShown = false
  let leave = []
  $effect(() => {
    if (loaded && (!loc.id || window.matchMedia('(min-width: 901px)').matches)) listShown = true
    leave = listShown ? seenItems(sorted) : []
  })
  onMount(() => () => void leaveWatches(leave))

  // Am Rechner steht das Detail neben der Liste, sie bleibt also stehen; auf dem Handy ist es eine Seite.
  const beside = () => window.matchMedia('(min-width: 901px)').matches

  function open(w) {
    navigate(watchPath(w.id), { keep: true, stay: beside() })
  }

  function closeDetail() {
    navigate(watchPath(), { keep: true, stay: beside(), back: true })
  }

  function setFilter(f) {
    filter = f
    drawer = false
  }

  function replace(w) {
    watches = watches.some((x) => x.id === w.id) ? watches.map((x) => (x.id === w.id ? w : x)) : [...watches, w]
  }

  async function check(w) {
    checking = new Set([...checking, w.id])
    try {
      const fresh = await checkWatch(w.id)
      if (fresh) replace(fresh)
      version++
    } catch (err) {
      error = errorText(err)
    } finally {
      const next = new Set(checking)
      next.delete(w.id)
      checking = next
    }
  }

  async function toggle(w) {
    try {
      const body = watchBody(watchForm(w, interval))
      body.enabled = !w.enabled
      replace(await updateWatch(w.id, body))
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(w) {
    const msg = watchTarget(w) ? t('watch.deleteConfirmFiles', { name: w.name }) : t('watch.deleteConfirm', { name: w.name })
    if (!(await askConfirm(msg, { okLabel: t('watch.delete'), danger: true }))) return
    try {
      await deleteWatch(w.id)
      watches = watches.filter((x) => x.id !== w.id)
      if (loc.id === w.id) closeDetail()
    } catch (err) {
      error = errorText(err)
    }
  }

  function saved(w) {
    const isNew = dialog?.kind === 'new'
    dialog = null
    if (w) {
      replace(w)
      version++
      if (isNew) open(w)
    }
    load(true)
  }

  function menu(e, w) {
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: w.name,
      items: [
        { icon: 'info', label: t('watch.open'), action: () => open(w) },
        ...(sourceUrl(w) ? [{ icon: 'external', label: t('watch.openInBrowser'), action: () => openSource(w) }] : []),
        { icon: 'refresh', label: t('watch.checkNow'), action: () => check(w) },
        { icon: 'edit', label: t('watch.editShort'), action: () => (dialog = { kind: 'edit', watch: w }) },
        { icon: 'copy', label: t('watch.duplicate'), action: () => (dialog = { kind: 'copy', watch: w }) },
        { icon: w.enabled ? 'pause' : 'play', label: w.enabled ? t('watch.pause') : t('watch.resume'), action: () => toggle(w) },
        { divider: true },
        { icon: 'trash', label: t('watch.delete'), danger: true, action: () => remove(w) },
      ],
    }
  }

  // Symbole in der Zeile: die wichtigsten Einträge des Menüs ohne Beschriftung, ohne Löschen.
  function rowActions(w) {
    return [
      { icon: 'external', label: t('watch.openInBrowser'), hidden: !sourceUrl(w), action: () => openSource(w) },
      { icon: 'refresh', label: t('watch.checkNow'), disabled: checking.has(w.id) || !!w.running, action: () => check(w) },
      { icon: 'edit', label: t('watch.editShort'), action: () => (dialog = { kind: 'edit', watch: w }) },
      { icon: w.enabled ? 'pause' : 'play', label: w.enabled ? t('watch.pause') : t('watch.resume'), action: () => toggle(w) },
    ]
  }

  // Tastatur: "/" springt in die Suche, ESC schließt das Detail.
  function onkey(e) {
    const tag = e.target?.tagName
    if (dialog || ctx || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
    if (e.key === '/') {
      e.preventDefault()
      focusSearch()
    } else if (e.key === 'Escape' && selected) closeDetail()
  }

  const filterIcons = { all: 'eye', release: 'tag', page: 'globe', error: 'info' }
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <nav class="side">
      <div class="section">{t('watch.title')}</div>
      {#each filters as f (f)}
        <button class="item" class:here={filter === f} onclick={() => setFilter(f)}>
          <Icon name={filterIcons[f]} size={18} /><span class="grow">{t('watch.filter.' + f)}</span>
          {#if counts[f]}<span class="count" class:bad={f === 'error'}>{counts[f]}</span>{/if}
        </button>
      {/each}
      {#if unseen}
        <p class="dim small unseen">{t('watch.unseenCount', { n: unseen })}</p>
      {/if}
    </nav>
  {/snippet}


  <div class="layout">
    <div class="main-col">
      <!-- Wie in der Ablage: "Neu" am Anfang, dann der Ort, die Suche. -->
      <HeaderSlot>
      <div class="topbar">
        <span class="new-desktop">
          <button class="new-btn" onclick={() => (dialog = { kind: 'new' })}><Icon name="plus" size={20} /><span>{t('watch.newShort')}</span></button>
        </span>
        <div class="bar card">
          <span class="crumb-ico"><Icon name={filterIcons[filter]} size={18} /></span>
          <strong>{t('watch.filter.' + filter)}</strong>
          <span class="dim small total">{t('watch.count', { n: shown.length })}</span>
        </div>
        <div class="tool-group card">
          <SortMenu fields={sortFieldItems} key={sortKey} desc={sortDesc} onpick={setSort} />
          <button title={t('watch.reload')} aria-label={t('watch.reload')} onclick={() => load()}><Icon name="refresh" size={18} /></button>
        </div>
      </div>
      </HeaderSlot>
      <FilterBar items={filterChips} onclear={clearFilters} />

      {#if error}
        <p class="error">{error} <button class="plain" onclick={() => (error = '')}><Icon name="close" size={14} /></button></p>
      {/if}

      <div class="pane card">
        {#if shown.length === 0}
          {#if loaded}
            <div class="empty dim">
              <Icon name={query || filter !== 'all' ? 'search' : 'eye'} size={44} />
              <p>{query || filter !== 'all' ? t('watch.noResults') : t('watch.empty')}</p>
              {#if !query && filter === 'all'}
                <p class="small">{t('watch.emptyHint')}</p>
                <button class="accent" onclick={() => (dialog = { kind: 'new' })}><Icon name="plus" size={16} /> {t('watch.new')}</button>
              {:else}
                <button onclick={clearFilters}>{t('photos.filter.clear')}</button>
              {/if}
            </div>
          {/if}
        {:else}
          <div class="list" use:listnav>
            {#each sorted as w (w.id)}
              {@const st = watchState(w)}
              <div
                class="row"
                class:sel={selected?.id === w.id}
                data-nav={w.id}
                class:off={!w.enabled}
                role="button"
                tabindex="0"
                onclick={() => open(w)}
                onkeydown={(e) => e.key === 'Enter' && e.target === e.currentTarget && (e.preventDefault(), open(w))}
                oncontextmenu={(e) => { e.preventDefault(); menu(e, w) }}
                use:longpress={() => menu(null, w)}
              >
                <span class="kind" title={t('watch.kind.' + w.kind)}><Icon name={w.kind === 'release' ? 'tag' : 'globe'} size={20} /></span>
                <span class="main">
                  <span class="name">
                    {#if w.unseen}<span class="unseen-dot" title={t('watch.unseen')}></span>{/if}
                    <strong>{w.name}</strong>
                    {#if checking.has(w.id) || w.running}<span class="dim small">{t('watch.checking')}</span>{/if}
                  </span>
                  <span class="cur" class:mono={w.kind === 'release'}>{w.current || (w.kind === 'release' ? w.release?.repo : w.page?.url) || ''}</span>
                  {#if w.lastError}<span class="err small">{w.lastError}</span>{/if}
                </span>
                <span class="times dim small">
                  <span>{w.lastChange ? t('watch.changedAgo', { when: relativeTime(w.lastChange, lang) }) : t('watch.noChangeYet')}</span>
                  <span>{w.enabled ? (w.nextCheck ? t('watch.nextAt', { when: relativeTime(w.nextCheck, lang) }) : '') : t('watch.paused')}</span>
                </span>
                <span class="state {st}" title={t('watch.state.' + st)}></span>
                <RowActions actions={rowActions(w)} minWidth={620} />
                <button class="more" aria-label={t('watch.more')} onclick={(e) => { e.stopPropagation(); menu(e, w) }}><Icon name="more" size={16} /></button>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    </div>

    {#if selected}
      <WatchDetail
        watch={selected}
        checking={checking.has(selected.id) || !!selected.running}
        {version}
        onclose={closeDetail}
        onedit={(opts) => (dialog = { kind: 'edit', watch: selected, pattern: opts?.pattern || '', preview: !!opts?.preview })}
        onduplicate={() => (dialog = { kind: 'copy', watch: selected })}
        oncheck={() => check(selected)}
        ontoggle={() => toggle(selected)}
        ondelete={() => remove(selected)}
      />
    {/if}
  </div>
</AppFrame>

{#if !selected}
  <div class="fab">
    <button class="fab-btn" aria-label={t('watch.new')} onclick={() => (dialog = { kind: 'new' })}><Icon name="plus" size={26} /></button>
  </div>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if dialog}
  <WatchDialog watch={dialog.kind === 'edit' ? dialog.watch : null} copyFrom={dialog.kind === 'copy' ? dialog.watch : null} addPattern={dialog.pattern || ''} showPreview={!!dialog.preview} {areas} {interval} onclose={() => (dialog = null)} onsaved={saved} />
{/if}

<style>
  /* Hülle des Knopfs "Neu" als Flex-Element: als Inline-Element brachte sie eine Textzeile mit
     Unterlänge mit, der Knopf saß dann versetzt und war nicht so hoch wie die Leiste. */
  .new-desktop {
    display: flex;
  }

  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .section {
    margin: 16px 12px 4px;
    color: var(--text-dim);
    font-size: 0.78rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px 8px 30px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .item.top {
    padding-left: 12px;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .grow {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .count {
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .count.bad {
    color: var(--danger);
    font-weight: 600;
  }

  .unseen {
    margin: 10px 12px 0 30px;
  }

  .new-btn {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: var(--bar-h, 44px);
    box-sizing: border-box;
    padding: 0 20px 0 16px;
    border: none;
    border-radius: var(--radius);
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }

  .topbar {
    display: flex;
    align-items: stretch;
    gap: 10px;
  }

  .topbar .bar {
    flex: 1;
    min-width: 0;
  }

  .search {
    display: flex;
    flex: 0 1 300px;
    align-items: center;
    gap: 8px;
    min-width: 160px;
    height: 44px;
    margin: 0;
    padding: 0 10px 0 14px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    color: var(--text-dim);
  }

  .layout {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
    gap: 14px;
    align-items: stretch;
  }

  .main-col {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .bar {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    padding: 4px 6px 4px 12px;
  }

  .crumb-ico {
    display: inline-flex;
  }

  .total {
    margin-left: auto;
  }

  .plain {
    display: inline-flex;
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  .pane {
    flex: 1;
    min-height: 240px;
    padding: 6px 12px 18px;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 80px 16px;
    text-align: center;
  }

  .empty p {
    margin: 0;
    max-width: 460px;
  }

  .empty button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-top: 8px;
  }

  .small {
    font-size: 0.82rem;
  }

  .row {
    display: grid;
    grid-template-columns: 24px minmax(0, 1fr) auto 10px auto 32px;
    align-items: center;
    gap: 12px;
    min-height: 60px;
    padding: 8px;
    border: 1px solid transparent;
    border-bottom-color: var(--border);
    border-radius: 8px;
    cursor: pointer;
    user-select: none;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.sel {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .row.off {
    opacity: 0.65;
  }

  .kind {
    display: inline-flex;
    color: var(--accent);
  }

  .main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .name {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .name strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .unseen-dot {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--accent);
  }

  .cur {
    overflow: hidden;
    color: var(--text-dim);
    font-size: 0.85rem;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .mono {
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
  }

  .err {
    overflow: hidden;
    color: var(--danger);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .times {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 2px;
    white-space: nowrap;
  }

  .state {
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: var(--text-dim);
  }

  .state.ok {
    background: var(--ok);
  }

  .state.error {
    background: var(--danger);
  }

  .state.new {
    background: var(--accent);
  }

  .more {
    display: inline-flex;
    justify-content: center;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .fab {
    display: none;
  }

  @media (max-width: 900px) {
    .new-desktop {
      display: none;
    }

    .topbar {
      flex-wrap: wrap;
    }

    .search {
      flex: 1 1 100%;
    }

    /* Leiste genau --bar-h hoch, auch mit größerer Schrift des Systems; lange Pfade rollen. */
    .topbar .bar {
      flex: 1 1 0;
      height: var(--bar-h, 44px);
      min-height: 0;
      flex-wrap: nowrap;
      overflow-x: auto;
      overflow-y: hidden;
      scrollbar-width: none;
      white-space: nowrap;
    }

    .pane {
      padding: 4px 8px 90px;
    }

    .row {
      grid-template-columns: 22px minmax(0, 1fr) 10px 32px;
    }

    .times {
      display: none;
    }

    .fab {
      display: block;
      position: fixed;
      right: 18px;
      /* Über der unteren Leiste und dem Player; --bottom-nav enthält schon den sicheren Rand. */
      bottom: calc(var(--player-space, 0px) + var(--bottom-nav, 0px) + 16px);
      z-index: 30;
    }

    .fab-btn {
      display: grid;
      place-items: center;
      width: 58px;
      height: 58px;
      padding: 0;
      border: none;
      border-radius: 18px;
      background: var(--accent);
      color: var(--accent-text);
      box-shadow: var(--shadow);
    }
  }

  /* Leiste über dem Inhalt: auf dem Rechner überall dieselbe Höhe (--bar-h); was nicht passt,
     rollt seitlich statt die Leiste höher zu machen. */
  @media (min-width: 901px) {
    .topbar {
      height: var(--bar-h, 44px);
    }

    .topbar .bar {
      flex-wrap: nowrap;
      overflow-x: auto;
      overflow-y: hidden;
      scrollbar-width: none;
      white-space: nowrap;
    }
  }
</style>
