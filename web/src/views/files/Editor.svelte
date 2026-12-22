<script>
  // Markdown-Editor über der ganzen Seite: links schreiben, rechts die Vorschau, auf dem Handy
  // umschaltbar. Speichern mit STRG+S oder dem Knopf; hat inzwischen jemand anderes gespeichert,
  // fragt der Editor nach, statt fremde Änderungen zu überschreiben. Bilder und Dateien per
  // Einfügen oder Hineinziehen landen im Ordner "assets" neben der Seite. Bilder aus der Ablage
  // werden verlinkt, wenn sie im Ordner der Seite oder darunter liegen, sonst nach "assets" kopiert.
  import { onMount, onDestroy, tick } from 'svelte'
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import { registerLeaveGuard } from '../../lib/leaveguard.js'
  import Icon from '../Icon.svelte'
  import WidthMenu from '../WidthMenu.svelte'
  import { reading, readingPx } from '../../lib/reading.svelte.js'
  import Dialog from './Dialog.svelte'
  import MoveDialog from './MoveDialog.svelte'
  import Menu from '../Menu.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText, askChoice } from '../../lib/ask.svelte.js'
  import { renderMarkdown, isRelativeUrl, enhanceMarkdown } from '../../lib/markdown.js'
  import { fileUrl, joinPath, parentPath, baseName, fileKind, needsPreview } from '../../lib/files.js'
  import { getText, putText, backlinks, resolveRelative, relativeLink, parseFileUrl, isMarkdown, imagePlacement, imageAlt } from '../../lib/wiki.js'
  import { get, ApiError } from '../../lib/api.js'
  import { toLF, eolOf, withEol } from '../../lib/eol.js'
  import { uploadFile } from '../../lib/upload.js'

  // inline: in eine Seite eingebettet (Wiki-Ansicht) statt über der ganzen Seite.
  // suggestLinks(query): Vorschläge für Links auf andere Seiten beim Tippen von "[" und "](".
  // onversions: Seite Versionen öffnen (der Editor schließt dafür; offene Änderungen fragt er vorher).
  let { area, path, canWrite = true, onclose, onsaved, onopenpath, onversions = null, inline = false, suggestLinks = null, resolveImage = null } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => (inline ? undefined : backLayerOnMount(() => close())))
  // Jeder andere Weg weg von der Seite (Baum, Suche, Navigation, Zurück) fragt ebenso nach. Ein
  // eingebetteter Editor schließt dabei immer, damit er nicht für eine andere Seite stehen bleibt.
  onMount(() =>
    registerLeaveGuard({
      unsaved: () => dirty,
      ask: mayDiscard,
      leave: () => {
        if (!inline && !dirty) return
        dirty = false
        onclose()
      },
    }),
  )

  let host = $state()
  let view = null
  let cm = null
  let content = $state('')
  let etag = $state('')
  let eol = '\n' // Zeilenende der Datei; der Editor rechnet mit LF
  let dirty = $state(false)
  let saving = $state(false)
  let loaded = $state(false)
  let error = $state('')
  let conflict = $state(null)
  let mode = $state(typeof innerWidth !== 'undefined' && innerWidth < 900 ? 'edit' : 'split')
  let links = $state([])
  let html = $state('')
  let previewTimer
  let imageInput = $state()
  let picking = $state(false)
  let areas = $state([])
  let previewEl = $state()

  // Kopierknöpfe an Codeblöcken der Vorschau, nach jedem neuen Stand.
  $effect(() => {
    html
    tick().then(() => enhanceMarkdown(previewEl, { copy: t('md.copy'), copied: t('md.copied') }))
  })

  let name = $derived(baseName(path))

  // resolveImage: eigene Auflösung von Bildzielen (die Wiki-Ansicht löst damit auch absolute Ziele
  // aus LeafWiki wie "/assets/<id>/bild.png" auf); Links bleiben wie bisher.
  function resolve(url, kind) {
    if (resolveImage && kind === 'img') return resolveImage(url)
    if (!isRelativeUrl(url)) return url
    const p = resolveRelative(path, url)
    return p === null ? '#' : fileUrl(area, p) + (url.includes('#') ? '#' + url.split('#')[1] : '')
  }

  function updatePreview() {
    clearTimeout(previewTimer)
    previewTimer = setTimeout(() => (html = renderMarkdown(content, resolve)), 120)
  }

  onMount(async () => {
    try {
      const res = await getText(area, path)
      content = toLF(res.content)
      eol = eolOf(res.content)
      etag = res.etag
      html = renderMarkdown(content, resolve)
      loaded = true
      cm = await import('../../lib/cm.js')
      view = cm.createEditor(host, content, {
        onChange: (text) => {
          content = text
          dirty = true
          updatePreview()
        },
        onSave: save,
        onFiles: attach,
        placeholderText: t('editor.placeholder'),
        suggestLinks,
      })
      if (!canWrite) mode = 'preview'
      view.focus()
    } catch (err) {
      error = errorText(err)
    }
    backlinks(area, path)
      .then((l) => (links = l))
      .catch(() => {})
  })

  onDestroy(() => {
    clearTimeout(previewTimer)
    view?.destroy()
  })

  let running = null
  function save() {
    if (!canWrite || saving || !loaded) return running
    running = saveNow()
    return running
  }

  // mayDiscard wartet ein laufendes Speichern ab und fragt, wenn danach noch etwas offen ist.
  async function mayDiscard() {
    await running
    return !dirty || askConfirm(t('editor.discard'), { danger: true })
  }

  async function saveNow() {
    saving = true
    error = ''
    const text = content
    try {
      const res = await putText(area, path, withEol(text, eol), etag)
      etag = res.etag
      if (content === text) dirty = false
      onsaved?.()
    } catch (err) {
      if (err.code === 'conflict') conflict = { etag: err.etag }
      else error = errorText(err)
    } finally {
      saving = false
    }
  }

  async function overwrite() {
    etag = conflict.etag
    conflict = null
    await save()
  }

  async function reload() {
    conflict = null
    try {
      const res = await getText(area, path)
      etag = res.etag
      eol = eolOf(res.content)
      content = toLF(res.content)
      cm.setContent(view, content)
      dirty = false
      html = renderMarkdown(content, resolve)
    } catch (err) {
      error = errorText(err)
    }
  }

  // Versionen: offene Änderungen erst speichern oder verwerfen, dann die Seite Versionen.
  async function openVersions() {
    if (dirty) {
      const i = await askChoice(t('versions.unsavedTitle'), t('versions.unsavedText'), canWrite ? [t('versions.saveFirst'), t('versions.discard')] : [t('versions.discard')])
      if (i < 0) return
      if (canWrite && i === 0) {
        await save()
        if (dirty || conflict) return
      }
      dirty = false
    }
    onversions?.()
  }

  async function close() {
    if (!(await mayDiscard())) return
    dirty = false
    onclose()
  }

  // Bilder und Dateien in den Ordner "assets" neben der Seite laden und verlinken.
  async function attach(files) {
    const dir = joinPath(parentPath(path), 'assets')
    for (const file of files) {
      let fname = file.name
      if (!fname || fname === 'image.png') fname = `bild-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.png`
      try {
        const res = await uploadFile({ area, dir, name: fname, file })
        const rel = relativeLink(path, res.path)
        const label = baseName(res.path)
        cm.insertText(view, fileKind(label) === 'image' && !needsPreview(label) ? `![${label}](${rel})\n` : `[${label}](${rel})`)
      } catch (err) {
        error = errorText(err)
      }
    }
  }

  // Bilder, die die Vorschau selbst zeigt (keine RAW- oder HEIC-Dateien).
  const isPickableImage = (n) => fileKind(n) === 'image' && !needsPreview(n)

  async function openPicker() {
    error = ''
    if (!areas.length) {
      try {
        areas = await get('/m/files/areas')
      } catch (err) {
        error = errorText(err)
        return
      }
    }
    picking = true
  }

  // Bild aus der Ablage: im Ordner der Seite oder darunter nur verlinken, sonst eine Kopie über
  // den gewöhnlichen Weg zum Hochladen nach "assets" legen (Leserecht auf die Quelle prüft das
  // Lesen, Schreibrecht im Ziel das Hochladen; belegte Namen bekommen "Name (2)").
  async function pickedImage(srcArea, srcPath, srcName) {
    picking = false
    if (!isPickableImage(srcName)) {
      error = t('editor.notAnImage')
      return
    }
    const plan = imagePlacement(area, path, srcArea, srcPath)
    let link = plan.link
    try {
      if (plan.mode === 'copy') {
        const res = await fetch(fileUrl(srcArea, srcPath), { credentials: 'same-origin' })
        if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => null))?.error)
        const blob = await res.blob()
        const up = await uploadFile({ area, dir: plan.dir, name: srcName, file: blob })
        link = relativeLink(path, up.path)
      }
      cm.insertText(view, `![${imageAlt(srcName)}](${link})\n`)
      view?.focus()
    } catch (err) {
      error = errorText(err)
    }
  }

  function pickImage(e) {
    const files = [...(e.currentTarget.files || [])]
    e.currentTarget.value = ''
    if (files.length) attach(files)
  }

  async function openPage(toArea, toPath) {
    if (!(await mayDiscard())) return
    dirty = false
    onopenpath?.(toArea, toPath)
  }

  // Klicks auf Links zu anderen Seiten bleiben im Editor bzw. Betrachter statt die Rohdatei zu
  // öffnen. Externe Links gehen in einem neuen Tab auf.
  async function previewClick(e) {
    const a = e.target.closest?.('a[href]')
    if (!a) return
    const href = a.getAttribute('href')
    const target = parseFileUrl(href, location.href)
    if (target && isMarkdown(target.path)) {
      e.preventDefault()
      openPage(target.area, target.path)
    } else if (/^https?:/i.test(href)) {
      a.setAttribute('target', '_blank')
      a.setAttribute('rel', 'noopener noreferrer')
    }
  }

  const tools = [
    { icon: 'heading', title: 'editor.heading', run: () => cm.prefixLines(view, '## ') },
    { icon: 'bold', title: 'editor.bold', run: () => cm.wrapSelection(view, '**') },
    { icon: 'italic', title: 'editor.italic', run: () => cm.wrapSelection(view, '*') },
    { icon: 'strike', title: 'editor.strike', run: () => cm.wrapSelection(view, '~~') },
    { sep: true },
    { icon: 'list', title: 'editor.list', run: () => cm.prefixLines(view, '- ') },
    { icon: 'checklist', title: 'editor.tasks', run: () => cm.prefixLines(view, '- [ ] ') },
    { icon: 'quote', title: 'editor.quote', run: () => cm.prefixLines(view, '> ') },
    { icon: 'code', title: 'editor.code', run: () => cm.wrapSelection(view, '`') },
    { icon: 'link', title: 'editor.link', run: () => cm.insertLink(view) },
    { image: true },
  ]

  let imageItems = $derived([
    { icon: 'upload', label: t('editor.imageDevice'), action: () => imageInput?.click() },
    { icon: 'folder', label: t('editor.imageFiles'), action: openPicker },
  ])
