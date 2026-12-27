<script>
  // Meine Freigaben: alle eigenen Links mit Aufrufen und Ablauf. Hier lassen sie sich kopieren,
  // ändern und zurückziehen.
  import { instance } from '../../lib/instance.svelte.js'
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { listShares, updateShare, deleteShare, shareLink, copyText, allowedExpiry, expiresAtFor, isExpired, shareLabel, canShareLinks, takesUploads, uploadLimitChoices, limitLabel } from '../../lib/shares.js'
  import { listnav } from '../../lib/listnav.js'
  import ContextMenu from './ContextMenu.svelte'
  import { longpress } from './press.js'

  // onopendoc(id) zeigt ein geteiltes Dokument der Sicht Dokumente (ohne Ordnerrecht kommt man
  // nicht über den Ordner hin).
  let { onopen, onopendoc = null } = $props()

  let shares = $state(null)
  let error = $state('')
  let copied = $state(0)

  async function load() {
    try {
      shares = await listShares()
      error = ''
    } catch (err) {
      error = errorText(err)
      shares = []
    }
  }
  onMount(load)

  async function update(s, body) {
    try {
      await updateShare(s.id, { expiresAt: s.expiresAt, allowDownload: s.allowDownload, ...body })
      await load()
      return true
    } catch (err) {
      error = errorText(err)
      return false
    }
  }

  // Lehnt der Server ab (etwa ohne das Recht, Rechte zu vergeben), springt der Haken zurück.
  async function toggleUpload(s, box) {
    if (!(await update(s, { allowUpload: box.checked }))) box.checked = s.allowUpload
  }

  async function remove(s) {
    if (!(await askConfirm(t('share.deleteConfirm'), { danger: true }))) return
    try {
      await deleteShare(s.id)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function copy(s) {
    if (await copyText(shareLink(s.token))) {
      copied = s.id
      setTimeout(() => (copied = 0), 2000)
    }
  }

  async function setPassword(s) {
    const pw = await askText(t('share.newPassword'), '', { password: true })
    if (pw === null) return
    update(s, pw ? { password: pw } : { clearPassword: true })
  }

  // Eine Auswahl zeigt nur der Link selbst, und der antwortet nicht, solange Links abgeschaltet sind.
  const canOpen = (s) => s.kind !== 'set' || canShareLinks()

  // Öffnet den Ort einer Freigabe (Dokument in der Sicht Dokumente, sonst der Ordner).
  function openShare(s) {
    if (s.docId && onopendoc) onopendoc(s.docId)
    // Eine Auswahl hat keinen Ort in der Ablage: der Link selbst zeigt sie.
    else if (s.kind === 'set') window.open(shareLink(s.token), '_blank', 'noopener')
    else if (s.isDir) onopen(s.areaId, s.path)
    else showInFolder(s.areaId, s.path)
  }

  // Kontextmenü (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der Zeile; die Wahl
  // der Laufzeit bleibt in der Zeile.
  let ctx = $state(null)
  function shareMenu(e, s) {
    if (e) e.preventDefault()
    const items = [
      ...(canOpen(s) ? [{ icon: 'eye', label: t('files.open'), action: () => openShare(s) }] : []),
      ...(canShareLinks()
        ? [
            { icon: 'copy', label: t('share.copy'), action: () => copy(s) },
            { icon: 'lock', label: t('share.password'), action: () => setPassword(s) },
            { divider: true },
          ]
        : []),
      { icon: 'trash', label: t('share.delete'), danger: true, action: () => remove(s) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : shareLabel(s, t), items }
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
</script>

{#if error}<p class="error">{error}</p>{/if}
{#if shares && shares.length === 0}
  <div class="empty dim">
    <Icon name="share" size={44} />
    <p>{canShareLinks() ? t('share.none') : t('error.shares_disabled')}</p>
  </div>
{:else if shares && !canShareLinks()}
  <!-- Abgeschaltet: nur noch ansehen und zurückziehen; ändern weist der Server ab. -->
  <p class="dim">{t('error.shares_disabled')} {t('share.offHint')}</p>
{/if}
<!-- Pfeiltasten (lib/listnav.js): nur Fokus, Enter öffnet den Ort. -->
<div use:listnav={{ activate: false }}>
{#each shares || [] as s (s.id)}
  <div class="share" class:expired={isExpired(s)} role="group" oncontextmenu={(e) => shareMenu(e, s)} use:longpress={() => shareMenu(null, s)}>
    <button class="what" data-nav disabled={!canOpen(s)} onclick={() => openShare(s)}>
      <Icon name={s.kind === 'set' ? 'image' : s.docId ? 'file-text' : s.isDir ? 'folder' : 'file'} />
      <span class="text">
        <strong>{shareLabel(s, t)}</strong>
        {#if s.docId}<span class="dim small">{t('share.document')}</span>{/if}
        {#if s.kind !== 'set'}<span class="dim small">{s.areaName} / {s.path}</span>{/if}
      </span>
    </button>
    <div class="meta dim small">
      <span>{isExpired(s) ? t('share.expired') : s.expiresAt ? t('share.until', { date: when(s.expiresAt) }) : t('share.forever')}</span>
      <span>{t('share.views', { n: s.views })}</span>
      {#if s.lastViewedAt}<span>{t('share.lastViewed', { date: when(s.lastViewedAt) })}</span>{/if}
      {#if s.allowUpload || s.uploadedFiles}<span>{t('share.uploadUsed', { used: formatBytes(s.uploadedBytes), limit: limitLabel(s.uploadLimit) })}</span>{/if}
    </div>
    <div class="controls">
      {#if canShareLinks()}
      <select title={t('share.validFor')} onchange={(e) => update(s, { expiresAt: expiresAtFor(Number(e.currentTarget.value)) })}>
        <option value="" selected disabled>{t('share.extend')}</option>
        {#each allowedExpiry(instance.shareMaxDays) as d (d)}<option value={d}>{d === 0 ? t('share.forever') : t('share.days', { n: d })}</option>{/each}
      </select>
      <label class="check"><input type="checkbox" checked={s.allowDownload} onchange={(e) => update(s, { allowDownload: e.currentTarget.checked })} />{t('share.allowDownload')}</label>
      {#if takesUploads(s)}
        <label class="check" title={t('share.allowUploadHint')}><input type="checkbox" checked={s.allowUpload} onchange={(e) => toggleUpload(s, e.currentTarget)} />{t('share.allowUpload')}</label>
        {#if s.allowUpload}
          <select title={t('share.uploadLimit')} aria-label={t('share.uploadLimit')} value={s.uploadLimit} onchange={(e) => update(s, { uploadLimit: Number(e.currentTarget.value) })}>
            {#each uploadLimitChoices(s.uploadLimit) as n (n)}<option value={n}>{limitLabel(n)}</option>{/each}
          </select>
        {/if}
      {/if}
      <button title={t('share.password')} class:on={s.hasPassword} onclick={() => setPassword(s)}><Icon name="lock" size={18} /></button>
      <button title={t('share.copy')} onclick={() => copy(s)}><Icon name={copied === s.id ? 'check' : 'copy'} size={18} /></button>
      {/if}
      <button title={t('share.delete')} onclick={() => remove(s)}><Icon name="trash" size={18} /></button>
    </div>
  </div>
{/each}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 80px 16px;
    text-align: center;
  }

  .share {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-areas: 'what controls' 'meta controls';
    gap: 4px 12px;
    align-items: center;
    padding: 12px 4px;
    border-bottom: 1px solid var(--border);
  }

  .share.expired .what {
    opacity: 0.55;
  }

  .what {
    grid-area: what;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    border: none;
    background: none;
    padding: 0;
    text-align: left;
    color: var(--text);
  }

  .what :global(svg) {
    flex: none;
    color: var(--accent);
  }

  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .text span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .meta {
    grid-area: meta;
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    padding-left: 36px;
  }

  .small {
    font-size: 0.8rem;
  }

  .controls {
    grid-area: controls;
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .controls select {
    padding: 6px 28px 6px 8px;
    font-size: 0.88rem;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--text);
    font-size: 0.88rem;
    white-space: nowrap;
  }

  .check input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .controls button {
    padding: 6px 8px;
  }

  .controls button.on {
    color: var(--accent);
    border-color: var(--accent);
  }

  @media (max-width: 900px) {
    .share {
      grid-template-columns: minmax(0, 1fr);
      grid-template-areas: 'what' 'meta' 'controls';
    }

    .controls {
      justify-content: flex-start;
      padding-left: 36px;
    }
  }
</style>
