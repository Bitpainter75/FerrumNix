<script>
  // Tresor einrichten oder entsperren. Einrichten: Anmeldekennwort eingeben (der Server prüft
  // es), dann den Wiederherstellungsschlüssel sichern. Entsperren: Anmeldekennwort, wahlweise mit
  // Code des zweiten Faktors; alternativ mit dem Wiederherstellungsschlüssel (danach wird mit dem
  // aktuellen Kennwort neu verpackt) oder mit Fingerabdruck bzw. Gesicht über einen Passkey dieses
  // Geräts (vorn, wenn einer eingerichtet ist). Ein falsches Kennwort fällt im Browser auf. Den
  // Tresor löschen (Neuanfang) kann nur ein Administrator.
  import Icon from '../Icon.svelte'
  import RecoveryKeyBox from './RecoveryKeyBox.svelte'
  import { codepaste } from '../../lib/codepaste.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { onMount } from 'svelte'
  import { vault, setupVault, unlockWithPassword, unlockWithRecovery, unlockWithPasskey, loadPasskeys, passkeysHere } from '../../lib/vaultstore.svelte.js'

  let { me, recoveryText = $bindable(''), ondone } = $props()

  let password = $state('')
  let code = $state('')
  let recovery = $state('')
  let mode = $state('password') // password, recovery, admin
  let busy = $state(false)
  let error = $state('')

  let st = $derived(vault.state || {})
  let needCode = $derived(!!st.requireTotp)

  $effect(() => {
    if (st.passwordStale && mode === 'password') mode = 'recovery'
  })

  let pk = $derived(vault.passkeys && vault.state ? passkeysHere(vault.state.userId) : { here: [], local: [] })

  onMount(() => {
    if (vault.status === 'locked') loadPasskeys().catch(() => {})
  })

  $effect(() => {
    if (vault.status === 'locked' && vault.state?.exists) loadPasskeys().catch(() => {})
  })

  async function passkeyUnlock(allow) {
    busy = true
    error = ''
    try {
      await unlockWithPasskey(allow, st.passwordStale ? password : '')
      password = ''
      ondone?.()
    } catch (err) {
      error = vaultError(err)
    } finally {
      busy = false
    }
  }

  function vaultError(err) {
    const c = err?.code || err?.message
    if (c === 'wrong_password') return t('vault.wrongPassword')
    if (c === 'wrong_recovery' || c === 'bad_recovery_key') return t('vault.wrongRecovery')
    if (c === 'password_stale') return t('vault.passwordStale')
    if (c === 'invalid_password') return t('error.invalid_password')
    if (c === 'passkey_cancelled') return t('vault.passkeyCancelled')
    if (c === 'passkey_no_prf' || c === 'passkey_unsupported') return t('vault.passkeyNoPrf')
    if (c === 'passkey_wrap_failed') return t('vault.passkeyWrapFailed')
    if (c === 'invalid_passkey' || c === 'passkey_unknown') return t('vault.passkeyInvalid')
    return errorText(err)
  }

  async function setup(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      recoveryText = await setupVault(password)
      password = ''
    } catch (err) {
      error = vaultError(err)
    } finally {
      busy = false
    }
  }

  async function unlock(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      if (mode === 'recovery') await unlockWithRecovery(recovery, password, code.replace(/\s/g, ''))
      else await unlockWithPassword(password, code.replace(/\s/g, ''))
      password = ''
      recovery = ''
      code = ''
      ondone?.()
    } catch (err) {
      error = vaultError(err)
      if (err?.code === 'invalid_code' || err?.code === 'totp_required') code = ''
    } finally {
      busy = false
    }
  }

</script>

