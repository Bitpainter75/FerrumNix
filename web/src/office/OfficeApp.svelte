<script>
  // Rahmen des Office-Editors (/office/edit?area&path): Anmeldung, Sprache und Thema wie die
  // App, Leiste mit Namen, Zustand, Speichern (auch STRG+S), Versionen, Herunterladen und
  // Schließen, Hinweise (nur lesen, altes Format), Konflikt (neu laden oder trotzdem speichern),
  // Rückfrage beim Verlassen mit ungespeicherten Änderungen. Der Editor selbst ist der
  // Euro-Office-Editor in einem abgeschotteten Rahmen (EoEngine.svelte), bei Diagrammen draw.io
  // (DrawioEngine.svelte), erst bei Bedarf geladen.
  import { onMount } from 'svelte'
  import { get, ApiError } from '../lib/api.js'
  import { t, errorText, setLanguage, currentLanguage } from '../lib/i18n.js'
  import { applyAppearance, appearanceOf } from '../lib/theme.js'
  import { instance, loadInstance } from '../lib/instance.svelte.js'
  import { askConfirm, askChoice } from '../lib/ask.svelte.js'
  import { fileUrl, routeFor, parentPath } from '../lib/files.js'
  import { formatDateTime, formatBytes } from '../lib/format.js'
  import { listVersions, restoreVersion } from '../lib/wiki.js'
  import { createSaveState } from '../lib/savestate.js'
  import { officeMsg, embeddedOffice } from '../lib/officemsg.js'
  import { parseOfficeQuery, officeInfo, officePath, editState, saveOffice, copyName, officeIcon, officeSaveAs, isDiagramKind } from '../lib/office.js'
  import Icon from '../views/Icon.svelte'
  import AskHost from '../views/AskHost.svelte'
  import Dialog from '../views/files/Dialog.svelte'

  // Handy: der Office-Editor zeigt dort nur an (schlanke Ansicht); Diagramme gehen auch dort.
  const phone = matchMedia('(max-width: 900px), (pointer: coarse)').matches

  // forOffice: alte Formate (saveAs) werden als neue Datei daneben gespeichert: bearbeiten darf,
  // wer dort anlegen darf; überschreiben (nur CSV) nur mit Schreibrecht auf die Datei
  // (writeOriginal).
  function forOffice(i) {
    const o = { ...i, writeOriginal: i.canWrite }
    if (i.saveAs) o.canWrite = i.canCopy
    return o
  }

  const place = parseOfficeQuery(location.search)
  // Als Ebene in der App (Rahmen): Schließen und Speichern meldet die Seite der App.
  const embedded = embeddedOffice()
  const tell = (type) => embedded && window.parent.postMessage({ type }, location.origin)

  let phase = $state('loading') // loading, login, error, ready
  let fatal = $state('')
  let info = $state(null)
  let Engine = $state(null)
  let engine = $state()
  let engineKey = $state(0)
  let engineReady = $state(false)
  let etag = ''
  let dirty = $state(false)
  const changes = createSaveState()
  let saving = $state(false)
  let message = $state('')
  // loadError: der Editor konnte die Datei nicht laden (etwa eine Datei, die die Umwandlung
  // nicht versteht); dann bleibt nur Herunterladen.
  let loadError = $state('')
  let copyMode = $state(false)
  let leaving = false
  let versions = $state(null)
  let me = $state(null)

  let mode = $derived(info ? editState(info) : 'unavailable')
  let editable = $derived((mode === 'edit' || copyMode) && (!phone || isDiagramKind(info?.kind)))
  let lang = $derived(currentLanguage())

  async function start() {
    if (!place) {
      phase = 'error'
      fatal = t('office.badAddress')
      return
    }
    await loadInstance().catch(() => {})
    try {
      me = await get('/me')
      await setLanguage(me.language || instance.defaultLanguage)
      applyAppearance(appearanceOf(me, instance.defaultTheme, instance.defaultAccent))
      if (me.totpRequired) {
        phase = 'login'
        return
      }
    } catch (e) {
      phase = e instanceof ApiError && e.status === 401 ? 'login' : 'error'
      fatal = phase === 'error' ? errorText(e) : ''
      return
    }
    await openFile(place.area, place.path)
  }

  async function openFile(area, path) {
    try {
      info = await officeInfo(area, path)
      info = forOffice(info)
      document.title = `${info.name} - ${instance.name || 'FerrumNix'}`
      if (info.available) Engine = isDiagramKind(info.kind) ? (await import('./DrawioEngine.svelte')).default : (await import('./EoEngine.svelte')).default
      phase = 'ready'
    } catch (e) {
      phase = 'error'
      fatal = errorText(e)
    }
  }

  function onready(res) {
    etag = res.etag
    engineReady = true
  }

  function onerror(err) {
    loadError = errorText(err)
  }

  function ondirty() {
    if (!editable) return
    changes.change()
    dirty = true
  }

  // Neu laden: der Editor entsteht neu aus dem Stand auf dem Server.
  async function reload() {
    loadError = ''
    changes.reset()
    dirty = false
    engineReady = false
    message = ''
    info = forOffice(await officeInfo(info.area, info.path))
    engineKey++
  }

  // running: das laufende Speichern; Schließen wartet darauf, statt es abzubrechen.
  let running = null
  function save() {
    if (saving) return running
    running = saveNow()
    return running
  }

  // mayClose: nach einem laufenden Speichern ist nichts mehr offen, sonst Rückfrage.
  async function mayClose() {
    await running
    return !dirty || askConfirm(t('office.discard'), { danger: true })
  }

  async function saveNow() {
    if (!editable || saving || !engineReady || !engine) return
    // Altes Format: nie zurückschreiben, sondern als neue Datei im modernen Format daneben (bei CSV
    // wahlweise als CSV überschreiben, nur das erste Blatt). Danach ist die neue Datei geöffnet.
    let saveAs = ''
    let asCsv = false
    if (info.saveAs && !copyMode) {
      saveAs = officeSaveAs(info.name, info.saveAs)
      if (info.kind === 'csv' && info.writeOriginal) {
        const choice = await askChoice(t('office.saveAsTitle'), t('office.saveAsHint', { name: saveAs }), [t('office.saveAsNew', { name: saveAs }), t('office.csvOverwrite')])
        if (choice == null || choice < 0) return
        if (choice === 1) {
          if (!(await askConfirm(t('office.csvOverwriteConfirm'), { danger: true, okLabel: t('office.csvOverwrite') }))) return
          asCsv = true
          saveAs = ''
        }
      } else if (!(await askConfirm(t('office.saveAsHint', { name: saveAs }), { title: t('office.saveAsTitle'), okLabel: t('office.save') }))) return
    }
    saving = true
    message = ''
    try {
      const target = asCsv ? 'csv' : saveAs ? info.saveAs.slice(1) : info.name.split('.').pop().toLowerCase()
      let mark = null
      const { body, format } = await engine.content(target, () => (mark = changes.mark()))
      mark ??= changes.mark()
      if (saveAs) {
        const res = await saveOffice(info.area, info.path, { body, format, mode: 'copy', name: saveAs })
        history.replaceState(null, '', officePath(info.area, res.path))
        info = forOffice(await officeInfo(info.area, res.path))
        document.title = `${info.name} - ${instance.name || 'FerrumNix'}`
        etag = res.etag
      } else if (copyMode) {
        const res = await saveOffice(info.area, info.path, { body, format, mode: 'copy', name: copyName(info.name, t('office.copySuffix')) })
        // Ab jetzt ist die Kopie die geöffnete Datei.
        copyMode = false
        history.replaceState(null, '', officePath(info.area, res.path))
        info = forOffice(await officeInfo(info.area, res.path))
        document.title = `${info.name} - ${instance.name || 'FerrumNix'}`
        etag = res.etag
      } else {
        const res = await saveOffice(info.area, info.path, { body, format, etag })
        etag = res.etag
      }
      // Was seit dem herausgegebenen Stand dazukam, ist noch nicht gespeichert.
      changes.saved(mark)
      dirty = changes.dirty
      tell('fnx-office-saved')
      message = t('office.saved')
      setTimeout(() => {
        if (message === t('office.saved')) message = ''
      }, 2500)
    } catch (err) {
      if (err.code === 'conflict') await conflict(err.etag)
      else message = errorText(err)
    } finally {
      saving = false
    }
  }

  // Jemand anderes hat inzwischen gespeichert: neu laden (eigene Änderungen verwerfen) oder
  // trotzdem speichern (fremde Änderungen überschreiben, sie bleiben als Version).
  async function conflict(current) {
    const choice = await askChoice(t('office.conflictTitle'), t('office.conflict'), [t('office.reload'), t('office.saveAnyway')])
    if (choice === 0) await reload()
    else if (choice === 1) {
      etag = current
      saving = false
      await save()
    }
  }

  function editCopy() {
    copyMode = true
    engine?.setEditable(true)
  }

  function folderUrl() {
    return routeFor(info?.area ?? place.area, parentPath(info?.path ?? place.path))
  }

  async function back() {
    if (!(await mayClose())) return
    leaving = true
    if (embedded) tell('fnx-office-close')
    else location.href = folderUrl()
  }

  // Zurück-Taste in der App: schließen, bei ungespeicherten Änderungen nach Rückfrage; sonst
  // bleibt der Editor offen und die App legt ihren Verlaufseintrag neu an.
  async function onmessage(e) {
    if (!embedded || e.source !== window.parent || officeMsg(e, location.origin) !== 'fnx-office-request-close') return
    if (!(await mayClose())) {
      tell('fnx-office-stay')
      return
    }
    leaving = true
    tell('fnx-office-close')
  }

  async function showVersions() {
    try {
      versions = await listVersions(info.area, info.path)
    } catch (err) {
      message = errorText(err)
    }
  }

  async function restore(v) {
    if (!(await mayClose())) return
    if (!(await askConfirm(t('office.restoreConfirm', { date: formatDateTime(new Date(v.createdAt * 1000).toISOString()) })))) return
    try {
      await restoreVersion(v.id, etag)
      versions = null
      await reload()
    } catch (err) {
      if (err.code === 'conflict') {
        versions = null
        await conflict(err.etag)
      } else message = errorText(err)
    }
  }

  // Ändert sich die Höhe über dem Editor (Hinweis weg), soll er die neue Fläche nutzen.
  $effect(() => {
    copyMode
    mode
    requestAnimationFrame(() => window.dispatchEvent(new Event('resize')))
  })

  function onkeydown(e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 's') {
      e.preventDefault()
      e.stopPropagation()
      save()
    }
  }

  function onbeforeunload(e) {
    if (dirty && !leaving) {
      e.preventDefault()
      e.returnValue = ''
    }
  }

  onMount(() => {
    // Im Erfassen, damit der Editor STRG+S nicht vorher bekommt.
    window.addEventListener('keydown', onkeydown, true)
    start()
    return () => window.removeEventListener('keydown', onkeydown, true)
  })
