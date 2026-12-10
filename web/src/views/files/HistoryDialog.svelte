<script>
  // Versionsverlauf einer Seite: frühere Fassungen ansehen, mit dem aktuellen Stand vergleichen
  // und zurückholen. Zurückholen legt den aktuellen Stand selbst wieder als Version ab, es geht
  // also nichts verloren.
  import { onMount } from 'svelte'
  import { diffLines } from 'diff'
  import Dialog from './Dialog.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { listVersions, getVersion, restoreVersion } from '../../lib/wiki.js'
  import { listnav } from '../../lib/listnav.js'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'

  let { area, path, current, etag, canWrite, onclose, onrestored } = $props()

  let versions = $state([])
  let chosen = $state(null)
  let error = $state('')
  let busy = $state(false)

  onMount(async () => {
    try {
      versions = await listVersions(area, path)
    } catch (err) {
      error = errorText(err)
    }
  })

  async function choose(v) {
    try {
      chosen = await getVersion(v.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  // Unterschiede zeilenweise: was die alte Fassung hatte (rot) und was heute dasteht (grün).
  let parts = $derived(chosen ? diffLines(chosen.content, current) : [])

  async function restore() {
    if (!chosen || !(await askConfirm(t('history.restoreConfirm')))) return
    busy = true
    try {
      await restoreVersion(chosen.id, etag)
      onrestored?.()
      onclose()
    } catch (err) {
      error = err.code === 'conflict' ? t('history.conflict') : errorText(err)
    } finally {
      busy = false
    }
  }

  // Kontextmenü einer Version (Rechtsklick, auf dem Handy langes Drücken): vergleichen wie ein
  // Klick, zurückholen wie der Knopf im Fuß, vorher wird die Version gewählt.
  let ctx = $state(null)
  function versionMenu(e, v) {
    if (e) e.preventDefault()
    const items = [{ icon: 'diff', label: t('backup.diff.compare'), action: () => choose(v) }]
    if (canWrite) {
      items.push({ divider: true })
      items.push({ icon: 'restore', label: t('history.restore'), disabled: busy, action: () => restoreFrom(v) })
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : when(v.createdAt), items }
  }

  async function restoreFrom(v) {
    if (chosen?.id !== v.id) await choose(v)
    if (chosen?.id === v.id) await restore()
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
</script>

<Dialog title={t('editor.history')} {onclose} large>
  {#if error}<p class="error">{error}</p>{/if}
  <div class="layout">
    <div class="list" use:listnav>
      {#each versions as v (v.id)}
        <button class="ver" class:on={chosen?.id === v.id} data-nav onclick={() => choose(v)} oncontextmenu={(e) => versionMenu(e, v)} use:longpress={() => versionMenu(null, v)}>
          <span>{when(v.createdAt)}</span>
          <span class="dim small">{v.author || t('history.unknown')} {formatBytes(v.size)}{v.note ? ' ' + t('history.note.' + v.note) : ''}</span>
        </button>
      {:else}
        <p class="dim">{t('history.none')}</p>
      {/each}
    </div>
    {#if chosen}
      <div class="diff">
        <p class="dim small legend"><span class="del">{t('history.legendOld')}</span> <span class="add">{t('history.legendNow')}</span></p>
        <pre>{#each parts as p}<span class:add={p.added} class:del={p.removed}>{p.value}</span>{/each}</pre>
      </div>
    {/if}
  </div>
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
  {#snippet actions()}
    <button onclick={onclose}>{t('files.close')}</button>
    {#if canWrite}<button class="accent" disabled={!chosen || busy} onclick={restore}>{t('history.restore')}</button>{/if}
  {/snippet}
</Dialog>

<style>
  .layout {
    display: grid;
    grid-template-columns: 220px minmax(0, 1fr);
    gap: 14px;
    min-height: 300px;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 60dvh;
    overflow-y: auto;
  }

  .ver {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    padding: 8px 10px;
    border: 1px solid transparent;
    border-radius: 8px;
    background: none;
    text-align: left;
  }

  .ver:hover {
    background: var(--surface-2);
  }

  .ver.on {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .small {
    font-size: 0.8rem;
  }

  .diff {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .legend {
    margin: 0 0 6px;
  }

  pre {
    flex: 1;
    margin: 0;
    max-height: 56dvh;
    overflow: auto;
    padding: 10px;
    border-radius: 8px;
    background: var(--surface-2);
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.84rem;
  }

  .add {
    background: color-mix(in srgb, var(--ok) 22%, transparent);
  }

  .del {
    background: color-mix(in srgb, var(--danger) 22%, transparent);
    text-decoration: line-through;
  }

  @media (max-width: 720px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }

    .list {
      max-height: 30dvh;
    }
  }
</style>