<div class="lock card">
  {#if vault.status === 'insecure'}
    <Icon name="lock" size={40} />
    <h2>{t('vault.title')}</h2>
    <p>{t('vault.insecure')}</p>
  {:else if vault.status === 'loading' || vault.status === 'idle'}
    <p class="dim">{t('app.loading')}</p>
  {:else if vault.status === 'error'}
    <p class="error">{errorText({ code: vault.error })}</p>
  {:else if recoveryText}
    <Icon name="key" size={40} />
    <h2>{t('vault.recoveryTitle')}</h2>
    <p>{t('vault.recoveryIntro')}</p>
    <RecoveryKeyBox text={recoveryText} username={me.username} ondone={() => { recoveryText = ''; ondone?.() }} />
  {:else if vault.status === 'nosetup'}
    <Icon name="shield" size={40} />
    <h2>{t('vault.setupTitle')}</h2>
    <p>{t('vault.setupIntro')}</p>
    <ul class="points">
      <li>{t('vault.setupPoint1')}</li>
      <li>{t('vault.setupPoint2')}</li>
      <li>{t('vault.setupPoint3')}</li>
    </ul>
    <form onsubmit={setup}>
      <!-- Für Passwort-Manager: zu welchem Konto das Kennwort gehört. -->
      <input class="pm-user" name="username" type="text" value={me.username} autocomplete="username" readonly tabindex="-1" aria-hidden="true" />
      <label>{t('vault.loginPassword')}<input id="password" name="password" type="password" bind:value={password} autocomplete="current-password" required /></label>
      {#if error}<p class="error">{error}</p>{/if}
      <div class="page-actions"><button class="accent" disabled={busy || !password}>{busy ? t('vault.working') : t('vault.setupSubmit')}</button></div>
    </form>
  {:else}
    <Icon name="lock" size={40} />
    <h2>{t('vault.lockedTitle')}</h2>
    {#if st.passwordStale}<p class="note">{t('vault.passwordStale')}</p>{/if}
    {#if mode === 'admin'}
      <p>{t('vault.resetAdminHint')}</p>
      <div class="links"><button class="plain" onclick={() => (mode = 'recovery')}>{t('vault.cancel')}</button></div>
    {:else}
      {#if pk.local.length}
        <button class="accent passkey-btn" disabled={busy} onclick={() => passkeyUnlock(pk.local)}><Icon name="fingerprint" size={20} /> {t('vault.passkeyUnlock')}</button>
        {#if st.passwordStale}<p class="dim small">{t('vault.passkeyStaleHint')}</p>{/if}
        <div class="or dim"><span>{t('vault.or')}</span></div>
      {/if}
      <p class="dim">{mode === 'recovery' ? t('vault.unlockRecoveryIntro') : t('vault.unlockIntro')}</p>
      <form onsubmit={unlock}>
        <input class="pm-user" name="username" type="text" value={me.username} autocomplete="username" readonly tabindex="-1" aria-hidden="true" />
        {#if mode === 'recovery'}
          <label>{t('vault.recoveryKey')}<input bind:value={recovery} autocomplete="off" spellcheck="false" class="mono" placeholder="XXXX-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX" required /></label>
          <label>{t('vault.currentLoginPassword')}<input id="password" name="password" type="password" bind:value={password} autocomplete="current-password" required /></label>
        {:else}
          <!-- svelte-ignore a11y_autofocus -->
          <label>{t('vault.loginPassword')}<input id="password" name="password" type="password" bind:value={password} autocomplete="current-password" required autofocus /></label>
        {/if}
        {#if needCode}
          <label>{t('vault.code')}<input bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="11" required /></label>
        {/if}
        {#if error}<p class="error">{error}</p>{/if}
        <div class="page-actions">
          <button class="accent" disabled={busy}>{busy ? t('vault.working') : t('vault.unlock')}</button>
        </div>
      </form>
      <div class="links">
        {#if mode === 'recovery'}
          {#if !st.passwordStale}<button class="plain" onclick={() => { mode = 'password'; error = '' }}>{t('vault.usePassword')}</button>{/if}
          <button class="plain dim" onclick={() => { mode = 'admin'; error = '' }}>{t('vault.resetLink')}</button>
        {:else}
          <button class="plain" onclick={() => { mode = 'recovery'; error = '' }}>{t('vault.useRecovery')}</button>
        {/if}
        {#if !pk.local.length && pk.here.length}
          <button class="plain" disabled={busy} onclick={() => passkeyUnlock([])}><Icon name="fingerprint" size={14} /> {t('vault.passkeyUnlockOther')}</button>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .lock {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
    max-width: 520px;
    margin: 24px auto;
    padding: 24px;
  }

  .lock > :global(svg) {
    align-self: center;
    color: var(--accent);
  }

  h2 {
    margin: 0;
    text-align: center;
  }

  form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .points {
    margin: 0;
    padding-left: 20px;
    color: var(--text-dim);
  }

  .note {
    padding: 10px 12px;
    border-radius: var(--radius);
    background: var(--accent-soft);
  }

  .links {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 8px;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .passkey-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    min-height: 48px;
    font-size: 1rem;
  }

  .or {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 0.85rem;
  }

  .or::before,
  .or::after {
    content: '';
    flex: 1;
    border-top: 1px solid var(--border);
  }

  .small {
    margin: 0;
    font-size: 0.85rem;
  }

  .plain {
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--accent);
    cursor: pointer;
  }

  .plain:hover {
    text-decoration: underline;
  }
</style>
