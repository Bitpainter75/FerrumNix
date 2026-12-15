<script>
  // Vorschau für das Ablegen mehrerer Dokumente (Detailleiste und Dialog): Zielordner mit Zahl und
  // einem Beispiel, dazu, was aus welchem Grund liegen bleibt. Der Server rechnet alles in einer
  // Anfrage. plan ist null, solange der Stand nicht zur Auswahl passt; gezeigt wird bis dahin der
  // letzte.
  import { previewFiling, docTitle } from '../../lib/docs.js'
  import { skipReasons, skipText } from '../../lib/inboxfiling.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'

  // fields: aus bulkFilingFields.
  let { docs = [], areas = [], fields, plan = $bindable(null) } = $props()

  const shown = 3
  let last = $state.raw(null)
  let error = $state('')
  // Alles, wovon das Ziel abhängt: ändert sich davon nichts, wird nicht neu gefragt.
  let key = $derived(
    JSON.stringify([
      fields,
      docs.map((d) => [d.id, d.status, d.level, d.path, d.title, d.correspondentId, d.docTypeId, d.date, d.storagePathId, d.tagIds, d.duplicateOf?.id]),
      docData.storagePaths.map((s) => [s.id, s.template, s.areaId]),
    ]),
  )
  let seq = 0
  $effect(() => {
    key
    const n = ++seq
    plan = null
    if (offline.active) return
    const timer = setTimeout(async () => {
      try {
        const res = await previewFiling(docs.map((d) => d.id), fields)
        if (n !== seq) return
        last = plan = res
        error = ''
      } catch (err) {
        if (n !== seq) return
        last = null
        error = errorText(err)
      }
    }, 300)
    return () => clearTimeout(timer)
  })

  const titleOf = (id) => {
    const d = docs.find((x) => x.id === id)
    return d ? docTitle(d) : ''
  }
  function areaName(x) {
    const a = areas.find((y) => y.id === x.areaId)
    if (!a) return x.area
    return a.own ? t('files.myFiles') : a.kind === 'personal' ? t('files.sharedBy', { name: a.ownerName }) : a.name
  }
</script>

<div class="plan" aria-live="polite">
  {#if error}<p class="error">{error}</p>{/if}
  {#if last}
    {#if last.targets.length}
      <p class="dim">{t('storage.willFileTo')}</p>
      <ul>
        {#each last.targets.slice(0, shown) as x (x.areaId + ':' + x.dir)}
          <li>
            <span class="n">{x.count}</span>
            <span class="where"><span>{areaName(x)}</span> / {#if x.dir}<span class="mono">{x.dir}/</span>{/if}<br /><span class="dim">{x.count > 1 ? t('docbulk.fileExample', { name: x.file }) : x.file}</span></span>
          </li>
        {/each}
      </ul>
      {#if last.targets.length > shown}<p class="dim">{t('docbulk.fileMoreFolders', { n: last.targets.length - shown })}</p>{/if}
    {/if}
    {#if last.skipped.length}
      <div class="skip">
        <span>{t('docbulk.fileSkipped', { n: last.skipped.length })}</span>
        {#each skipReasons(last.skipped, titleOf) as r (r.code)}<span class="dim">{skipText(r, t)}</span>{/each}
      </div>
    {/if}
    {#if last.filed}<p class="dim">{t('docbulk.fileAlready', { n: last.filed })}</p>{/if}
  {/if}
</div>

<style>
  .plan {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 0.8rem;
    line-height: 1.45;
  }

  p,
  ul {
    margin: 0;
  }

  ul {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }

  .n {
    flex: none;
    min-width: 1.5em;
    font-weight: 600;
    text-align: right;
  }

  .where {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .mono {
    font-family: var(--font-mono);
    font-size: 0.95em;
  }

  .skip {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 6px 8px;
    border: 1px dashed var(--border);
    border-radius: 8px;
    overflow-wrap: anywhere;
  }
</style>
