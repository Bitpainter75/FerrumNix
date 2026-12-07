<script>
  // Seite "Mit Browsern abgleichen" (/m/bookmarks/floccus): Floccus (Erweiterung für Firefox, Chrome, Edge und App
  // für Android und iOS) spricht mit FerrumNix über die Linkwarden-Schnittstelle unter
  // /linkwarden. Angemeldet wird mit einem App-Kennwort als Zugriffstoken; abgeglichen werden
  // alle Lesezeichen des Kontos. Vertrag in docs/lesezeichen-api.md.
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { publicOrigin } from '../../lib/instance.svelte.js'
  import { floccusSetup } from '../../lib/bookmarks.js'
  import { createAppPassword } from '../../lib/contacts.js'

  let { me } = $props()

  let setup = $derived(floccusSetup(publicOrigin()))
  let name = $state('Floccus')
  let fresh = $state(null)
  // Kennwort des Kontos zur Bestätigung; ein App-Kennwort überdauert die Sitzung.
  let password = $state('')
  let busy = $state(false)
  let error = $state('')
  let copied = $state('')

  async function create(e) {
    e.preventDefault()
    if (!name.trim() || !password) return
    busy = true
    error = ''
    try {
      fresh = await createAppPassword(name.trim(), password)
      password = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function copy(text, key) {
    try {
      await navigator.clipboard.writeText(text)
      copied = key
      setTimeout(() => (copied = ''), 1500)
    } catch {
      copied = ''
    }
  }
</script>

<div class="page">
  <p>{t('bookmarks.floccus.intro')}</p>
  {#if !setup.secure}<p class="warn card">{t('bookmarks.floccus.httpsOnly')}</p>{/if}

  <h3><Icon name="download" size={18} /> {t('bookmarks.floccus.step1')}</h3>
  <p>{t('bookmarks.floccus.install')}</p>
  <p class="dim small">
    <a href="https://floccus.org" target="_blank" rel="noopener noreferrer">floccus.org</a>
  </p>

  <h3><Icon name="key" size={18} /> {t('bookmarks.floccus.step2')}</h3>
  <p>{t('bookmarks.floccus.token')}</p>
  {#if fresh}
    <div class="fresh card">
      <p><strong>{t('apppw.created', { name: fresh.name })}</strong></p>
      <div class="secret">
        <code>{fresh.password}</code>
        <button onclick={() => copy(fresh.password, 'pw')}><Icon name={copied === 'pw' ? 'check' : 'copy'} size={16} /> {copied === 'pw' ? t('apppw.copied') : t('apppw.copy')}</button>
      </div>
      <p class="dim small">{t('apppw.onlyOnce')}</p>
    </div>
  {:else}
    <form class="new" onsubmit={create}>
      <input bind:value={name} aria-label={t('apppw.name')} maxlength="80" />
      <input type="password" bind:value={password} placeholder={t('apppw.confirmPassword')} aria-label={t('apppw.confirmPassword')} title={t('apppw.confirmPasswordHint')} autocomplete="current-password" />
      <button class="accent" data-write disabled={busy || !name.trim() || !password}><Icon name="plus" size={16} /> {t('apppw.create')}</button>
    </form>
  {/if}
  <p class="dim small">{t('bookmarks.floccus.tokenManage')}</p>

  <h3><Icon name="settings" size={18} /> {t('bookmarks.floccus.step3')}</h3>
  <div class="guide card">
    <dl>
      <dt>{t('bookmarks.floccus.fieldType')}</dt>
      <dd><code>Linkwarden</code></dd>
      <dt>{t('bookmarks.floccus.fieldUrl')}</dt>
      <dd>
        <code>{setup.url}</code>
        <button class="plain small" onclick={() => copy(setup.url, 'url')}>{copied === 'url' ? t('apppw.copied') : t('apppw.copy')}</button>
      </dd>
      <dt>{t('bookmarks.floccus.fieldUser')}</dt>
      <dd><code>{me?.username || ''}</code> <span class="dim small">{t('bookmarks.floccus.userHint')}</span></dd>
      <dt>{t('bookmarks.floccus.fieldToken')}</dt>
      <dd>{t('bookmarks.floccus.tokenHint')}</dd>
      <dt>{t('bookmarks.floccus.fieldFolder')}</dt>
      <dd><code>{setup.folder}</code> <span class="dim small">{t('bookmarks.floccus.folderHint')}</span></dd>
    </dl>
    <ol>
      <li>{t('bookmarks.floccus.guide1')}</li>
      <li>{t('bookmarks.floccus.guide2')}</li>
      <li>{t('bookmarks.floccus.guide3')}</li>
      <li>{t('bookmarks.floccus.guide4')}</li>
    </ol>
  </div>

  <h3><Icon name="info" size={18} /> {t('bookmarks.floccus.notesTitle')}</h3>
  <ul class="notes">
    <li>{t('bookmarks.floccus.noteAll')}</li>
    <li>{t('bookmarks.floccus.noteOrder')}</li>
    <li>{t('bookmarks.floccus.noteNames')}</li>
    <li>{t('bookmarks.floccus.noteScripts')}</li>
    <li>{t('bookmarks.floccus.notePhone')}</li>
  </ul>

  {#if error}<p class="error">{error}</p>{/if}
</div>

<style>
  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 20px 0 8px;
    font-size: 1rem;
  }

  .warn {
    padding: 8px 12px;
    border-left: 3px solid var(--warning, #d97706);
  }

  .fresh {
    padding: 12px;
    border: 1px solid var(--accent);
  }

  .fresh p {
    margin: 0 0 8px;
  }

  .secret {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }

  .secret code {
    padding: 6px 10px;
    border-radius: 6px;
    background: var(--surface-2);
    font-size: 1.05rem;
    letter-spacing: 0.04em;
    user-select: all;
    overflow-wrap: anywhere;
  }

  .secret button,
  .new button {
    display: inline-flex;
    flex: none;
    gap: 6px;
    align-items: center;
  }

  .new {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 8px 0;
  }

  .new input {
    flex: 1 1 160px;
    min-width: 0;
  }

  .guide {
    padding: 12px;
  }

  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0 0 8px;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }

  ol,
  .notes {
    margin: 0;
    padding-left: 20px;
    line-height: 1.6;
  }

  .small {
    font-size: 0.82rem;
  }

  @media (max-width: 600px) {
    dl {
      grid-template-columns: minmax(0, 1fr);
    }

    dt {
      margin-top: 6px;
    }
  }
</style>