</script>

<input type="file" multiple hidden bind:this={imageInput} onchange={pickImage} />

<div class="editor" class:inline role={inline ? "region" : "dialog"} aria-modal={inline ? undefined : "true"} aria-label={name}>
  <header>
    <div class="title">
      <strong>{name}</strong>
      <span class="state dim">
        {#if saving}{t('editor.saving')}{:else if dirty}{t('editor.unsaved')}{:else if loaded}{t('editor.saved')}{/if}
      </span>
    </div>
    {#if mode !== 'edit'}<WidthMenu />{/if}
    <div class="modes seg">
      {#if canWrite}<button class:on={mode === 'edit'} onclick={() => (mode = 'edit')}>{t('editor.write')}</button>{/if}
      {#if canWrite}<button class:on={mode === 'split'} class="wide-only" onclick={() => (mode = 'split')}>{t('editor.split')}</button>{/if}
      <button class:on={mode === 'preview'} onclick={() => (mode = 'preview')}>{t('editor.preview')}</button>
    </div>
    {#if onversions}<button class="icon-btn" onclick={openVersions} title={t('editor.history')}><Icon name="history" /></button>{/if}
    {#if canWrite}
      <button class="accent save" onclick={save} disabled={!dirty || saving}><Icon name="check" size={18} /><span>{t('editor.save')}</span></button>
    {/if}
    <!-- Schließen immer ganz rechts, wie im Betrachter und in den übrigen Editoren. -->
    <button class="icon-btn" onclick={close} title={t('files.close')} aria-label={t('files.close')}><Icon name="close" /></button>
  </header>

  {#if canWrite && mode !== 'preview'}
    <div class="toolbar">
      {#each tools as tool, i (i)}
        {#if tool.sep}<span class="sep"></span>{:else if tool.image}
          <Menu items={imageItems} header={t('editor.image')} label={t('editor.image')}>
            {#snippet trigger()}<span class="img-trigger" title={t('editor.image')}><Icon name="image" size={18} /></span>{/snippet}
          </Menu>
        {:else}
          <button title={t(tool.title)} onclick={() => cm && tool.run()}><Icon name={tool.icon} size={18} /></button>
        {/if}
      {/each}
    </div>
  {/if}

  {#if error}<p class="error bar">{error}</p>{/if}

  <div class="body mode-{mode}">
    <div class="pane source" bind:this={host}></div>
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div class="pane preview" style:--md-width={readingPx(reading.width) + 'px'} role="presentation" onclick={previewClick}>
      <article class="markdown md-content" bind:this={previewEl}>{@html html}</article>
      {#if links.length}
        <footer class="backlinks">
          <h4>{t('editor.backlinks')}</h4>
          {#each links as l (l.path)}
            <button class="link" onclick={() => openPage(area, l.path)}>
              <Icon name="file-text" size={16} />{l.name}
            </button>
          {/each}
        </footer>
      {/if}
    </div>
  </div>
</div>

{#if conflict}
  <Dialog title={t('editor.conflictTitle')} onclose={() => (conflict = null)}>
    <p>{t('editor.conflictText')}</p>
    {#snippet actions()}
      <button onclick={reload}>{t('editor.conflictReload')}</button>
      <button class="accent" onclick={overwrite}>{t('editor.conflictOverwrite')}</button>
    {/snippet}
  </Dialog>
{/if}

{#if picking}
  <MoveDialog
    {areas}
    startArea={area}
    startPath={parentPath(path)}
    title={t('editor.imagePickTitle')}
    pick={isPickableImage}
    onpick={pickedImage}
    onclose={() => (picking = false)}
  />
{/if}


<style>
  /* Vollbild über Player und unterer Leiste wie der Betrachter (siehe Viewer.svelte). */
  .editor {
    position: fixed;
    inset: 0;
    z-index: 75;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }

  /* Eingebettet (Wiki-Ansicht): füllt den Platz der Seite, ohne die Leisten zu verdecken. */
  .editor.inline {
    position: relative;
    inset: auto;
    z-index: auto;
    height: 100%;
    min-height: 0;
    background: transparent;
  }

  .editor.inline header {
    padding-top: 10px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    padding-top: calc(10px + env(safe-area-inset-top));
    border-bottom: 1px solid var(--border);
  }

  .title {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .title strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .state {
    font-size: 0.8rem;
  }

  .icon-btn {
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
  }

  .icon-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .seg {
    display: flex;
    border: 1px solid var(--border);
    border-radius: 8px;
    overflow: hidden;
  }

  .seg button {
    border: none;
    border-radius: 0;
    padding: 6px 12px;
    background: none;
    font-size: 0.88rem;
  }

  .seg button + button {
    border-left: 1px solid var(--border);
  }

  .seg button.on {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .save {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .toolbar {
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    overflow-x: auto;
  }

  .toolbar button {
    display: inline-flex;
    padding: 7px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .toolbar button:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  /* Der Knopf des Bildmenüs gehört zu Menu.svelte und bekommt hier dasselbe Aussehen. */
  .toolbar :global(.menu-root > button.trigger) {
    display: inline-flex;
    padding: 7px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .toolbar :global(.menu-root > button.trigger:hover) {
    background: var(--surface-2);
    color: var(--text);
  }

  .img-trigger {
    display: inline-flex;
  }

  .sep {
    width: 1px;
    height: 20px;
    margin: 0 6px;
    background: var(--border);
  }

  .bar {
    margin: 0;
    padding: 6px 14px;
  }

  .body {
    flex: 1;
    min-height: 0;
    display: grid;
  }

  .body.mode-split {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }

  .body.mode-edit .preview,
  .body.mode-preview .source {
    display: none;
  }

  .pane {
    min-height: 0;
    overflow: auto;
  }

  .source {
    background: var(--surface);
  }

  .mode-split .source {
    border-right: 1px solid var(--border);
  }

  .preview {
    padding: 20px 28px 60px;
  }

  .markdown {
    max-width: var(--md-width, 860px);
    margin: 0 auto;
  }

  .backlinks {
    max-width: var(--md-width, 860px);
    margin: 40px auto 0;
    padding-top: 12px;
    border-top: 1px solid var(--border);
  }

  .backlinks h4 {
    margin: 0 0 8px;
    font-size: 0.9rem;
    color: var(--text-dim);
  }

  .link {
    display: flex;
    align-items: center;
    gap: 8px;
    border: none;
    background: none;
    padding: 4px 0;
    color: var(--accent);
  }

  @media (max-width: 900px) {
    .wide-only {
      display: none;
    }

    .body.mode-split {
      grid-template-columns: minmax(0, 1fr);
    }

    .body.mode-split .preview {
      display: none;
    }

    .save span {
      display: none;
    }

    .preview {
      padding: 16px 16px 60px;
    }
  }
</style>
