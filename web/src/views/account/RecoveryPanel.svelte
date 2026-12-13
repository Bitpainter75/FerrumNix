<script>
  // Seite Wiederherstellungscodes im Bereich Konto: wie viele noch offen sind und neue erzeugen. Neue Codes
  // verlangen einen Code aus der Authenticator-App oder das Kennwort und machen alle alten ungültig.
  import RecoveryCodes from '../RecoveryCodes.svelte'
  import { post } from '../../lib/api.js'
  import { codepaste } from '../../lib/codepaste.js'
  import { t, errorText } from '../../lib/i18n.js'

  let { me } = $props()

  let method = $state('code')
  let code = $state('')
  let password = $state('')
  let busy = $state(false)
  let error = $state('')
  let codes = $state(null)

  async function renew(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      const body = method === 'code' ? { code: code.replace(/\s/g, '') } : { password }
      const res = await post('/me/recovery-codes', body)
      codes = res.codes
      me.recoveryLeft = res.left
      me.recoveryTotal = res.codes.length
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
      code = ''
      password = ''
    }
  }
</script>

<div class="panel">
  {#if codes}
    <RecoveryCodes {codes} username={me.username} />
  {:else}
    <p class="dim">{t('recovery.intro')}</p>
    <p class="state card">
      {#if !me.recoveryTotal}{t('recovery.stateNone')}
      {:else}{t('recovery.stateLeft', { n: me.recoveryLeft, total: me.recoveryTotal })}{/if}
    </p>
    <form id="recovery-renew" onsubmit={renew}>
      <p class="dim">{t('recovery.confirm')}</p>
      <div class="switch" role="radiogroup" aria-label={t('recovery.confirm')}>
        <label><input type="radio" bind:group={method} value="code" /> {t('recovery.byCode')}</label>
        <label><input type="radio" bind:group={method} value="password" /> {t('recovery.byPassword')}</label>
      </div>
      {#if method === 'code'}
        <label>{t('login.code')}<input bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="7" required /></label>
      {:else}
        <label>{t('login.password')}<input type="password" bind:value={password} autocomplete="current-password" required /></label>
      {/if}
      {#if me.recoveryTotal}<p class="dim small">{t('recovery.oldInvalid')}</p>{/if}
    </form>
    {#if error}<p class="error">{error}</p>{/if}
  {/if}

  <div class="page-actions">
    {#if codes}
      <button class="accent" onclick={() => (codes = null)}>{t('recovery.done')}</button>
    {:else}
      <button class="accent" type="submit" form="recovery-renew" disabled={busy}>{t('recovery.renew')}</button>
    {/if}
  </div>
</div>

<style>
  .state {
    padding: 12px 14px;
    margin: 8px 0;
  }

  .switch {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
    margin: 4px 0 8px;
  }

  .switch label {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
