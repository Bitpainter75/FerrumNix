<script>
  // Seite "Veröffentlichen" der Wiki-Ansicht (/wiki/<n>?tab=publish): ein Wiki veröffentlichen
  // oder seine Veröffentlichung bearbeiten: Name in der Adresse, Titel
  // (Vorgabe ist der Anzeigename des Wikis), Untertitel, Aussehen und Sichtbarkeit. Die öffentliche
  // Seite zeigt das Wiki im selben Leselayout wie die Wiki-Ansicht. Nach dem Speichern zeigt die
  // Seite den Link zum Kopieren und Öffnen. Eigenes CSS prüft der Server (nichts von außen laden,
  // nichts ausführen); abgewiesenes CSS nennt den Grund unter dem Feld.
  import { publicOrigin } from '../../lib/instance.svelte.js'
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import { get } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { copyText } from '../../lib/shares.js'
  import { fileKind, needsPreview } from '../../lib/files.js'
  import { listSites, checkSlug, createSite, updateSite, deleteSite, suggestSlug, validSlug, siteDefaults } from '../../lib/sites.js'

  // wiki: das Wiki aus der Wiki-Ansicht ({ areaId, path, alias, site }); site ist die
  // Zusammenfassung der Veröffentlichung, die volle Fassung kommt aus der Liste der eigenen Seiten.
  // onclose: zurück zur Seite des Wikis (nach Beenden der Veröffentlichung und mit Zurück).
  let { wiki, onclose, onchange } = $props()

  let existing = $state(null)
  let loaded = $state(false)
  let created = $state(null)
  let error = $state('')
  let busy = $state(false)
  let copied = $state(false)

  let slug = $state('')
  let title = $state('')
  let subtitle = $state('')
  let accent = $state(siteDefaults.accent)
  let theme = $state(siteDefaults.theme)
  let logo = $state('')
  let visibility = $state(siteDefaults.visibility)
  let password = $state('')
  let css = $state('')
  let cssOpen = $state(false)
  let cssError = $state('')

  let slugState = $state('') // '' | 'checking' | 'ok' | 'taken' | 'invalid'
  let slugTimer
  let logos = $state([])

  let areaId = $derived(existing?.areaId ?? wiki.areaId)
  let folderPath = $derived(existing?.path ?? wiki.path)
  let wikiName = $derived(wiki.alias || folderPath.split('/').pop() || '')

  function fill(s) {
    slug = s.slug
    title = s.title
    subtitle = s.subtitle || ''
    accent = s.accent || siteDefaults.accent
    theme = s.theme || siteDefaults.theme
    logo = s.logo || ''
    visibility = s.visibility
    password = ''
    css = s.customCss || ''
    if (css) cssOpen = true
    slugState = 'ok'
  }

  onMount(async () => {
    try {
      const all = await listSites()
      existing = all.find((s) => (wiki.site ? s.id === wiki.site.id : s.areaId === wiki.areaId && s.path === wiki.path)) ?? null
      if (existing) fill(existing)
      else {
        title = wikiName
        slug = suggestSlug(wikiName)
        checkNow()
      }
      // Bilder direkt im Ordner als mögliches Logo.
      const res = await get(`/m/files/list?${new URLSearchParams({ area: String(areaId), path: folderPath })}`)
      logos = res.entries.filter((e) => !e.isDir && fileKind(e.name) === 'image' && !needsPreview(e.name)).map((e) => e.name)
    } catch (err) {
      error = errorText(err)
    } finally {
      loaded = true
    }
  })

  function onSlugInput() {
    slug = slug.toLowerCase()
    clearTimeout(slugTimer)
    slugTimer = setTimeout(checkNow, 300)
  }

  async function checkNow() {
    if (existing && slug === existing.slug) {
      slugState = 'ok'
      return
    }
    if (!validSlug(slug)) {
      slugState = 'invalid'
      return
    }
    slugState = 'checking'
    const current = slug
    try {
      const res = await checkSlug(current)
      if (current !== slug) return
      slugState = !res.valid ? 'invalid' : res.available ? 'ok' : 'taken'
    } catch {
      slugState = ''
    }
  }

  let passwordNeeded = $derived(visibility === 'password' && !(existing?.hasPassword && existing?.visibility === 'password'))
  let canSave = $derived(
    loaded && !busy && slugState === 'ok' && title.trim() !== '' && (!passwordNeeded || password.length >= 4) && (visibility !== 'password' || password === '' || password.length >= 4),
  )

  // preview: Fenster, das nach dem Speichern die Seite zeigt. Es wird beim Klick geöffnet, weil
  // Browser ein Fenster nach einer Wartezeit als Werbefenster sperren.
  async function save(e, preview = null) {
    e?.preventDefault()
    if (!canSave) {
      preview?.close()
      return
    }
    busy = true
    error = ''
    cssError = ''
    const body = {
      slug,
      title: title.trim(),
      subtitle: subtitle.trim(),
      accent,
      theme,
      logo,
      visibility,
      password: visibility === 'password' ? password : '',
      customCss: css,
    }
    try {
      if (existing) {
        existing = await updateSite(existing.id, body)
        fill(existing)
        created = existing
      } else {
        created = await createSite({ area: areaId, path: folderPath, ...body })
        existing = created
      }
      onchange?.()
      if (preview) preview.location.href = created.url || `/p/${created.slug}`
    } catch (err) {
      preview?.close()
      if (err.code === 'invalid_css') {
        cssOpen = true
        cssError = t('sites.cssInvalid', { reason: cssReasonText(err.data?.reason) })
      } else {
        error = err.code === 'slug_taken' ? t('sites.slugTaken') : err.code === 'already_published' ? t('sites.alreadyPublished') : errorText(err)
      }
    } finally {
      busy = false
    }
  }

  const cssReasons = ['too_large', 'invalid_text', 'angle_bracket', 'import', 'font_face', 'url', 'image_set', 'expression', 'script', 'behavior', 'binding']
  function cssReasonText(reason) {
    return cssReasons.includes(reason) ? t('sites.cssReason.' + reason) : reason || ''
  }

  function saveAndPreview() {
    if (!canSave) return
    const w = window.open('about:blank', '_blank')
    save(null, w)
  }

  async function end() {
    if (!(await askConfirm(t('sites.endConfirm', { title: existing.title }), { danger: true }))) return
    try {
      await deleteSite(existing.id)
      onchange?.()
      onclose()
    } catch (err) {
      error = errorText(err)
    }
  }

  function link(s) {
    return publicOrigin() + (s.url || `/p/${s.slug}`)
  }

  async function copy(s) {
    if (await copyText(link(s))) {
      copied = true
      setTimeout(() => (copied = false), 2000)
    }
  }
