<script>
  // Beobachtung anlegen oder bearbeiten. Art Release (GitHub) oder Seite. Bei Releases zeigt die
  // Vorschau den neuesten Release mit seinen Dateien und markiert live, welche zu den Mustern
  // passen; bei Seiten zeigt sie den Text des gewählten Bereichs und ob das Stichwort passt.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { formatBytes } from '../../lib/format.js'
  import { when } from '../../lib/backup.js'
  import {
    createWatch,
    updateWatch,
    previewRelease,
    previewPage,
    watchForm,
    watchBody,
    watchErrors,
    parseRepo,
    suggestName,
    matchesAny,
    patternRegExp,
    splitPatterns,
    intervalChoices,
    intervalText,
    keywordModes,
    maxPatterns,
    lastTarget,
    rememberTarget,
    patternFromName,
    previewLinks,
    splitLinks,
    validLink,
    linkReason,
    maxLinks,
  } from '../../lib/watch.js'

  // watch: null für neu. areas: Bereiche der Ablage für die Zielwahl. interval: Vorgabe.
  // copyFrom: neue Beobachtung mit den Einstellungen einer vorhandenen (Duplizieren).
  // addPattern: Muster, das beim Öffnen angehängt wird (aus dem Verlauf, wenn keine Datei passte);
  // showPreview oder addPattern: der Dialog zeigt gleich die Vorschau des neuesten Releases.
  let { watch = null, copyFrom = null, addPattern = '', showPreview = false, areas = [], interval = 60, onclose, onsaved } = $props()

  const editing = untrack(() => !!watch)
  let f = $state(untrack(() => {
    const form = watchForm(watch || copyFrom, interval)
    if (!watch && copyFrom) {
      form.name = t('watch.copyName', { name: copyFrom.name })
      return form
    }
    // Neue Beobachtung: Zielordner wie beim letzten Mal.
    const last = watch ? null : lastTarget(areas)
    if (last) {
      Object.assign(form.release, last)
      Object.assign(form.page, last)
    }
    return form
  }))
  let patternText = $state(untrack(() => [...f.release.assetPatterns, ...(addPattern ? [addPattern] : [])].join('\n')))
  let linkText = $state(untrack(() => ({ release: f.release.links.join('\n'), page: f.page.links.join('\n') })))
  let invalid = $state([])
  let error = $state('')
  let busy = $state(false)
  let picking = $state(false)

  let relPreview = $state(null)
  let pagePreview = $state(null)
  let linkPreview = $state(null)
  let previewing = $state(false)

  let lang = $derived(currentLanguage())
  let patterns = $derived(splitPatterns(patternText))
  let badPatterns = $derived(patterns.filter((p) => !patternRegExp(p)))
  let suggestion = $derived(suggestName(f.kind, f.kind === 'release' ? f.release.repo : f.page.url))
  let part = $derived(f[f.kind]) // die Angaben der gewählten Art
  let links = $derived(splitLinks(linkText[f.kind]))
  let badLinks = $derived(links.filter((l) => !validLink(l, f.kind)))
  let loads = $derived(links.length > 0 || (f.kind === 'release' && f.release.download))
  let targetArea = $derived(areas.find((a) => a.id === Number(part.area)))
  let ownArea = $derived(areas.find((a) => a.own) ?? areas[0])
  let matching = $derived(relPreview ? relPreview.assets.filter((a) => matchesAny(patterns, a.name)).length : 0)

  const bad = (k) => invalid.includes(k)

  function setKind(kind) {
    f.kind = kind
    linkPreview = null
    invalid = []
    error = ''
  }

  // Eingefügte GitHub-Adressen gleich in owner/name umwandeln.
  function normalizeRepo() {
    const repo = parseRepo(f.release.repo)
    if (repo) f.release.repo = repo
  }

  async function showReleasePreview() {
    normalizeRepo()
    const repo = parseRepo(f.release.repo)
    if (!repo) {
      invalid = ['repo']
      return
    }
    previewing = true
    error = ''
    try {
      relPreview = await previewRelease(repo, f.release.prerelease)
    } catch (err) {
      relPreview = null
      error = errorText(err)
    } finally {
      previewing = false
    }
  }

  async function showPagePreview() {
    previewing = true
    error = ''
    try {
      const body = watchBody(f).page
      pagePreview = await previewPage(body)
    } catch (err) {
      pagePreview = null
      error = errorText(err)
    } finally {
      previewing = false
    }
  }

  // Zeigt die fertigen Adressen mit der heutigen Version und ob die Dateien da sind.
  async function showLinkPreview() {
    normalizeRepo()
    f[f.kind].links = links
    previewing = true
    error = ''
    try {
      linkPreview = await previewLinks(watchBody(f))
    } catch (err) {
      linkPreview = null
      error = errorText(err)
    } finally {
      previewing = false
    }
  }

  // Ein Klick auf eine Datei der Vorschau, die noch nicht passt, hängt eine Vorlage an.
  function usePattern(name) {
    const p = patternFromName(name, relPreview?.tag)
    patternText = [...splitPatterns(patternText), p].join('\n')
  }

  // Aus dem Verlauf geöffnet: gleich die Vorschau zeigen, damit man das Muster prüfen kann.
  if (untrack(() => (addPattern || showPreview) && f.kind === 'release' && f.release.repo)) showReleasePreview()

  function pickTarget(areaId, path) {
    f[f.kind].area = areaId
    f[f.kind].path = path
    picking = false
    invalid = invalid.filter((k) => k !== 'target')
  }

  function areaLabel(a) {
    if (!a) return ''
    return a.own ? t('files.myFiles') : a.name
  }

  async function save(e) {
    e?.preventDefault()
    normalizeRepo()
    f.release.assetPatterns = patterns
    f[f.kind].links = links
    invalid = watchErrors(f)
    if (invalid.length) {
      error = t('watch.formInvalid')
      return
    }
    busy = true
    error = ''
    try {
      const body = watchBody(f)
      const saved = editing ? await updateWatch(watch.id, body) : await createWatch(body)
      if (loads) rememberTarget(part.area, part.path)
      onsaved?.(saved)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

{#snippet linkFields()}
  <label for="w-links">{t('watch.links')}</label>
  <textarea id="w-links" rows="3" wrap="off" spellcheck="false" class:bad={bad('links') || badLinks.length > 0} placeholder={f.kind === 'release' ? 'https://example.org/app-{version}-*.deb' : '*linux*.zip'} bind:value={linkText[f.kind]}></textarea>
  <p class="dim small hint">
    {t('watch.linksHint.' + f.kind)}
    {#if badLinks.length}<span class="err">{t('watch.linkBroken', { p: badLinks.join(', ') })}</span>{/if}
    {#if links.length > maxLinks}<span class="err">{t('watch.linksTooMany', { n: maxLinks })}</span>{/if}
  </p>
  {#if links.length}
    <div class="row end">
      <button type="button" onclick={showLinkPreview} disabled={previewing || badLinks.length > 0}><Icon name="search" size={16} /> {t('watch.linksCheck')}</button>
    </div>
    {#if linkPreview}
      <div class="preview">
        {#if linkPreview.version}<p class="dim small">{t('watch.linkVersion', { v: linkPreview.version })}</p>{/if}
        <ul class="assets">
          {#each linkPreview.links as l, i (i)}
            <li class="linkrow">
              <span class="mark" class:okmark={!l.error} class:badmark={!!l.error}><Icon name={l.error ? 'close' : 'check'} size={14} /></span>
              {#if l.url}
                <a class="lurl" href={l.url} target="_blank" rel="noopener noreferrer">{l.url}</a>
              {:else}
                <span class="lurl">{l.link}</span>
              {/if}
              <span class="dim small">{l.error ? '' : l.size ? formatBytes(l.size) : ''}</span>
              {#if l.error}<span class="err small full">{linkReason(l.error, t)}</span>{/if}
            </li>
          {/each}
        </ul>
      </div>
    {/if}
  {/if}
  {#if loads}
    <div class="target" class:bad={bad('target')}>
      <Icon name="folder" size={18} />
      <span class="tpath">
        {#if targetArea}{areaLabel(targetArea)}{part.path ? ' / ' + part.path : ''}{:else}<span class="dim">{t('watch.noTarget')}</span>{/if}
      </span>
      <button type="button" onclick={() => (picking = true)} disabled={!areas.length}>{t('watch.chooseTarget')}</button>
    </div>
    <label class="check"><input type="checkbox" bind:checked={f[f.kind].subfolderPerVersion} /> {t('watch.subfolder')}</label>
  {/if}
{/snippet}

<Dialog title={editing ? t('watch.edit') : t('watch.new')} {onclose} large>
  <form id="watch-form" onsubmit={save}>
    {#if !editing}
      <div class="kinds" role="radiogroup" aria-label={t('watch.kind')}>
        <button type="button" role="radio" aria-checked={f.kind === 'release'} class:on={f.kind === 'release'} onclick={() => setKind('release')}>
          <Icon name="tag" size={20} />
          <span><strong>{t('watch.kind.release')}</strong><span class="dim small">{t('watch.kind.releaseHint')}</span></span>
        </button>
        <button type="button" role="radio" aria-checked={f.kind === 'page'} class:on={f.kind === 'page'} onclick={() => setKind('page')}>
          <Icon name="globe" size={20} />
          <span><strong>{t('watch.kind.page')}</strong><span class="dim small">{t('watch.kind.pageHint')}</span></span>
        </button>
      </div>
    {/if}

    {#if f.kind === 'release'}
      <label for="w-repo">{t('watch.repo')}</label>
      <div class="row">
        <input id="w-repo" class:bad={bad('repo')} autocomplete="off" placeholder="owner/name" bind:value={f.release.repo} onblur={normalizeRepo} onpaste={() => setTimeout(normalizeRepo, 0)} />
        <button type="button" onclick={showReleasePreview} disabled={previewing}><Icon name="search" size={16} /> {t('watch.preview')}</button>
      </div>
      <p class="dim small hint">{t('watch.repoHint')}</p>

      <label class="check"><input type="checkbox" bind:checked={f.release.prerelease} /> {t('watch.prerelease')}</label>

      <label for="w-patterns">{t('watch.patterns')}</label>
      <textarea id="w-patterns" rows="3" class:bad={bad('patterns') || badPatterns.length > 0} placeholder="*linux-amd64*.tar.gz" bind:value={patternText}></textarea>
      <p class="dim small hint">
        {t('watch.patternsHint', { n: maxPatterns })}
        {#if badPatterns.length}<span class="err">{t('watch.patternBroken', { p: badPatterns.join(', ') })}</span>{/if}
        {#if patterns.length > maxPatterns}<span class="err">{t('watch.patternsTooMany', { n: maxPatterns })}</span>{/if}
      </p>

      {#if relPreview}
        <div class="preview">
          <div class="preview-head">
            <strong>{relPreview.name || relPreview.tag}</strong>
            {#if relPreview.name && relPreview.name !== relPreview.tag}<span class="dim bk-mono">{relPreview.tag}</span>{/if}
            <span class="dim small">{when(relPreview.publishedAt, lang)}</span>
          </div>
          {#if relPreview.assets.length}
            <p class="dim small">{t('watch.matching', { n: matching, total: relPreview.assets.length })}</p>
            <ul class="assets">
              {#each relPreview.assets as a (a.name)}
                {@const hit = matchesAny(patterns, a.name)}
                <li class:hit>
                  <span class="mark">{#if hit}<Icon name="check" size={14} />{/if}</span>
                  {#if hit}
                    <span class="aname">{a.name}</span>
                  {:else}
                    <button type="button" class="link aname" title={t('watch.usePattern', { p: patternFromName(a.name, relPreview.tag) })} onclick={() => usePattern(a.name)}>{a.name}</button>
                  {/if}
                  <span class="dim small">{formatBytes(a.size)}</span>
                </li>
              {/each}
            </ul>
          {:else}
            <p class="dim small">{t('watch.noAssets')}</p>
          {/if}
        </div>
      {/if}

      <label class="check"><input type="checkbox" bind:checked={f.release.download} /> {t('watch.download')}</label>
      {@render linkFields()}
      {#if !editing && loads}
        <label class="check"><input type="checkbox" bind:checked={f.fetchLatest} /> {t('watch.fetchLatest')}</label>
      {/if}
    {:else}
      <label for="w-url">{t('watch.url')}</label>
      <input id="w-url" type="url" inputmode="url" class:bad={bad('url')} autocomplete="off" placeholder="https://" bind:value={f.page.url} />

      <label for="w-selector">{t('watch.selector')}</label>
      <input id="w-selector" autocomplete="off" placeholder="#version, main .price" bind:value={f.page.selector} />
      <p class="dim small hint">{t('watch.selectorHint')}</p>

      <label for="w-keyword">{t('watch.keyword')}</label>
      <div class="row">
        <input id="w-keyword" autocomplete="off" bind:value={f.page.keyword} placeholder={t('watch.keywordPlaceholder')} />
        <select bind:value={f.page.keywordMode} disabled={!f.page.keyword.trim()} aria-label={t('watch.keywordMode')}>
          {#each keywordModes as m (m)}<option value={m}>{t('watch.keywordMode.' + m)}</option>{/each}
        </select>
      </div>
      <p class="dim small hint">{t('watch.keywordHint')}</p>

      <div class="row end">
        <button type="button" onclick={showPagePreview} disabled={previewing || !f.page.url.trim()}><Icon name="search" size={16} /> {t('watch.preview')}</button>
      </div>
      {#if pagePreview}
        <div class="preview">
          <div class="preview-head">
            <span class="dim small">{t('watch.previewSize', { size: formatBytes(pagePreview.size) })}</span>
            {#if f.page.keyword.trim()}
              <span class="badge" class:yes={pagePreview.matches}>{pagePreview.matches ? t('watch.keywordFound') : t('watch.keywordMissing')}</span>
            {/if}
          </div>
          {#if pagePreview.text}
            <pre>{pagePreview.text}</pre>
          {:else}
            <p class="dim small">{t('watch.previewEmpty')}</p>
          {/if}
        </div>
      {/if}
    {/if}

    {#if f.kind === 'page'}{@render linkFields()}{/if}

    <div class="grid2">
      <div>
        <label for="w-name">{t('watch.name')}</label>
        <input id="w-name" autocomplete="off" bind:value={f.name} placeholder={suggestion} />
      </div>
      <div>
        <label for="w-interval">{t('watch.interval')}</label>
        <select id="w-interval" class:bad={bad('interval')} bind:value={f.intervalMinutes}>
          {#each intervalChoices(f.intervalMinutes) as m (m)}<option value={m}>{intervalText(m, t)}</option>{/each}
        </select>
      </div>
    </div>

    <label class="check"><input type="checkbox" bind:checked={f.enabled} /> {t('watch.enabled')}</label>
  </form>
  {#if error}<p class="error">{error}</p>{/if}

  {#snippet actions()}
    <button type="button" onclick={onclose}>{t('watch.cancel')}</button>
    <button class="accent" type="submit" form="watch-form" disabled={busy}>{t('watch.save')}</button>
  {/snippet}
</Dialog>

{#if picking && (targetArea || ownArea)}
  <MoveDialog
    {areas}
    startArea={(targetArea || ownArea).id}
    startPath={targetArea ? part.path : ''}
    copy={false}
    count={1}
    title={t('watch.chooseTarget')}
    confirmLabel={t('watch.targetHere')}
    onclose={() => (picking = false)}
    onconfirm={pickTarget}
  />
{/if}

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  label {
    margin: 12px 0 4px;
  }

  label.check {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
  }

  label.check input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  form > input,
  form > textarea {
    margin: 0;
  }

  .kinds {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 10px;
    margin-bottom: 4px;
  }

  .kinds button {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 12px;
    text-align: left;
    background: var(--surface);
  }

  .kinds button span {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .kinds button.on {
    border-color: var(--accent);
    background: var(--accent-soft);
    color: var(--accent);
  }

  .row {
    display: flex;
    gap: 8px;
    align-items: center;
  }

  .row.end {
    justify-content: flex-end;
    margin-top: 10px;
  }

  .row input {
    flex: 1;
    min-width: 0;
    margin: 0;
  }

  .row button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }

  .hint {
    margin: 4px 0 0;
  }

  .err {
    display: block;
    color: var(--danger);
  }

  .small {
    font-size: 0.8rem;
  }

  textarea {
    width: 100%;
    resize: vertical;
    font: inherit;
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.88rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text);
  }

  textarea:focus {
    outline: none;
    border-color: var(--accent);
  }

  .bad {
    border-color: var(--danger) !important;
  }

  .preview {
    margin-top: 10px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
  }

  .preview-head {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 8px;
  }

  .preview p {
    margin: 6px 0;
  }

  .assets {
    list-style: none;
    margin: 0;
    padding: 0;
    max-height: 220px;
    overflow-y: auto;
  }

  .assets li {
    display: grid;
    grid-template-columns: 18px minmax(0, 1fr) auto;
    align-items: center;
    gap: 6px;
    padding: 3px 0;
    font-size: 0.88rem;
  }

  .assets li.hit {
    color: var(--accent);
    font-weight: 600;
  }

  .mark {
    display: inline-flex;
  }

  .okmark {
    color: var(--ok);
  }

  .badmark {
    color: var(--danger);
  }

  .lurl {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .full {
    grid-column: 2 / -1;
  }

  .aname {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* Noch nicht passende Datei: Klick hängt eine Vorlage für ein Muster an. */
  .link {
    padding: 0;
    border: none;
    background: none;
    color: inherit;
    text-align: left;
    font: inherit;
    cursor: pointer;
  }

  .link:hover {
    color: var(--accent);
    text-decoration: underline;
  }

  .target {
    margin-top: 12px;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .tpath {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  pre {
    max-height: 260px;
    margin: 8px 0 0;
    overflow: auto;
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.82rem;
  }

  .badge {
    padding: 0 8px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--danger) 20%, transparent);
    color: var(--danger);
    font-size: 0.78rem;
    font-weight: 600;
  }

  .badge.yes {
    background: color-mix(in srgb, var(--ok) 20%, transparent);
    color: var(--ok);
  }

  .grid2 {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 12px;
    margin-top: 4px;
  }

  .grid2 input,
  .grid2 select {
    width: 100%;
    margin: 0;
  }

  .bk-mono {
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 0.85rem;
  }

  @media (max-width: 600px) {
    .kinds,
    .grid2 {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
