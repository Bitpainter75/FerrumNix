<script>
  // Teilen eines Eintrags per Link für Leute ohne Konto: Gültigkeit, Kennwort, Herunterladen
  // erlaubt oder nicht. Darunter die schon bestehenden Links für denselben Eintrag. Mit docId
  // teilt der Dialog ein Dokument der Sicht Dokumente (Recht Bearbeiten am Dokument genügt). Bei
  // einem Ordner (isDir) lässt sich zusätzlich das Hochladen erlauben.
  import { instance } from '../../lib/instance.svelte.js'
  import { onMount } from 'svelte'
  import Dialog from './Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { listShares, createShare, deleteShare, shareLink, copyText, allowedExpiry, expiresAtFor, isExpired, uploadLimits, defaultUploadLimit, limitLabel } from '../../lib/shares.js'

  // items: Auswahl von Dateien ({area, path}) unter einem Link (Fotos, 2026-12-11); dann gibt es
  // keine bestehenden Links zum Zeigen, nur die in diesem Dialog angelegten.
  let { area = 0, path = '', docId = 0, items = null, isDir = false, name, onclose } = $props()

  let shares = $state([])
  // Vorgabe sieben Tage, sofern die höchste Gültigkeit das zulässt.
  let days = $state(allowedExpiry(instance.shareMaxDays).includes(7) ? 7 : allowedExpiry(instance.shareMaxDays)[0])
  let password = $state('')
  let allowDownload = $state(true)
  let allowUpload = $state(false)
  let uploadLimit = $state(defaultUploadLimit)
  let error = $state('')
  let busy = $state(false)
  let copied = $state(0)

  async function load(added = null) {
    if (items) {
      if (added) shares = [added, ...shares]
      return
    }
    try {
      shares = await listShares(docId ? { doc: docId } : { area, path })
    } catch (err) {
      error = errorText(err)
    }
  }
  onMount(load)

  async function create(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      const target = items ? { items } : docId ? { docId } : { area, path }
      const s = await createShare({ ...target, expiresAt: expiresAtFor(Number(days)), password, allowDownload, ...(isDir && allowUpload ? { allowUpload, uploadLimit } : {}) })
      password = ''
      await load(s)
      await copy(s)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function copy(s) {
    const link = shareLink(s.token)
    // Auf dem Handy gleich das Teilen-Menü des Systems anbieten.
    if (navigator.share && matchMedia('(pointer: coarse)').matches) {
      try {
        await navigator.share({ title: name, url: link })
        return
      } catch {
        // abgebrochen: dann eben kopieren
      }
    }
    if (await copyText(link)) {
      copied = s.id
      setTimeout(() => (copied = 0), 2000)
    }
  }

  async function remove(s) {
    if (!(await askConfirm(t('share.deleteConfirm'), { danger: true }))) return
    try {
      await deleteShare(s.id)
      if (items) shares = shares.filter((x) => x.id !== s.id)
      else await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
</script>

<Dialog title={t('share.title', { name })} {onclose}>
  {#if error}<p class="error">{error}</p>{/if}

  <form onsubmit={create}>
    <label>{t('share.validFor')}
      <select bind:value={days}>
        {#each allowedExpiry(instance.shareMaxDays) as d (d)}<option value={d}>{d === 0 ? t('share.forever') : t('share.days', { n: d })}</option>{/each}
      </select>
    </label>
    <label>{t('share.password')}
      <input type="password" bind:value={password} autocomplete="new-password" placeholder={t('share.passwordHint')} />
    </label>
    <label class="check"><input type="checkbox" bind:checked={allowDownload} />{t('share.allowDownload')}</label>
    {#if isDir}
      <label class="check"><input type="checkbox" bind:checked={allowUpload} />{t('share.allowUpload')}</label>
      {#if allowUpload}
        <p class="dim small hint">{t('share.allowUploadHint')}</p>
        <label>{t('share.uploadLimit')}
          <select bind:value={uploadLimit}>
            {#each uploadLimits as n (n)}<option value={n}>{limitLabel(n)}</option>{/each}
          </select>
        </label>
      {/if}
    {/if}
    <button class="accent" disabled={busy}><Icon name="link" size={18} /> {t('share.create')}</button>
  </form>

  {#if shares.length}
    <h3>{t('share.existing')}</h3>
    {#each shares as s (s.id)}
      <div class="row" class:expired={isExpired(s)}>
        <div class="info">
          <code>{shareLink(s.token)}</code>
          <span class="dim small">
            {isExpired(s) ? t('share.expired') : s.expiresAt ? t('share.until', { date: when(s.expiresAt) }) : t('share.forever')}
            {#if s.hasPassword}<span> {t('share.withPassword')}</span>{/if}
            {#if !s.allowDownload}<span> {t('share.viewOnly')}</span>{/if}
            {#if s.allowUpload}<span> {t('share.withUpload')} ({t('share.uploadUsed', { used: formatBytes(s.uploadedBytes), limit: limitLabel(s.uploadLimit) })})</span>{/if}
            <span> {t('share.views', { n: s.views })}</span>
          </span>
        </div>
        <button title={t('share.copy')} onclick={() => copy(s)}><Icon name={copied === s.id ? 'check' : 'copy'} size={18} /></button>
        <button title={t('share.delete')} onclick={() => remove(s)}><Icon name="trash" size={18} /></button>
      </div>
    {/each}
  {/if}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  form select {
    width: 100%;
    margin-top: 4px;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
  }

  .check input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .hint {
    margin: 0 0 8px 24px;
  }

  form button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }

  h3 {
    margin: 18px 0 6px;
    font-size: 0.95rem;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .row.expired {
    opacity: 0.6;
  }

  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  code {
    font-size: 0.82rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .small {
    font-size: 0.8rem;
  }

  .row button {
    padding: 6px 8px;
  }
</style>