</script>

<svelte:window {onbeforeunload} {onmessage} />

{#if phase === 'loading'}
  <div class="center"><p class="dim">{t('app.loading')}</p></div>
{:else if phase === 'login'}
  <div class="center">
    <div class="card">
      <p>{t('office.login')}</p>
      <a class="btn accent" href="/" target={embedded ? '_top' : undefined}>{t('office.toLogin')}</a>
    </div>
  </div>
{:else if phase === 'error'}
  <div class="center">
    <div class="card">
      <p class="error">{fatal}</p>
      <a class="btn" href={place ? routeFor(place.area, parentPath(place.path)) : '/'}>{t('office.back')}</a>
    </div>
  </div>
{:else}
  <div class="office">
    <header class="bar">
      <div class="name">
        <Icon name={officeIcon[info.kind] || 'file'} />
        <strong title={info.path}>{info.name}</strong>
        {#if copyMode}<span class="chip accent">{t('office.copyChip')}</span>
        {:else if !editable}<span class="chip">{t('office.readOnly')}</span>
        {:else if dirty}<span class="chip accent">{t('office.unsaved')}</span>{/if}
      </div>
      {#if message}<span class="msg" role="status">{message}</span>{/if}
      <div class="tools">
        {#if editable}
          <button class="btn" class:accent={dirty || copyMode} onclick={save} disabled={saving || !engineReady} title={t('office.saveHint')}>
            <Icon name="save" /><span class="lbl">{saving ? t('office.saving') : copyMode ? t('office.saveCopy') : t('office.save')}</span>
          </button>
        {/if}
        <button class="btn icon" onclick={showVersions} title={t('office.versions')} aria-label={t('office.versions')}><Icon name="history" /></button>
        <a class="btn icon wide-only" href={fileUrl(info.area, info.path, true)} title={t('files.download')} aria-label={t('files.download')}><Icon name="download" /></a>
        <!-- Schließen ganz rechts wie im Betrachter: zurück zum Ordner. -->
        <button class="btn icon" onclick={back} title={t('files.close')} aria-label={t('files.close')}><Icon name="close" /></button>
      </div>
    </header>

    {#if mode === 'unavailable'}
      <div class="notice"><Icon name="info" /><div>{t('office.unavailable')}</div></div>
    {:else if mode === 'readonly' && !copyMode}
      <div class="notice">
        <Icon name="lock" />
        <div>
          <p>{t('office.noWrite')}</p>
          {#if info.canCopy && !loadError}<button class="btn" onclick={editCopy}><Icon name="copy" /><span>{t('office.editCopy')}</span></button>{/if}
        </div>
      </div>
    {:else if copyMode}
      <div class="notice"><Icon name="info" /><div>{t('office.copyHint', { name: copyName(info.name, t('office.copySuffix')) })}</div></div>
    {:else if info.saveAs && mode === 'edit'}
      <div class="notice soft-line"><Icon name="info" /><div>{t('office.saveAsHint', { name: officeSaveAs(info.name, info.saveAs) })}</div></div>
    {/if}

    {#if loadError}
      <div class="center grow">
        <div class="card">
          <p class="error">{loadError}</p>
          <a class="btn" href={fileUrl(info.area, info.path, true)}><Icon name="download" /><span>{t('files.download')}</span></a>
        </div>
      </div>
    {:else if Engine}
      {#key engineKey}
        <Engine bind:this={engine} {info} {editable} {lang} user={me} {phone} {onready} {onerror} {ondirty} onsave={save} />
      {/key}
    {:else}
      <div class="center grow"><a class="btn" href={fileUrl(info.area, info.path, true)}><Icon name="download" /><span>{t('files.download')}</span></a></div>
    {/if}
  </div>
{/if}

{#if versions}
  <Dialog title={t('office.versions')} onclose={() => (versions = null)}>
    {#if versions.length === 0}
      <p class="dim">{t('office.noVersions')}</p>
    {:else}
      <ul class="versions">
        {#each versions as v (v.id)}
          <li>
            <div>
              <strong>{formatDateTime(new Date(v.createdAt * 1000).toISOString())}</strong>
              <span class="dim">{v.author || ''} {formatBytes(v.size)}</span>
            </div>
            {#if info.canWrite}<button class="btn" onclick={() => restore(v)}><Icon name="restore" /><span>{t('office.restore')}</span></button>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  </Dialog>
{/if}

<AskHost />

<style>
  :global(html, body) {
    height: 100%;
    margin: 0;
    background: var(--bg);
    color: var(--text);
    overflow: hidden;
  }
  :global(#office) {
    height: 100dvh;
  }
  .office {
    height: 100%;
    display: flex;
    flex-direction: column;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: var(--bar-h);
    padding: 6px max(10px, env(safe-area-inset-right)) 6px max(10px, env(safe-area-inset-left));
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .name {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1;
  }
  .name strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chip {
    flex: none;
    font-size: 0.8rem;
    padding: 2px 8px;
    border-radius: 999px;
    background: var(--surface-2);
    color: var(--text-dim);
  }
  .chip.accent {
    background: var(--accent-soft);
    color: var(--accent);
  }
  .msg {
    color: var(--text-dim);
    font-size: 0.9rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 40vw;
  }
  .tools {
    display: flex;
    gap: 6px;
    flex: none;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    text-decoration: none;
  }
  a.btn {
    padding: 9px 16px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
  }
  a.btn.accent {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }
  a.btn:hover {
    border-color: var(--accent);
  }
  .btn.icon {
    padding: 9px 10px;
  }
  .notice {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    padding: 10px 14px;
    background: var(--surface-2);
    border-bottom: 1px solid var(--border);
    font-size: 0.92rem;
  }
  .notice p {
    margin: 0 0 6px;
  }
  .notice ul {
    margin: 0 0 8px;
    padding-left: 18px;
  }
  details.notice {
    display: block;
  }
  details.notice summary {
    display: flex;
    gap: 10px;
    align-items: center;
    cursor: pointer;
    color: var(--text-dim);
  }
  details.notice ul {
    margin: 8px 0 0 30px;
  }
  .center {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100%;
    padding: 16px;
  }
  .center.grow {
    flex: 1;
    height: auto;
  }
  .versions {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .versions li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }
  .versions li > div {
    flex: 1;
    display: flex;
    flex-direction: column;
  }
  @media (max-width: 520px) {
    .wide-only {
      display: none;
    }
    .chip {
      font-size: 0.72rem;
      padding: 2px 6px;
    }
  }
  @media (max-width: 700px) {
    .lbl {
      display: none;
    }
    .msg {
      max-width: 28vw;
    }
  }
</style>
