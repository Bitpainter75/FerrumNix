<script>
  // Detail einer Beobachtung: Kopf mit Zustand und Knöpfen, darunter der Verlauf der Ereignisse.
  // Bei Releases mit den geladenen Dateien und dem Link zu den Release-Notes, bei Seiten
  // zusätzlich die gespeicherten Stände mit Vergleich zweier Stände (zeilenweise, wie der
  // Versionsverlauf des Wikis).
  import { untrack } from 'svelte'
  import { diffLines } from 'diff'
  import Icon from '../Icon.svelte'
  import Resizer from '../Resizer.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { formatBytes } from '../../lib/format.js'
  import { when, relativeTime } from '../../lib/backup.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { routeFor } from '../../lib/files.js'
  import { listEvents, listSnapshots, getSnapshot, releasesUrl, sourceUrl, openSource, intervalText, watchState, patternFromName, watchTarget, linkReason } from '../../lib/watch.js'

  let { watch, checking = false, version = 0, onclose, onedit, onduplicate, oncheck, ontoggle, ondelete } = $props()

  let events = $state([])
  let snapshots = $state([])
  let error = $state('')
  let loading = $state(false)
  let tab = $state('events')

  // Vergleich: a ist der ältere, b der neuere Stand (Nummern der Stände).
  let a = $state(null)
  let b = $state(null)
  let texts = $state({})
  let diffBusy = $state(false)

  let lang = $derived(currentLanguage())
  let wstate = $derived(watchState(watch))
  let target = $derived(watchTarget(watch))

  async function load(id) {
    loading = true
    error = ''
    try {
      const [ev, sn] = await Promise.all([listEvents(id, 100), watch.kind === 'page' ? listSnapshots(id) : Promise.resolve([])])
      if (id !== watch.id) return
      events = ev || []
      snapshots = sn || []
      // Vorgabe für den Vergleich: der neueste gegen den davor.
      const sorted = [...snapshots].sort((x, y) => y.at - x.at)
      b = sorted[0]?.id ?? null
      a = sorted[1]?.id ?? null
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  }

  // Neu laden, wenn eine andere Beobachtung gewählt wird oder sie geprüft wurde.
  $effect(() => {
    const id = watch.id
    version
    untrack(() => {
      texts = {}
      load(id)
    })
  })

  $effect(() => {
    if (watch.kind !== 'page' && tab === 'snapshots') tab = 'events'
  })

  async function textOf(sid) {
    if (texts[sid] !== undefined) return texts[sid]
    const res = await getSnapshot(watch.id, sid)
    texts = { ...texts, [sid]: res.text || '' }
    return texts[sid]
  }

  let parts = $state([])
  $effect(() => {
    const from = a
    const to = b
    if (tab !== 'snapshots' || !to) {
      parts = []
      return
    }
    untrack(() => {
      diffBusy = true
      Promise.all([from ? textOf(from) : Promise.resolve(''), textOf(to)])
        .then(([x, y]) => {
          if (from === a && to === b) parts = diffLines(x, y)
        })
        .catch((err) => (error = errorText(err)))
        .finally(() => (diffBusy = false))
    })
  })

  // Der neueste Release im Verlauf hatte keine passende Datei: im Kopf deutlich sagen.
  let lastNoMatch = $derived(watch.kind === 'release' && !!events.find((e) => e.kind === 'release')?.release?.noMatch)

  // Muster anpassen: Dialog mit Vorschau, wahlweise mit einer Vorlage aus einem Dateinamen.
  const adjust = (pattern = '') => onedit?.({ pattern, preview: true })

  let sortedSnapshots = $derived([...snapshots].sort((x, y) => y.at - x.at))
  let changes = $derived(parts.filter((p) => p.added || p.removed).length)

  function openFolder(path) {
    if (target) navigate(routeFor(target.area, path))
  }

  // Eine geladene Datei in ihrem Ordner auswählen.
  function showAsset(path) {
    const area = (watch.release || watch.page)?.area
    if (area) showInFolder(area, path)
  }

  function eventTitle(e) {
    if (e.kind === 'release' && e.release) return e.release.name && e.release.name !== e.release.tag ? `${e.release.tag}: ${e.release.name}` : e.release.tag
    if (e.kind === 'change') return t('watch.event.change')
    return t('watch.event.error')
  }

  const eventIcon = { release: 'tag', change: 'refresh', error: 'info' }

  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  // Kontextmenü eines Release-Ereignisses mit dessen Links und Knöpfen: Release-Notes, Muster
  // anpassen (wenn eine Datei nicht passte), geladene Dateien im Ordner zeigen. Andere Ereignisse
  // haben keine eigenen Aktionen.
  function eventItems(e) {
    const r = e.release || {}
    const items = []
    if (r.url) items.push({ icon: 'external', label: t('watch.releaseNotes'), action: () => window.open(r.url, '_blank', 'noopener,noreferrer') })
    if (r.noMatch || r.unmatchedPatterns?.length) items.push({ icon: 'edit', label: t('watch.adjustPatterns'), action: () => adjust() })
    const done = [...(r.assets || []).filter((as) => as.downloaded && as.path), ...(e.links || []).filter((l) => l.state === 'done' && l.path)]
    if (done.length && items.length) items.push({ divider: true })
    for (const as of done) items.push({ icon: 'folder', label: as.name, action: () => showAsset(as.path) })
    return items
  }

  function eventMenu(ev, e) {
    const items = eventItems(e)
    if (!items.length) return
    ev?.preventDefault?.()
    ctx = { x: ev ? ev.clientX : null, y: ev ? ev.clientY : null, title: ev ? '' : eventTitle(e), items }
  }
</script>

<aside class="detail card" style={panelStyle('watch-detail')}>
  <Resizer name="watch-detail" side="right" label={t('panel.resize')} />
  <!-- Gerollt wird innen, damit der Griff an der Kante beim Rollen stehen bleibt. -->
  <div class="scroll">
  <header>
    <button class="icon back" onclick={onclose} aria-label={t('watch.back')}><Icon name="close" size={18} /></button>
    <span class="kind"><Icon name={watch.kind === 'release' ? 'tag' : 'globe'} size={18} /></span>
    <h2 title={watch.name}>{watch.name}</h2>
  </header>

  <div class="facts">
    <div class="state {wstate}">
      <span class="dot"></span>{t('watch.state.' + wstate)}
      {#if checking}<span class="dim small">{t('watch.checking')}</span>{/if}
    </div>
    {#if watch.kind === 'release' && watch.release}
      <a class="src" href={releasesUrl(watch.release.repo)} target="_blank" rel="noopener noreferrer">{watch.release.repo}</a>
    {:else if watch.page}
      <a class="src" href={watch.page.url} target="_blank" rel="noopener noreferrer">{watch.page.url}</a>
      {#if watch.page.selector}<span class="dim small mono">{watch.page.selector}</span>{/if}
    {/if}
    {#if watch.current}<div class="current"><span class="dim small">{t('watch.current')}</span> <span class:mono={watch.kind === 'release'}>{watch.current}</span></div>{/if}
    <dl>
      <dt>{t('watch.lastChange')}</dt>
      <dd>{watch.lastChange ? relativeTime(watch.lastChange, lang) : t('watch.never')}</dd>
      <dt>{t('watch.lastCheck')}</dt>
      <dd>{watch.lastCheck ? relativeTime(watch.lastCheck, lang) : t('watch.never')}</dd>
      <dt>{t('watch.nextCheck')}</dt>
      <dd>{watch.enabled && watch.nextCheck ? relativeTime(watch.nextCheck, lang) : t('watch.paused')}</dd>
      <dt>{t('watch.interval')}</dt>
      <dd>{intervalText(watch.intervalMinutes, t)}</dd>
      {#if target}
        <dt>{t('watch.target')}</dt>
        <dd><button class="link" onclick={() => openFolder(target.path)}>{target.path || t('files.myFiles')}</button></dd>
      {/if}
    </dl>
    {#if watch.lastError}<p class="error small">{watch.lastError}</p>{/if}
    {#if lastNoMatch}
      <div class="nomatch">
        <span><Icon name="alert" size={16} /> {t('watch.lastNoMatch')}</span>
        <button onclick={() => adjust()}>{t('watch.adjustPatterns')}</button>
      </div>
    {/if}
  </div>

  <div class="actions">
    <button onclick={oncheck} disabled={checking}><Icon name="refresh" size={16} /> {t('watch.checkNow')}</button>
    <button onclick={onedit}><Icon name="edit" size={16} /> {t('watch.editShort')}</button>
    {#if sourceUrl(watch)}<button onclick={() => openSource(watch)} title={sourceUrl(watch)}><Icon name="external" size={16} /> {t('watch.openInBrowser')}</button>{/if}
    {#if onduplicate}<button onclick={onduplicate} title={t('watch.duplicate')}><Icon name="copy" size={16} /> {t('watch.duplicate')}</button>{/if}
    <button onclick={ontoggle}><Icon name={watch.enabled ? 'pause' : 'play'} size={16} /> {watch.enabled ? t('watch.pause') : t('watch.resume')}</button>
    <button class="danger" onclick={ondelete} title={t('watch.delete')} aria-label={t('watch.delete')}><Icon name="trash" size={16} /></button>
  </div>

  {#if watch.kind === 'page'}
    <div class="tabs" role="tablist">
      <button role="tab" aria-selected={tab === 'events'} class:on={tab === 'events'} onclick={() => (tab = 'events')}>{t('watch.events')}</button>
      <button role="tab" aria-selected={tab === 'snapshots'} class:on={tab === 'snapshots'} onclick={() => (tab = 'snapshots')}>{t('watch.snapshots')} {snapshots.length ? `(${snapshots.length})` : ''}</button>
    </div>
  {:else}
    <h3>{t('watch.events')}</h3>
  {/if}

  {#if error}<p class="error small">{error}</p>{/if}

  {#if tab === 'events'}
    <ol class="events" class:loading>
      {#each events as e (e.id)}
        <li class={e.kind} oncontextmenu={(ev) => eventMenu(ev, e)} use:longpress={() => eventMenu(null, e)}>
          <span class="eico"><Icon name={eventIcon[e.kind] || 'info'} size={16} /></span>
          <div class="ebody">
            <div class="ehead">
              <strong>{eventTitle(e)}</strong>
              {#if e.release?.prerelease}<span class="pill">{t('watch.prereleaseShort')}</span>{/if}
              <span class="dim small" title={when(e.at, lang)}>{relativeTime(e.at, lang)}</span>
            </div>
            {#if e.summary && e.kind !== 'release'}<p class="summary" class:error={e.kind === 'error'}>{e.summary}</p>{/if}
            {#if e.release}
              {@const pick = e.release.noMatch || e.release.unmatchedPatterns?.length > 0}
              {#if e.release.url}
                <a class="small" href={e.release.url} target="_blank" rel="noopener noreferrer">{t('watch.releaseNotes')}</a>
              {/if}
              {#if e.release.noMatch}
                <div class="nomatch">
                  <span><Icon name="alert" size={16} /> {t('watch.noMatch')}</span>
                  <span class="dim small">{t('watch.noMatchHint')}</span>
                  <button onclick={() => adjust()}>{t('watch.adjustPatterns')}</button>
                </div>
              {:else if e.release.unmatchedPatterns?.length}
                <p class="small unmatched">
                  {t('watch.unmatchedPatterns', { p: e.release.unmatchedPatterns.join(', ') })}
                  <button class="link" onclick={() => adjust()}>{t('watch.adjustPatterns')}</button>
                </p>
              {/if}
              {#if e.release.assets?.length}
                <ul class="assets">
                  {#each e.release.assets as as (as.name)}
                    <li>
                      <span class="mark" class:ok={as.downloaded} class:bad={!!as.error}>
                        <Icon name={as.downloaded ? 'check' : as.error ? 'close' : 'download'} size={14} />
                      </span>
                      {#if as.downloaded && as.path}
                        <button class="link aname" title={as.path} onclick={() => showAsset(as.path)}>{as.name}</button>
                      {:else if pick && !as.error}
                        {@const p = patternFromName(as.name, e.release.tag)}
                        <button class="link aname" title={t('watch.usePattern', { p })} onclick={() => adjust(p)}>{as.name}</button>
                      {:else}
                        <span class="aname">{as.name}</span>
                      {/if}
                      <span class="dim small">{formatBytes(as.size)}</span>
                      {#if as.error}<span class="error small full">{as.error}</span>{/if}
                    </li>
                  {/each}
                </ul>
              {/if}
            {/if}
            {#if e.links?.length}
              <ul class="assets">
                {#each e.links as l, i (i)}
                  {@const ok = l.state === 'done'}
                  <li>
                    <span class="mark" class:ok class:bad={l.state === 'error'}>
                      <Icon name={ok ? 'check' : l.state === 'error' ? 'close' : l.state === 'waiting' ? 'clock' : 'info'} size={14} />
                    </span>
                    {#if ok && l.path}
                      <button class="link aname" title={l.path} onclick={() => showAsset(l.path)}>{l.name}</button>
                    {:else}
                      <span class="aname" title={l.url || l.link}>{l.name || l.link}</span>
                    {/if}
                    <span class="dim small">{ok && l.size ? formatBytes(l.size) : ''}</span>
                    {#if !ok}
                      <span class="small full" class:error={l.state === 'error'} class:dim={l.state !== 'error'}>
                        {linkReason(l.state === 'unchanged' ? 'unchanged' : l.error, t)}
                        {#if l.state === 'waiting'}{t('watch.linkWaiting')}{/if}
                      </span>
                    {/if}
                  </li>
                {/each}
              </ul>
            {/if}
          </div>
        </li>
      {:else}
        {#if !loading}<li class="none dim">{t('watch.noEvents')}</li>{/if}
      {/each}
    </ol>
  {:else}
    {#if sortedSnapshots.length < 1}
      <p class="dim">{t('watch.noSnapshots')}</p>
    {:else}
      <div class="compare">
        <label>
          <span class="dim small">{t('watch.compareFrom')}</span>
          <select bind:value={a}>
            <option value={null}>{t('watch.compareNothing')}</option>
            {#each sortedSnapshots as s (s.id)}<option value={s.id}>{when(s.at, lang)}</option>{/each}
          </select>
        </label>
        <label>
          <span class="dim small">{t('watch.compareTo')}</span>
          <select bind:value={b}>
            {#each sortedSnapshots as s (s.id)}<option value={s.id}>{when(s.at, lang)}</option>{/each}
          </select>
        </label>
      </div>
      <p class="dim small legend">
        <span class="del">{t('watch.legendOld')}</span> <span class="add">{t('watch.legendNew')}</span>
        {#if !diffBusy && b}<span>{changes ? t('watch.changes', { n: changes }) : t('watch.noChanges')}</span>{/if}
      </p>
      <pre class:loading={diffBusy}>{#each parts as p, i (i)}<span class:add={p.added} class:del={p.removed}>{p.value}</span>{/each}</pre>
    {/if}
  {/if}
</div>
</aside>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .detail {
    /* Breite verstellbar, höchstens 45 % des Fensters. */
    width: min(var(--panel-watch-detail, 400px), 45vw);
    flex: none;
    align-self: flex-start;
    position: sticky;
    top: var(--panel-top, var(--topbar));
    height: var(--panel-fill, calc(100dvh - var(--topbar) - var(--gap-edge)));
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0 0 16px;
    display: flex;
    flex-direction: column;
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border);
  }

  header h2 {
    flex: 1;
    min-width: 0;
    margin: 0;
    overflow: hidden;
    font-size: 1.05rem;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .kind {
    display: inline-flex;
    color: var(--accent);
  }

  .back {
    order: 3;
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .facts {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px 14px 0;
  }

  .state {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
  }

  .dot {
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: var(--text-dim);
  }

  .state.ok .dot {
    background: var(--ok);
  }

  .state.error .dot {
    background: var(--danger);
  }

  .state.new .dot {
    background: var(--accent);
  }

  .src {
    overflow: hidden;
    color: var(--accent);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .current {
    overflow-wrap: anywhere;
  }

  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 4px 12px;
    margin: 6px 0 0;
    font-size: 0.88rem;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 12px 14px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
  }

  .actions .danger {
    margin-left: auto;
    color: var(--danger);
  }

  h3 {
    margin: 4px 14px 6px;
    font-size: 0.8rem;
    color: var(--text-dim);
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .tabs {
    display: flex;
    gap: 4px;
    margin: 0 14px 8px;
    border-bottom: 1px solid var(--border);
  }

  .tabs button {
    padding: 8px 10px;
    border: none;
    border-bottom: 2px solid transparent;
    border-radius: 0;
    background: none;
    color: var(--text-dim);
  }

  .tabs button.on {
    border-bottom-color: var(--accent);
    color: var(--accent);
    font-weight: 600;
  }

  .events {
    list-style: none;
    margin: 0;
    padding: 0 14px;
  }

  .events.loading,
  pre.loading {
    opacity: 0.6;
  }

  .events li {
    display: flex;
    gap: 10px;
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
  }

  .events li.none {
    border: none;
  }

  .eico {
    display: inline-flex;
    padding-top: 2px;
    color: var(--accent);
  }

  li.error .eico {
    color: var(--danger);
  }

  .ebody {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .ehead {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 6px;
  }

  .ehead strong {
    overflow-wrap: anywhere;
  }

  .summary {
    margin: 0;
    font-size: 0.88rem;
    overflow-wrap: anywhere;
  }

  .pill {
    padding: 0 7px;
    border-radius: 999px;
    background: var(--surface-3);
    color: var(--text-dim);
    font-size: 0.72rem;
  }

  .assets {
    list-style: none;
    margin: 2px 0 0;
    padding: 0;
  }

  .assets li {
    display: grid;
    grid-template-columns: 18px minmax(0, 1fr) auto;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
    border: none;
    font-size: 0.85rem;
  }

  .assets .full {
    grid-column: 2 / -1;
  }

  .mark {
    display: inline-flex;
    color: var(--text-dim);
  }

  .mark.ok {
    color: var(--ok);
  }

  .mark.bad {
    color: var(--danger);
  }

  .aname {
    min-width: 0;
    overflow: hidden;
    text-align: left;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    text-align: left;
  }

  .link:hover {
    text-decoration: underline;
  }

  /* Keine Datei passte zu den Mustern: deutlich, mit Weg zum Anpassen. */
  .nomatch {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    margin: 4px 0;
    padding: 8px 10px;
    border: 1px solid var(--accent);
    border-radius: var(--radius);
    background: var(--accent-soft);
    font-size: 0.88rem;
  }

  .nomatch > span:first-child {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
  }

  .unmatched {
    margin: 0;
    color: var(--text-dim);
    overflow-wrap: anywhere;
  }

  .unmatched .link {
    margin-left: 6px;
  }

  .compare {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 8px;
    padding: 0 14px;
  }

  .compare label {
    margin: 0;
  }

  .compare select {
    width: 100%;
    margin-top: 2px;
  }

  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 8px 14px 6px;
  }

  pre {
    margin: 0 14px;
    padding: 10px;
    border-radius: 8px;
    background: var(--surface-2);
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.8rem;
  }

  .add {
    background: color-mix(in srgb, var(--ok) 22%, transparent);
  }

  .del {
    background: color-mix(in srgb, var(--danger) 22%, transparent);
    text-decoration: line-through;
  }

  .mono {
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
  }

  .small {
    font-size: 0.8rem;
  }

  .error {
    margin: 0;
  }

  /* Schmaler als 1100 px: das Detail liegt als eigene Ansicht über der Liste. */
  @media (max-width: 1100px) {
    .detail {
      position: fixed;
      /* Unten bis über Player-Leiste und untere Leiste, sonst verdecken sie das Ende. */
      inset: var(--topbar) 0 calc(var(--player-space, 0px) + var(--bottom-nav, 0px)) 0;
      z-index: 35;
      width: auto;
      height: auto;
      /* Ohne das gilt align-self: flex-start von oben auch für das fest positionierte Detail:
         der Browser dehnt es dann nicht zwischen top und bottom, sondern macht es so hoch wie
         seinen Inhalt. Langer Verlauf oder Unterschied ragte über den Bildschirm hinaus (oben
         abgeschnitten), der Rollbereich darin hatte nichts zu rollen. */
      align-self: stretch;
      border-radius: 0;
      border-width: 1px 0 0;
      padding-bottom: calc(16px + var(--safe-foot));
    }

    .detail :global(.resizer) {
      display: none;
    }
  }
</style>
