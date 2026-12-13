<script>
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { instance, logoUrl, loadInstance } from '../lib/instance.svelte.js'
  import { loginWithPasskey } from '../lib/loginpasskeys.js'
  import { loginPasskeySupport } from '../lib/passkey.js'
  import { post } from '../lib/api.js'
  import { codepaste } from '../lib/codepaste.js'
  import { t, errorText, currentLanguage } from '../lib/i18n.js'
  import { helpUrl } from '../lib/help.js'

  // notice: kurzer Hinweis, warum die Anmeldung erscheint (etwa Sitzung beendet).
  let { onDone, notice = '' } = $props()
  let username = $state('')
  let password = $state('')
  let code = $state('')
  let needCode = $state(false)
  // Statt des Codes aus der App ein Wiederherstellungscode (Telefon nicht zur Hand).
  let useRecovery = $state(false)
  let error = $state('')
  let busy = $state(false)

  let passkeys = $derived(instance.passkeyLogin && loginPasskeySupport() === 'yes')

  // Nach dem Abmelden neu fragen: in der Sitzung kann der erste Passkey dazugekommen sein.
  onMount(() => { loadInstance() })

  async function passkey() {
    error = ''
    busy = true
    try {
      await loginWithPasskey()
      onDone()
    } catch (err) {
      // Abgebrochen hat der Mensch selbst; dazu braucht es keine Fehlermeldung.
      if (err.code !== 'passkey_cancelled') error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function submit(e) {
    e.preventDefault()
    // Manche Passwort-Manager auf dem Handy füllen die Felder, ohne die Eingabe zu melden; was im
    // Feld steht, gilt.
    const f = new FormData(e.currentTarget)
    username = String(f.get('username') ?? username)
    password = String(f.get('password') ?? password)
    if (needCode) code = String(f.get('code') ?? code)
    error = ''
    busy = true
    try {
      await post('/login', needCode ? { username, password, code } : { username, password })
      onDone()
    } catch (err) {
      if (err.code === 'totp_required') {
        // Das Kennwort stimmte; jetzt kommt das Feld für den Code dazu.
        needCode = true
      } else {
        error = errorText(err)
        code = ''
      }
    } finally {
      busy = false
    }
  }
</script>

<div class="page-center">
  <!-- id, name und type ausdrücklich: daran erkennen Passwort-Manager auf dem Handy die Felder. -->
  <form class="card" id="login" method="post" action="/" onsubmit={submit}>
    <div class="brand"><img src={logoUrl(instance.logo, '/icon-192.png')} alt="" />{instance.name}</div>
    <h1>{t('login.title')}</h1>
    {#if notice && !error}<p class="notice">{notice}</p>{/if}
    {#if error}<p class="error">{error}</p>{/if}
    <label for="username">{t('login.username')}<input id="username" name="username" type="text" bind:value={username} autocomplete="username" autocapitalize="none" autocorrect="off" spellcheck="false" required /></label>
    <label for="password">{t('login.password')}<input id="password" name="password" type="password" bind:value={password} autocomplete="current-password" required /></label>
    {#if needCode}
      {#if useRecovery}
        <!-- svelte-ignore a11y_autofocus -->
        <label>{t('login.recoveryCode')}<input id="recovery-code" name="code" type="text" bind:value={code} use:codepaste={true} autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="16" placeholder="xxxxx-xxxxx" autofocus required /></label>
      {:else}
        <!-- Platz für 16 Zeichen: auch ein Wiederherstellungscode gilt hier und wird nicht abgeschnitten. -->
        <!-- svelte-ignore a11y_autofocus -->
        <label>{t('login.code')}<input id="code" name="code" type="text" bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="16" autofocus required /></label>
      {/if}
      <p><button type="button" class="link" onclick={() => { useRecovery = !useRecovery; code = '' }}>{useRecovery ? t('login.useApp') : t('login.useRecovery')}</button></p>
    {/if}
    <button type="submit" class="accent" disabled={busy}>{t('login.submit')}</button>
    {#if passkeys && !needCode}
      <p class="or"><span>{t('login.or')}</span></p>
      <button type="button" class="passkey" onclick={passkey} disabled={busy}><Icon name="fingerprint" size={20} /> {t('login.passkey')}</button>
    {/if}
    <p class="help"><a href={helpUrl(currentLanguage(), '01-welcome.html')} target="_blank" rel="noopener">{t('help.title')}</a></p>
  </form>
</div>

<style>
  .notice {
    margin: 0 0 12px;
    padding: 8px 12px;
    border-radius: 8px;
    background: var(--input);
    font-size: 0.9rem;
  }

  .or {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 10px 0;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .or::before,
  .or::after {
    content: '';
    flex: 1;
    border-top: 1px solid var(--border);
  }

  .passkey {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    width: 100%;
  }

  .help {
    margin: 4px 0 0;
    text-align: center;
    font-size: 0.85rem;
  }

  .help a {
    color: var(--text-dim);
  }

  .link {
    border: none;
    background: none;
    padding: 0;
    color: var(--text-dim);
    text-decoration: underline;
  }
</style>
