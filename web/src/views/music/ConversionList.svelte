<script>
  // Konvertierungen des Kontos. Anders als in FerrumKix laufen sie auf dem Server weiter, wenn die
  // Seite des Konverters verlassen wird; hier stehen sie mit Format, Stand je Titel, Abbrechen und
  // Entfernen, ein Klick auf den Auftrag öffnet ihn wieder im Konverter. Solange etwas läuft,
  // fragt die Liste jede Sekunde nach.
  import { onMount, onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { routeFor } from '../../lib/files.js'
  import { getConversions, cancelConversion, clearConversions, trackFromFile, jobOutputs } from '../../lib/music.js'
  import { convStatus } from '../../lib/musickix.js'
  import { enqueue } from '../../lib/player.svelte.js'

  const outputs = jobOutputs

  let jobs = $state([])
  let error = $state('')
  let loaded = $state(false)
  let timer = null
  let open = $state(new Set())

  onMount(load)
  onDestroy(() => clearTimeout(timer))

  async function load() {
    clearTimeout(timer)
    try {
      const res = await getConversions()
      jobs = res.jobs || []
      error = ''
      if (res.active) timer = setTimeout(load, 1000)
    } catch (err) {
      error = errorText(err)
    } finally {
      loaded = true
    }
  }

  async function cancel(j) {
    try {
      await cancelConversion(j.id)
    } catch (err) {
      error = errorText(err)
    }
    load()
  }

  async function clear() {
    await clearConversions().catch(() => {})
    load()
  }

  function toggle(id) {
    const s = new Set(open)
    s.has(id) ? s.delete(id) : s.add(id)
    open = s
  }

  // Eine einzelne fertige Datei wird im Ordner ausgewählt, bei mehreren genügt der Ordner.
  function showJob(j) {
    const out = outputs(j)
    if (out.length === 1) showInFolder(j.area, out[0])
    else navigate(routeFor(j.area, j.dir))
  }

  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  // Kontextmenü eines Auftrags mit den Knöpfen seiner Zeile.
  function jobMenu(e, j) {
    e?.preventDefault?.()
    const running = j.status === 'queued' || j.status === 'running'
    const items = [{ icon: 'convert', label: t('files.open'), action: () => navigate('/music?tab=convert&job=' + j.id) }]
    if (outputs(j).length) items.push({ icon: 'queue-music', label: t('music.addQueue'), action: () => enqueue(outputs(j).map((o) => trackFromFile(j.area, o))) })
    items.push({ icon: 'folder', label: t('files.showInFolder'), action: () => showJob(j) })
    items.push({ divider: true })
    items.push(running ? { icon: 'stop', label: t('convert.cancel'), danger: true, action: () => cancel(j) } : { icon: 'close', label: t('convert.remove'), danger: true, action: () => cancel(j) })
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : t('conv.fmt.' + j.format), items }
  }

  function counts(j) {
    const c = { done: 0, failed: 0 }
    for (const it of j.items) if (c[it.status] !== undefined) c[it.status]++
    return c
  }
</script>

<PageBar icon="convert" title={t('convert.listTitle')}>
  {#snippet tools()}
    <button onclick={load} title={t('files.refresh')}><Icon name="refresh" size={18} /></button>
    <button onclick={clear} disabled={!jobs.some((j) => j.finished)} title={t('convert.clear')}><Icon name="broom" size={18} /><span class="lbl">{t('convert.clear')}</span></button>
  {/snippet}
</PageBar>

<section class="convlist">
  {#if error}<p class="error">{error}</p>{/if}
  {#if loaded && !jobs.length}<p class="dim">{t('convert.none')}</p>{/if}
  {#each jobs as j (j.id)}
    {@const c = counts(j)}
    {@const running = j.status === 'queued' || j.status === 'running'}
    <div class="job card" role="group" oncontextmenu={(e) => jobMenu(e, j)} use:longpress={() => jobMenu(null, j)}>
      <div class="jrow">
        <button class="plain toggle" onclick={() => toggle(j.id)} aria-expanded={open.has(j.id)}>
          <Icon name={open.has(j.id) ? 'chevron-down' : 'chevron-right'} size={16} />
        </button>
        <div class="grow">
          <button class="link" onclick={() => navigate('/music?tab=convert&job=' + j.id)}><strong>{t('conv.fmt.' + j.format)}</strong></button>
          {#if j.mode && j.mode !== 'single'}<span class="dim small">{t('conv.mode.' + j.mode)}</span>{/if}
          <span class="dim small">{t('convert.jobInfo', { n: j.items.length, done: c.done })}{c.failed ? ', ' + t('convert.failedCount', { n: c.failed }) : ''}</span>
          <div class="bar"><span style="width: {Math.round((c.done / Math.max(1, j.items.length)) * 100)}%"></span></div>
        </div>
        <span class="status small" class:err={j.status === 'failed'}>{t('convert.status.' + j.status)}</span>
        {#if outputs(j).length}
          <button onclick={() => enqueue(outputs(j).map((o) => trackFromFile(j.area, o)))} title={t('music.addQueue')} aria-label={t('music.addQueue')}><Icon name="queue-music" size={14} /></button>
        {/if}
        <button onclick={() => showJob(j)} title={t('files.showInFolder')} aria-label={t('files.showInFolder')}><Icon name="folder" size={14} /></button>
        {#if running}
          <button onclick={() => cancel(j)}><Icon name="stop" size={14} /> {t('convert.cancel')}</button>
        {:else}
          <button onclick={() => cancel(j)} title={t('convert.remove')} aria-label={t('convert.remove')}><Icon name="close" size={14} /></button>
        {/if}
      </div>
      {#if open.has(j.id)}
        <ul class="items">
          {#each j.items as it (it.area + ':' + it.path)}
            <li class="small">
              <span class="name" title={it.path}>{it.name}</span>
              {#if it.status === 'done'}
                <button class="link" onclick={() => showInFolder(j.area, it.output)} title={it.output}>{it.output.split('/').pop()}</button>
              {:else if it.status === 'failed'}
                <span class="error">{errorText({ code: it.error })}</span>
              {:else}
                <span class="dim">{convStatus(it, j.mode)}</span>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {/each}
</section>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .convlist {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 900px;
  }

  .job {
    padding: 10px 12px;
  }

  .jrow {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .bar {
    height: 6px;
    margin-top: 4px;
    border-radius: 3px;
    background: var(--surface-2);
    overflow: hidden;
  }

  .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 0.3s;
  }

  .status {
    color: var(--text-dim);
  }

  .status.err {
    color: var(--danger);
  }

  .items {
    margin: 8px 0 0;
    padding-left: 30px;
  }

  .items li {
    display: flex;
    gap: 10px;
    padding: 2px 0;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
