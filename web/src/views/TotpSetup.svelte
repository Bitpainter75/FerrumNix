<script>
  import { instance, logoUrl } from '../lib/instance.svelte.js'
  import { onMount } from 'svelte'
  import { post } from '../lib/api.js'
  import { codepaste } from '../lib/codepaste.js'
  import { t, errorText } from '../lib/i18n.js'
  import RecoveryCodes from './RecoveryCodes.svelte'

  let { onDone } = $props()
  let secret = $state('')
  let uri = $state('')
  let qr = $state('')
  // Nach dem Bestätigen: die Wiederherstellungscodes, die es nur dieses eine Mal zu sehen gibt.
  let codes = $state(null)
  let username = $state('')
  let code = $state('')
  // Kennwort zur Bestätigung: eine Sitzung allein genügt nicht, um einen zweiten Faktor einzurichten.
  let password = $state('')
  let error = $state('')
  let busy = $state(false)

  // Der Schlüssel in Vierergruppen liest sich beim Abtippen leichter.
  let grouped = $derived(secret.replace(/(.{4})/g, '$1 ').trim())

  // Kennung dieser Einrichtung; nur mit ihr bestätigt der Server genau dieses Geheimnis.
  let setupId = ''
  // Eine neuere Einrichtung (anderer Tab oder anderes Gerät) hat diese ersetzt.
  let superseded = $state(false)

  async function start() {
    error = ''
    superseded = false
    code = ''
    secret = ''
    uri = ''
    qr = ''
    setupId = ''
    try {
      const res = await post('/me/totp/setup')
      secret = res.secret
      uri = res.uri
      qr = res.qr || ''
      setupId = res.setupId || ''
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(start)

  async function submit(e) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      const res = await post('/me/totp/enable', { code: code.replace(/\s/g, ''), setupId, password })
      password = ''
      if (res.newRecoveryCodes?.length) {
        username = res.username
        codes = res.newRecoveryCodes
      } else {
        onDone()
      }
    } catch (err) {
      if (err?.code === 'totp_setup_superseded') {
        superseded = true
        secret = ''
        qr = ''
        uri = ''
      } else {
        error = errorText(err)
      }
      code = ''
    } finally {
      busy = false
    }
  }

  async function logout() {
    await post('/logout').catch(() => {})
    onDone()
  }
</script>

<div class="page-center">
  {#if codes}
    <div class="card">
      <div class="brand"><img src={logoUrl(instance.logo, '/icon-192.png')} alt="" />{instance.name}</div>
      <h1>{t('recovery.title')}</h1>
      <RecoveryCodes {codes} {username} />
      <button class="accent next" onclick={onDone}>{t('recovery.continue')}</button>
    </div>
  {:else}
    <form class="card" onsubmit={submit}>
      <div class="brand"><img src={logoUrl(instance.logo, '/icon-192.png')} alt="" />{instance.name}</div>
      <h1>{t('totp.title')}</h1>
      <p class="dim">{t('totp.intro')}</p>
      {#if error}<p class="error">{error}</p>{/if}
      {#if superseded}
        <p class="error">{t('totp.superseded')}</p>
        <button type="button" class="accent next" onclick={start}>{t('totp.restart')}</button>
      {/if}
      {#if qr}
        <img class="qr" src={qr} alt={t('totp.qr')} width="200" height="200" />
        <p class="dim center">{t('totp.qrHint')}</p>
      {/if}
      {#if secret}
        <p class="dim">{t('totp.secret')}</p>
        <p class="secret">{grouped}</p>
        <p><a href={uri}>{t('totp.open')}</a></p>
      {/if}
      <label>{t('totp.password')}<input id="password" name="password" type="password" bind:value={password} autocomplete="current-password" required /></label>
      <p class="dim small">{t('totp.passwordHint')}</p>
      <label>{t('login.code')}<input id="code" name="code" type="text" bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="7" required /></label>
      <button class="accent" disabled={busy || !secret}>{t('totp.submit')}</button>
      <p><button type="button" class="link" onclick={logout}>{t('nav.logout')}</button></p>
    </form>
  {/if}
</div>

<style>
  /* Weißer Grund mit Rand steckt im Bild selbst; so liest die Kamera ihn auch im dunklen Thema. */
  .qr {
    display: block;
    margin: 8px auto 4px;
    width: 200px;
    height: 200px;
    border-radius: 8px;
    image-rendering: pixelated;
  }

  .small {
    margin-top: -4px;
    font-size: 0.82rem;
  }

  .center {
    text-align: center;
  }

  .next {
    margin-top: 12px;
    width: 100%;
  }

  .secret {
    font-family: ui-monospace, 'JetBrains Mono', Menlo, monospace;
    font-size: 1.05rem;
    letter-spacing: 0.05em;
    word-break: break-all;
    padding: 10px;
    background: var(--surface-2);
    border-radius: 8px;
    user-select: all;
  }

  .link {
    border: none;
    background: none;
    padding: 0;
    color: var(--text-dim);
    text-decoration: underline;
  }
</style>
