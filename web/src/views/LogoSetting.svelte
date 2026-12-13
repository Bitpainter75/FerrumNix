<script>
  // Eigenes Logo der Installation (nur Administratoren): Vorschau, hochladen, entfernen. Es
  // erscheint in der Leiste, auf Anmelde- und Freigabeseiten, im Browser-Tab und auf
  // veröffentlichten Seiten ohne eigenes Logo. Wirkt sofort, ohne Neustart.
  import Icon from './Icon.svelte'
  import { t, errorText } from '../lib/i18n.js'
  import { askConfirm } from '../lib/ask.svelte.js'
  import { instance, applyInstance, loadInstance, logoUrl } from '../lib/instance.svelte.js'
  import { onMount } from 'svelte'
  import { sendAppIcon } from '../lib/appicon.js'
  import { uploadLogo, removeLogo, logoAccept } from '../lib/adminsettings.js'

  let input = $state(null)
  let busy = $state(false)
  let error = $state('')

  // SVG kann der Server nicht zeichnen: die PNG-Fassung für das Symbol der App kommt von hier. Auch
  // beim Öffnen der Seite, für ein Logo aus einer früheren Fassung. Scheitert es, behält die App
  // ihr Symbol.
  async function ensureAppIcon() {
    if (!instance.logo || instance.appIcon) return
    try {
      applyInstance({ appIcon: await sendAppIcon(instance.logo) })
    } catch {
      // nichts
    }
  }

  onMount(async () => {
    await loadInstance()
    await ensureAppIcon()
  })

  async function pick(e) {
    const file = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!file) return
    busy = true
    error = ''
    try {
      applyInstance({ logo: await uploadLogo(file) })
      await loadInstance()
      await ensureAppIcon()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove() {
    if (!(await askConfirm(t('settings.logoRemoveConfirm')))) return
    busy = true
    error = ''
    try {
      applyInstance({ logo: await removeLogo() })
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="field">
  <div class="head"><span class="label">{t('settings.logo')}</span></div>
  <div class="logo-row">
    <span class="preview"><img src={logoUrl()} alt="" /></span>
    <div class="actions">
      <button type="button" onclick={() => input?.click()} disabled={busy}><Icon name="upload" size={16} /> {t('settings.logoUpload')}</button>
      {#if instance.logo}<button type="button" onclick={remove} disabled={busy}>{t('settings.logoRemove')}</button>{/if}
    </div>
    <input bind:this={input} type="file" accept={logoAccept} hidden onchange={pick} />
  </div>
  {#if error}<p class="error small">{error}</p>{/if}
  <p class="dim small">{instance.logo ? t('settings.logoHelpCustom') : t('settings.logoHelp')}</p>
  <p class="dim small">{t('settings.logoAppHint')}</p>
</div>

<style>
  /* Wie die Felder der Einstellungsseite (deren Stile gelten hier nicht). */
  .field {
    padding: 10px 0;
    border-top: 1px solid var(--border);
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .label {
    font-weight: 600;
  }

  .logo-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 14px;
    margin-top: 6px;
  }

  .preview {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 72px;
    height: 56px;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
  }

  .preview img {
    width: auto;
    height: 40px;
    max-width: 200px;
    object-fit: contain;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
