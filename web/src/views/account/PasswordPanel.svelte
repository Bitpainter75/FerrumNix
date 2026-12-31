<script>
  // Seite "Kennwort ändern" im Bereich Konto: altes und neues Kennwort, mit zweitem Faktor dessen
  // Code. Hat das Konto einen Passwort-Tresor, verpackt der Browser dessen Schlüssel mit dem neuen
  // Kennwort neu; der Server speichert Kennwort und Verpackung in einem Schritt.
  import { onMount } from 'svelte'
  import { get, post } from '../../lib/api.js'
  import { codepaste } from '../../lib/codepaste.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { instance } from '../../lib/instance.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { passwordChangeWrap } from '../../lib/vaultstore.svelte.js'
  import { cryptoAvailable } from '../../lib/vaultcrypto.js'

  // onchanged(endOthers): das Kennwort ist geändert; mit endOthers sind auch die Passkeys weg.
  let { me, onchanged = () => {} } = $props()

  let oldPw = $state('')
  let newPw = $state('')
  let newPw2 = $state('')
  let code = $state('')
  let endOthers = $state(true)
  let busy = $state(false)
  let error = $state('')
  let done = $state(false)
  let vaultState = $state(null)
  let lockedHint = $state(false)

  let minLen = $derived(Math.max(8, Number(instance.minPasswordLength || 8)))

  onMount(async () => {
    try {
      vaultState = await get('/m/vault/state')
    } catch {
      vaultState = null
    }
  })

  async function submit(e) {
    e.preventDefault()
    error = ''
    lockedHint = false
    if (newPw !== newPw2) {
      error = t('setup.mismatch')
      return
    }
    if ([...newPw].length < minLen) {
      error = t('error.weak_password')
      return
    }
    busy = true
    try {
      let wrap = null
      if (vaultState?.exists && !vaultState.passwordStale) {
        if (!cryptoAvailable()) {
          error = t('password.vaultInsecure')
          return
        }
        try {
          wrap = await passwordChangeWrap(oldPw, newPw)
        } catch (err) {
          if (err?.code === 'vault_locked') {
            lockedHint = true
            return
          }
          throw err
        }
      }
      await post('/me/password', { oldPassword: oldPw, newPassword: newPw, code: code.replace(/\s/g, ''), endOthers, vault: wrap ? wrap.wrap : null })
      wrap?.apply()
      done = true
      onchanged(endOthers)
      oldPw = newPw = newPw2 = code = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="panel">
  {#if done}
    <p class="ok card">{t('password.done')}</p>
    <div class="page-actions"><button class="accent" onclick={() => (done = false)}>{t('password.again')}</button></div>
  {:else}
    <p class="dim">{t('password.intro')}</p>
    {#if vaultState?.exists}
      <p class="note card">{vaultState.passwordStale ? t('password.vaultStale') : t('password.vaultHint')}</p>
    {/if}
    <form id="password-change" onsubmit={submit}>
      <!-- Für Passwort-Manager: zu welchem Konto das Kennwort gehört. -->
      <input class="pm-user" name="username" type="text" value={me.username} autocomplete="username" readonly tabindex="-1" aria-hidden="true" />
      <label>{t('password.old')}<input id="old-password" name="old-password" type="password" bind:value={oldPw} autocomplete="current-password" required /></label>
      <label>{t('password.new')}<input id="new-password" name="new-password" type="password" bind:value={newPw} autocomplete="new-password" minlength={minLen} required /></label>
      <label>{t('password.repeat')}<input id="confirm-password" name="confirm-password" type="password" bind:value={newPw2} autocomplete="new-password" minlength={minLen} required /></label>
      <p class="dim small">{t('password.minLength', { n: minLen })}</p>
      {#if me.totpEnabled}
        <label>{t('login.code')}<input bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="11" required /></label>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={endOthers} /> {t('password.endOthers')}</label>
    </form>
    {#if lockedHint}
      <p class="note card">{t('password.vaultLocked')} <button class="plain" onclick={() => navigate('/m/vault')}>{t('password.openVault')}</button></p>
    {/if}
    {#if error}<p class="error">{error}</p>{/if}
    <div class="page-actions">
      <button class="accent" type="submit" form="password-change" disabled={busy}>{busy ? t('vault.working') : t('password.submit')}</button>
    </div>
  {/if}
</div>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .note,
  .ok {
    padding: 10px 12px;
  }

  .ok {
    border-left: 3px solid var(--ok);
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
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
