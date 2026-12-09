<script>
  // Inhalt eines Archivs im Betrachter: Baum der Ordner und Dateien, Vorschau einzelner Einträge
  // (Bild, PDF, Video, Ton, Text), Entpacken ganz oder der Auswahl in einen neuen Ordner.
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { fileKind, needsPreview } from '../../lib/files.js'
  import { listArchive, buildArchiveTree, archiveFileUrl, extractArchive, minimalSelection } from '../../lib/archive.js'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'

  let { area, path, canWrite = false, onextracted } = $props()

  let tree = $state(null)
  let info = $state({ total: 0, truncated: false, skipped: 0 })
  let error = $state('')
  let loading = $state(true)
  let open = $state(new Set())
  let picked = $state(new Set())
  let preview = $state(null)
  let previewText = $state('')
  let busy = $state(false)
  let result = $state(null)

  $effect(() => {
    const p = path
    loading = true
    error = ''
    tree = null
    picked = new Set()
    preview = null
    result = null
    listArchive(area, p)
      .then((res) => {
        if (p !== path) return
        tree = buildArchiveTree(res.entries)
        info = { total: res.total, truncated: res.truncated, skipped: res.skipped || 0 }
        // Ein einzelner Ordner oben wird gleich aufgeklappt.
        if (tree.children.length === 1 && tree.children[0].isDir) open = new Set([tree.children[0].path])
      })
      .catch((err) => (error = errorText(err)))
      .finally(() => (loading = false))
  })

  function toggleOpen(p) {
    const s = new Set(open)
    s.has(p) ? s.delete(p) : s.add(p)
    open = s
  }

  function togglePick(p) {
    const s = new Set(picked)
    s.has(p) ? s.delete(p) : s.add(p)
    picked = s
  }

  // RAW, HEIC und TIFF zeigt der Browser nicht selbst; aus Archiven gibt es keine Vorschau dafür.
  const viewable = (name) => !needsPreview(name) && ['image', 'pdf', 'video', 'audio', 'text', 'markdown'].includes(fileKind(name))

  async function show(node) {
    if (!viewable(node.name)) return
    preview = node
    previewText = ''
    const k = fileKind(node.name)
    if (k === 'text' || k === 'markdown') {
      try {
        const r = await fetch(archiveFileUrl(area, path, node.path), { credentials: 'same-origin' })
        if (!r.ok) throw new Error()
        const body = await r.text()
        if (preview === node) previewText = body.length > 1_000_000 ? body.slice(0, 1_000_000) : body
      } catch {
        if (preview === node) previewText = t('files.previewFailed')
      }
    }
  }

  async function extract(all) {
    busy = true
    error = ''
    result = null
    try {
      result = await extractArchive(area, path, all ? [] : minimalSelection([...picked]))
      picked = new Set()
      onextracted?.(result)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  // Kontextmenü eines Eintrags (Rechtsklick, auf dem Handy langes Drücken) mit den Aktionen der
  // Zeile und der Leiste. Mit Schreibrecht wird ein nicht gewählter Eintrag zuvor allein gewählt
  // (langes Drücken ergänzt die Auswahl), Entpacken der Auswahl gilt dann für ihn.
  let ctx = $state(null)
  function entryMenu(e, c) {
    if (e) e.preventDefault()
    if (canWrite && !picked.has(c.path)) picked = e ? new Set([c.path]) : new Set([...picked, c.path])
    const items = []
    if (c.isDir) items.push({ icon: 'folder', label: t('files.open'), action: () => toggleOpen(c.path) })
    else {
      if (viewable(c.name)) items.push({ icon: 'eye', label: t('archive.show'), action: () => show(c) })
      items.push({ icon: 'download', label: t('files.download'), href: archiveFileUrl(area, path, c.path, true) })
    }
    if (canWrite) {
      items.push({ divider: true })
      items.push({ icon: 'folder-up', label: t('archive.extractSelected', { n: picked.size }), disabled: busy || !picked.size, action: () => extract(false) })
      items.push({ icon: 'folder-up', label: t('archive.extract'), disabled: busy, action: () => extract(true) })
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : c.name, items }
  }
</script>

{#snippet branch(node, depth)}
  {#each node.children as c (c.path)}
    <div class="row" role="group" style:padding-left={depth * 18 + 'px'} oncontextmenu={(e) => entryMenu(e, c)} use:longpress={() => entryMenu(null, c)}>
      {#if canWrite}
        <input type="checkbox" checked={picked.has(c.path)} onchange={() => togglePick(c.path)} aria-label={c.name} />
      {/if}
      {#if c.isDir}
        <button class="name" onclick={() => toggleOpen(c.path)}>
          <Icon name={open.has(c.path) ? 'chevron-down' : 'chevron-right'} size={14} />
          <Icon name="folder" size={16} /><span>{c.name}</span>
        </button>
      {:else}
        <button class="name" class:link={viewable(c.name)} onclick={() => show(c)} title={viewable(c.name) ? t('archive.show') : ''}>
          <span class="spacer"></span><Icon name="file" size={16} /><span>{c.name}</span>
        </button>
        <span class="dim size">{formatBytes(c.size)}</span>
        <span class="dim date">{c.modified ? formatDateTime(new Date(c.modified * 1000).toISOString()) : ''}</span>
        <a class="dl" href={archiveFileUrl(area, path, c.path, true)} title={t('files.download')}><Icon name="download" size={14} /></a>
      {/if}
    </div>
    {#if c.isDir && open.has(c.path)}{@render branch(c, depth + 1)}{/if}
  {/each}
{/snippet}

<div class="archive">
  {#if preview}
    <div class="pv-head">
      <button onclick={() => (preview = null)}><Icon name="chevron-left" size={16} /> {t('archive.back')}</button>
      <strong>{preview.path}</strong>
    </div>
    <div class="pv">
      {#if fileKind(preview.name) === 'image'}
        <img src={archiveFileUrl(area, path, preview.path)} alt={preview.name} />
      {:else if fileKind(preview.name) === 'pdf'}
        <iframe src={archiveFileUrl(area, path, preview.path)} title={preview.name}></iframe>
      {:else if fileKind(preview.name) === 'video'}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video src={archiveFileUrl(area, path, preview.path)} controls playsinline></video>
      {:else if fileKind(preview.name) === 'audio'}
        <audio src={archiveFileUrl(area, path, preview.path)} controls></audio>
      {:else}
        <pre>{previewText}</pre>
      {/if}
    </div>
  {:else}
    <div class="bar">
      <span class="dim">{t('archive.count', { n: info.total })}{info.truncated ? ' ' + t('archive.truncated') : ''}</span>
      {#if info.skipped}<span class="dim">{t('archive.unsafe', { n: info.skipped })}</span>{/if}
      <span class="grow"></span>
      {#if canWrite && tree}
        {#if picked.size}
          <button disabled={busy} onclick={() => extract(false)}>{t('archive.extractSelected', { n: picked.size })}</button>
        {/if}
        <button class="accent" disabled={busy} onclick={() => extract(true)}><Icon name="folder-up" size={16} /> {t('archive.extract')}</button>
      {/if}
    </div>
    {#if result}
      <p class="ok">
        {t('archive.extracted', { n: result.files, dir: result.dir })}
        {#if result.skipped?.length}<span class="dim">{' '}{t('archive.skipped', { n: result.skipped.length })}</span>{/if}
      </p>
    {/if}
    {#if error}<p class="error">{error}</p>{/if}
    {#if loading}
      <p class="dim">{t('archive.loading')}</p>
    {:else if tree}
      <div class="list">{@render branch(tree, 0)}</div>
    {/if}
  {/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .archive {
    width: min(100%, 980px);
    height: 100%;
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0 auto;
    padding: 12px;
    color: var(--text);
    overflow: hidden;
  }

  .bar,
  .pv-head {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }

  .grow {
    flex: 1;
  }

  .list {
    flex: 1;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    padding: 4px 0;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 10px;
    min-height: 32px;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .name {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: 1;
    min-width: 0;
    padding: 2px 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    cursor: default;
  }

  .name span:last-child {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .name.link {
    cursor: pointer;
  }

  .name.link:hover span:last-child {
    color: var(--accent);
    text-decoration: underline;
  }

  .spacer {
    display: inline-block;
    width: 14px;
  }

  .size,
  .date {
    flex: none;
    font-size: 0.82rem;
  }

  .size {
    width: 80px;
    text-align: right;
  }

  .date {
    width: 150px;
  }

  .dl {
    display: inline-flex;
    color: var(--text-dim);
  }

  .pv {
    flex: 1;
    min-height: 0;
    display: grid;
    place-items: center;
    overflow: auto;
  }

  .pv img,
  .pv video {
    max-width: 100%;
    max-height: 100%;
  }

  .pv iframe {
    width: 100%;
    height: 100%;
    border: none;
    background: #fff;
  }

  .pv pre {
    align-self: start;
    justify-self: stretch;
    margin: 0;
    padding: 12px;
    white-space: pre-wrap;
    word-break: break-word;
    background: var(--surface);
    border-radius: 8px;
  }

  .ok {
    margin: 0;
    color: var(--text);
  }

  @media (max-width: 720px) {
    .date {
      display: none;
    }
  }
</style>
