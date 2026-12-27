<script>
  // Öffentliche Seite eines Freigabelinks, ohne Anmeldung. Zeigt genau das Geteilte: eine Datei
  // mit Vorschau oder einen Ordner mit Unterordnern, dazu Ansehen und, wenn erlaubt,
  // Herunterladen. Mit Kennwort erst nach Eingabe. Erlaubt der Link das Hochladen, nimmt der gezeigte
  // Ordner neue Dateien an, eine nach der anderen; Ordner werden dabei flach abgelegt.
  import { onMount, untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import Viewer from './files/Viewer.svelte'
  import ItemGrid from './files/ItemGrid.svelte'
  import { t, errorText } from '../lib/i18n.js'
  import { ApiError } from '../lib/api.js'
  import { uploadFile, filesFromDrop } from '../lib/upload.js'
  import { publicUrls, shareLabel, uploadProblem, limitLabel } from '../lib/shares.js'
  import { instance, logoUrl } from '../lib/instance.svelte.js'
  import { formatBytes, formatDateTime } from '../lib/format.js'
  import { joinPath, crumbs, hasThumb, sortEntries } from '../lib/files.js'
  import { iconFor } from './files/icons.js'
  import { coarsePointer } from './files/press.js'

  let { token } = $props()

  // Das Kennzeichen ändert sich während der Seite nicht.
  const urls = publicUrls(untrack(() => token))
  let phase = $state('loading') // loading | password | ready | expired | missing | error
  let info = $state(null)
  let lockedName = $state('')
  let password = $state('')
  let pwError = $state('')
  let dir = $state('')
  let entries = $state([])
  let viewer = $state(null)
  let selected = $state(new Set())

  async function call(url, init) {
    const res = await fetch(url, { credentials: 'same-origin', ...init, headers: { 'X-FerrumNix': '1', ...(init?.headers || {}) } })
    let data = null
    try {
      data = await res.json()
    } catch {
      data = null
    }
    if (!res.ok) throw Object.assign(new ApiError(res.status, data && data.error), { data })
    return data
  }

  async function load() {
    try {
      info = await call(urls.info)
      phase = 'ready'
      if (info.isDir) await openDir('')
    } catch (err) {
      if (err.code === 'password_required') {
        lockedName = err.data?.name || ''
        phase = 'password'
      } else if (err.status === 410) phase = 'expired'
      else if (err.status === 404) phase = 'missing'
      else phase = 'error'
    }
  }

  onMount(load)

  async function unlock(e) {
    e.preventDefault()
    pwError = ''
    try {
      await call(urls.unlock, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password }) })
      password = ''
      await load()
    } catch (err) {
      pwError = err.status === 429 ? t('error.too_many_attempts') : t('share.wrongPassword')
    }
  }

  async function openDir(p) {
    const res = await call(urls.list(p))
    dir = res.path
    entries = res.entries
    selected = new Set()
  }

  let items = $derived(
    sortEntries(entries).map((e) => ({ key: e.name, name: e.name, isDir: e.isDir, size: e.size, mtime: e.mtime, area: 0, path: joinPath(dir, e.name) })),
  )
  let fileItems = $derived(items.filter((i) => !i.isDir))
  let viewerUrls = $derived({ file: urls.file, preview: urls.preview, download: info?.allowDownload ? urls.download : null })

  // Hochladen: je Datei {id, name, dir, file, size, progress, state queued|running|done|error, error}.
  let ups = $state([])
  let running = false
  let dragging = $state(false)
  let picker = $state()
  let seq = 0
  let abort = null
  let canUpload = $derived(!!info?.allowUpload)
  let upActive = $derived(ups.some((u) => u.state === 'queued' || u.state === 'running'))
  let upDone = $derived(ups.filter((u) => u.state === 'done').length)
  let upFailed = $derived(ups.filter((u) => u.state === 'error').length)

  function addFiles(files) {
    if (!canUpload || !files.length) return
    // Eine neue Wahl räumt weg, was fertig ist.
    if (!upActive) ups = []
    ups.push(...files.map((file) => ({ id: ++seq, name: file.name, dir, file, size: file.size, progress: 0, state: 'queued', error: '' })))
    runUploads()
  }

  async function runUploads() {
    if (running) return
    running = true
    abort = new AbortController()
    const { signal } = abort
    for (let u; !signal.aborted && (u = ups.find((x) => x.state === 'queued')); ) {
      const problem = uploadProblem(u.size, info.uploadLeft, info.uploadMaxFile)
      if (problem) {
        fail(u, new ApiError(413, problem))
        continue
      }
      u.state = 'running'
      try {
        await send(u, signal)
        u.state = 'done'
        info.uploadLeft -= u.size
      } catch (err) {
        if (!signal.aborted) fail(u, err)
      }
    }
    running = false
    if (signal.aborted) ups = []
    // Stand des Servers: andere laden vielleicht zugleich hoch.
    try {
      info = await call(urls.info)
      await openDir(dir)
    } catch {
      // Die Liste bleibt, wie sie war; der nächste Klick meldet den Fehler.
    }
  }

  // Sind über den Link gerade alle Plätze belegt, wartet die Datei eine Weile, statt zu scheitern.
  async function send(u, signal) {
    for (let tries = 0; ; tries++) {
      try {
        return await uploadFile({ url: urls.upload, dir: u.dir, name: u.name, file: u.file, signal, onProgress: (p) => (u.progress = p) })
      } catch (err) {
        if (err.code !== 'too_many_uploads' || tries >= 30 || signal.aborted) throw err
        await new Promise((r) => setTimeout(r, 10000))
      }
    }
  }

  function fail(u, err) {
    u.state = 'error'
    u.error = errorText(err)
  }

  async function drop(e) {
    e.preventDefault()
    dragging = false
    addFiles(await filesFromDrop(e.dataTransfer))
  }

  function dragover(e) {
    if (!canUpload || !e.dataTransfer?.types?.includes('Files')) return
    e.preventDefault()
    dragging = true
  }

  function leaving(e) {
    if (upActive) e.preventDefault()
  }

  function open(it) {
    if (it.isDir) openDir(it.path)
    else viewer = { items: fileItems, index: fileItems.findIndex((f) => f.key === it.key) }
  }

  function click(e, it) {
    if (coarsePointer()) open(it)
    else selected = new Set([it.key])
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
</script>

<svelte:window onbeforeunload={leaving} />

<div class="page">
  <header>
    <span class="brand"><img src={logoUrl(instance.logo, '/icon-192.png')} alt="" />{instance.name || 'FerrumNix'}</span>
    {#if phase === 'ready'}
      <span class="dim who">{t('share.sharedBy', { name: info.owner })}</span>
    {/if}
  </header>

  {#if phase === 'loading'}
    <p class="dim centered">{t('app.loading')}</p>
  {:else if phase === 'password'}
    <form class="card box" onsubmit={unlock}>
      <Icon name="lock" size={32} />
      <h1>{lockedName || t('share.protected')}</h1>
      <p class="dim">{t('share.enterPassword')}</p>
      {#if pwError}<p class="error">{pwError}</p>{/if}
      <!-- svelte-ignore a11y_autofocus -->
      <input type="password" bind:value={password} autocomplete="current-password" autofocus required />
      <button class="accent">{t('share.open')}</button>
    </form>
  {:else if phase === 'expired' || phase === 'missing' || phase === 'error'}
    <div class="card box">
      <Icon name={phase === 'expired' ? 'refresh' : 'close'} size={32} />
      <h1>{t('share.' + phase)}</h1>
      <p class="dim">{t('share.' + phase + 'Hint')}</p>
    </div>
  {:else if info && !info.isDir}
    {@const single = { key: info.name, name: info.name, isDir: false, size: info.size, mtime: info.mtime, area: 0, path: '' }}
    <div class="card box file">
      <button class="preview" onclick={() => (viewer = { items: [single], index: 0 })}>
        {#if hasThumb(info.name)}
          <img src={urls.thumb('', 512, info.name)} alt="" />
        {:else}
          <Icon name={iconFor(info.name)} size={64} />
        {/if}
      </button>
      <h1>{info.name}</h1>
      <p class="dim">{formatBytes(info.size)} {when(info.mtime)}</p>
      {#if info.expiresAt}<p class="dim small">{t('share.until', { date: when(info.expiresAt) })}</p>{/if}
      <div class="actions">
        <button onclick={() => (viewer = { items: [single], index: 0 })}><Icon name="file" size={18} /> {t('share.view')}</button>
        {#if info.allowDownload}<a class="button accent" href={urls.download('')}><Icon name="download" size={18} /> {t('files.download')}</a>{/if}
      </div>
    </div>
  {:else if info}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div class="folder" ondragover={dragover} ondragleave={(e) => !e.currentTarget.contains(e.relatedTarget) && (dragging = false)} ondrop={canUpload ? drop : null}>
      <div class="bar card">
        <Icon name={info.set ? 'image' : 'folder'} size={18} />
        <button class="crumb" disabled={dir === ''} onclick={() => openDir('')}>{shareLabel(info, t)}</button>
        {#each crumbs(dir) as c (c.path)}
          <Icon name="chevron-right" size={14} />
          <button class="crumb" disabled={c.path === dir} onclick={() => openDir(c.path)}>{c.name}</button>
        {/each}
        <span class="bar-actions">
        {#if canUpload}
          <button class="button accent" onclick={() => picker.click()}><Icon name="upload" size={18} /> {t('files.upload')}</button>
          <input type="file" multiple hidden bind:this={picker} onchange={(e) => { addFiles([...e.currentTarget.files]); e.currentTarget.value = '' }} />
        {/if}
        {#if info.allowDownload}<a class="button" href={urls.zip(dir)}><Icon name="archive" size={18} /> <span class="lbl">{t('files.downloadZip')}</span></a>{/if}
        </span>
      </div>
      {#if ups.length}
        <div class="ups card" aria-live="polite">
          <div class="ups-head">
            <strong>{t(upActive ? 'files.uploading' : 'files.uploaded', { done: upDone, n: ups.length })}</strong>
            {#if upFailed}<span class="error">{t('files.uploadFailed', { n: upFailed })}</span>{/if}
            <span class="spacer"></span>
            {#if upActive}<button onclick={() => abort?.abort()}>{t('files.cancel')}</button>
            {:else}<button class="icon" title={t('files.close')} aria-label={t('files.close')} onclick={() => (ups = [])}><Icon name="close" size={16} /></button>{/if}
          </div>
          {#each ups.filter((u) => u.state === 'running' || u.state === 'error') as u (u.id)}
            <div class="up">
              <span class="up-name">{u.name}</span>
              {#if u.state === 'error'}<span class="error">{u.error}</span>
              {:else}<progress max="1" value={u.progress}></progress>{/if}
            </div>
          {/each}
        </div>
      {/if}
      <div class="pane card" class:dragging>
        {#if items.length === 0}
          <p class="dim centered">{t(canUpload ? 'share.uploadEmpty' : 'files.empty')}</p>
        {:else}
          <ItemGrid {items} {selected} onclick={click} ondblclick={open} oncontext={(e) => e.preventDefault()} onlongpress={open} thumbFor={(it, size) => urls.thumb(it.path, size, it.name)} />
        {/if}
      </div>
      {#if canUpload}<p class="dim small foot">{t('share.uploadRoom', { size: limitLabel(info.uploadLeft) })}</p>{/if}
      {#if info.expiresAt}<p class="dim small foot">{t('share.until', { date: when(info.expiresAt) })}</p>{/if}
    </div>
  {/if}
</div>

{#if viewer}
  <Viewer items={viewer.items} index={viewer.index} urls={viewerUrls} onclose={() => (viewer = null)} onindex={(i) => (viewer = { ...viewer, index: i })} />
{/if}

<style>
  .page {
    min-height: 100dvh;
    max-width: 1200px;
    margin: 0 auto;
    padding: 0 16px 32px;
  }

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    height: 64px;
  }

  .brand {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 1.2rem;
    font-weight: 650;
  }

  .brand img {
    width: auto;
    height: 30px;
    max-width: 160px;
    object-fit: contain;
  }

  .who {
    font-size: 0.9rem;
  }

  .centered {
    text-align: center;
    padding: 40px 0;
  }

  .box {
    max-width: 440px;
    margin: 40px auto;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    text-align: center;
    padding: 28px 24px;
  }

  .box :global(svg) {
    color: var(--accent);
  }

  .box h1 {
    margin: 8px 0 0;
    font-size: 1.25rem;
    word-break: break-word;
  }

  .box input {
    margin: 8px 0;
  }

  .box button.accent {
    width: 100%;
  }

  .file .preview {
    display: grid;
    place-items: center;
    width: 100%;
    max-height: 340px;
    padding: 0;
    border: none;
    border-radius: var(--radius);
    background: var(--surface-2);
    overflow: hidden;
    cursor: zoom-in;
  }

  .file .preview img {
    max-width: 100%;
    max-height: 340px;
    object-fit: contain;
  }

  .actions {
    display: flex;
    gap: 8px;
    margin-top: 10px;
  }

  .actions button,
  .button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 9px 14px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
  }

  .button.accent {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }

  /* Auf dem Akzentknopf hat das Symbol die Farbe der Schrift; die Akzentfarbe aus .box wäre auf
     dem Akzentgrund unsichtbar. */
  .box .button.accent :global(svg) {
    color: currentColor;
  }

  .folder {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
    padding: 8px 12px;
  }

  .bar-actions {
    display: flex;
    gap: 6px;
    margin-left: auto;
  }

  .crumb {
    border: none;
    background: none;
    padding: 4px 6px;
    color: var(--text);
    font-weight: 600;
  }

  .crumb:disabled {
    opacity: 1;
  }

  .spacer {
    flex: 1;
  }

  .pane {
    padding: 6px 18px 18px;
  }

  .pane.dragging {
    outline: 2px dashed var(--accent);
    outline-offset: -4px;
  }

  .foot {
    margin: 0;
  }

  .ups {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 14px;
  }

  .ups-head,
  .up {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 12px;
  }

  .ups .error {
    margin: 0;
    font-size: 0.88rem;
  }

  .up-name {
    flex: 1 1 160px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .up progress {
    flex: 1 1 160px;
    height: 8px;
    accent-color: var(--accent);
  }

  .small {
    font-size: 0.82rem;
  }

  @media (max-width: 720px) {
    .lbl {
      display: none;
    }

    .bar .button {
      padding: 9px 11px;
    }

    .pane {
      padding: 4px 10px 14px;
    }
  }
</style>