</script>

<!-- Titel und Zurück zur Seite in der Leiste (am Rechner in der Kopfleiste). -->
<PageBar icon="globe" title={existing ? t('wiki.editPublication') : t('sites.publishTitle', { name: wikiName })} onback={onclose} backLabel={t('wiki.backToWiki')} />

<div class="page">
  {#if error}<p class="error">{error}</p>{/if}

  {#if created}
    <div class="done card">
      <p><Icon name="check" size={18} /> {existing && created === existing ? t('sites.saved') : t('sites.published')}</p>
      <code>{link(created)}</code>
      <div class="row">
        <button onclick={() => copy(created)}><Icon name={copied ? 'check' : 'copy'} size={16} /> {t('share.copy')}</button>
        <a class="button" href={created.url || `/p/${created.slug}`} target="_blank" rel="noopener"><Icon name="link" size={16} /> {t('sites.open')}</a>
      </div>
    </div>
  {/if}

  <form id="site-form" onsubmit={save}>
    <label>{t('sites.slug')}
      <span class="slug">
        <span class="dim prefix">/p/</span>
        <input bind:value={slug} oninput={onSlugInput} maxlength="64" required autocomplete="off" spellcheck="false" />
      </span>
      <span class="hint small" class:bad={slugState === 'taken' || slugState === 'invalid'}>
        {#if slugState === 'checking'}{t('sites.slugChecking')}{:else if slugState === 'ok'}{t('sites.slugOk')}{:else if slugState === 'taken'}{t('sites.slugTaken')}{:else if slugState === 'invalid'}{t('sites.slugInvalid')}{/if}
      </span>
    </label>

    <label>{t('sites.title')}<input bind:value={title} maxlength="120" required /></label>
    <label>{t('sites.subtitle')}<input bind:value={subtitle} maxlength="200" /></label>

    <div class="cols">
      <label>{t('sites.accent')}<input type="color" class="color" bind:value={accent} /></label>
      <label>{t('sites.theme')}
        <select bind:value={theme}>
          <option value="auto">{t('sites.themeAuto')}</option>
          <option value="light">{t('theme.light')}</option>
          <option value="dark">{t('theme.dark')}</option>
        </select>
      </label>
      <label>{t('sites.logo')}
        <select bind:value={logo}>
          <option value="">{t('sites.noLogo')}</option>
          {#each logos as l (l)}<option value={l}>{l}</option>{/each}
        </select>
      </label>
    </div>

    <fieldset>
      <legend>{t('sites.visibility')}</legend>
      <label class="radio"><input type="radio" bind:group={visibility} value="public" /><span><strong>{t('sites.public')}</strong> <span class="dim small">{t('sites.publicHint')}</span></span></label>
      <label class="radio"><input type="radio" bind:group={visibility} value="password" /><span><strong>{t('sites.password')}</strong> <span class="dim small">{t('sites.passwordHint')}</span></span></label>
      <label class="radio"><input type="radio" bind:group={visibility} value="accounts" /><span><strong>{t('sites.accounts')}</strong> <span class="dim small">{t('sites.accountsHint')}</span></span></label>
      {#if visibility === 'password'}
        <label class="pw">{t('share.password')}
          <input type="password" bind:value={password} autocomplete="new-password" minlength="4"
            placeholder={existing?.hasPassword && existing?.visibility === 'password' ? t('sites.passwordKeep') : t('sites.passwordMin')} />
        </label>
      {/if}
    </fieldset>

    <details class="css" bind:open={cssOpen}>
      <summary>{t('sites.css')}{#if css.trim()}<span class="dim small active">({t('sites.cssActive')})</span>{/if}</summary>
      <p class="dim small">{t('sites.cssHelp')}</p>
      <p class="dim small classes"><code>html.site</code> <code>.site-header</code> <code>.site-brand</code> <code>.site-search</code> <code>.site-body</code> <code>.site-nav</code> <code>.site-content</code> <code>.site-crumbs</code> <code>.site-article</code> <code>.md-content</code> <code>.site-pager</code> <code>.site-toc</code></p>
      <textarea class="code" bind:value={css} oninput={() => (cssError = '')} rows="10" spellcheck="false" autocomplete="off"
        placeholder={'html.site .site-header {\n  background: #1d3557;\n}'} aria-invalid={cssError ? 'true' : undefined}></textarea>
      {#if cssError}<p class="error small">{cssError}</p>{/if}
      <div class="row">
        <button type="button" onclick={saveAndPreview} disabled={!canSave}><Icon name="link" size={16} /> {t('sites.cssPreview')}</button>
      </div>
    </details>
  </form>

  <div class="page-actions">
    <button class="accent" form="site-form" disabled={!canSave}>{existing ? t('sites.save') : t('sites.publish')}</button>
    <span class="spacer"></span>
    {#if existing}<button class="danger-text" onclick={end}><Icon name="trash" size={16} /> {t('sites.end')}</button>{/if}
  </div>
</div>

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  fieldset {
    border: none;
    padding: 0;
    margin: 0 0 12px;
  }

  legend {
    color: var(--text-dim);
    font-size: 0.9rem;
    margin-bottom: 6px;
  }

  .slug {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-top: 4px;
  }

  .slug input {
    margin-top: 0;
  }

  .prefix {
    font-family: ui-monospace, Menlo, monospace;
  }

  .hint {
    display: block;
    min-height: 1.2em;
    margin-top: 4px;
    color: var(--ok);
  }

  .hint.bad {
    color: var(--danger);
  }

  .small {
    font-size: 0.8rem;
  }

  .cols {
    display: grid;
    grid-template-columns: 110px minmax(0, 1fr) minmax(0, 1fr);
    gap: 10px;
  }

  .cols select {
    width: 100%;
    margin-top: 4px;
  }

  .color {
    height: 40px;
    padding: 4px;
  }

  .radio {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin-bottom: 8px;
    color: var(--text);
  }

  .radio input {
    width: auto;
    margin: 3px 0 0;
    accent-color: var(--accent);
  }

  .pw {
    margin-top: 4px;
  }

  .done {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 14px;
    border-color: var(--accent);
  }

  .done p {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    font-weight: 600;
  }

  .done code {
    word-break: break-all;
  }

  .row {
    display: flex;
    gap: 8px;
  }

  .row button,
  .button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 7px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
  }

  .spacer {
    flex: 1;
  }

  .css {
    margin: 0 0 12px;
  }

  .css summary {
    cursor: pointer;
    color: var(--text);
    margin-bottom: 6px;
  }

  .css p {
    margin: 4px 0;
  }

  .css summary .active {
    margin-left: 6px;
  }

  .classes {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .css textarea {
    width: 100%;
    font-family: var(--font-mono, ui-monospace, Menlo, monospace);
    font-size: 0.85rem;
    margin: 6px 0;
    resize: vertical;
  }

  @media (max-width: 900px) {
    .css textarea {
      font-size: 16px;
    }
  }

  .danger-text {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--danger);
  }

  @media (max-width: 720px) {
    .cols {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
