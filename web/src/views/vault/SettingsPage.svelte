<script>
  // Einstellungen des Tresors: automatisch sperren, Code des zweiten Faktors beim Entsperren,
  // Entsperren mit Fingerabdruck oder Gesicht (Passkeys je Gerät), neuer
  // Wiederherstellungsschlüssel, Fingerabdruck des eigenen Schlüssels. Den Tresor löschen kann nur
  // ein Administrator (Kontenverwaltung).
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import RecoveryKeyBox from './RecoveryKeyBox.svelte'
  import { codepaste } from '../../lib/codepaste.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { AUTOLOCK_CHOICES } from '../../lib/vault.js'
  import { vault, saveVaultSettings, renewRecovery, ownPublicKey, loadPasskeys, registerPasskey, removePasskey } from '../../lib/vaultstore.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { fingerprint } from '../../lib/vaultcrypto.js'
  import { passkeySupport, deviceLabel, rememberedPasskeys } from '../../lib/passkey.js'
  import { formatDateTime } from '../../lib/format.js'

  let { me } = $props()

  let st = $derived(vault.state || {})
  let code = $state('')
  let askCode = $state(false)
  let msg = $state('')
  let error = $state('')
  let recPw = $state('')
  let newKey = $state('')
  let busy = $state(false)
  let ownFp = $state('')
  let support = $state('')
  let pkPw = $state('')
  let pkLabel = $state(deviceLabel())
  let pkError = $state('')
  let host = globalThis.location?.hostname || ''
  let mine = $derived(vault.passkeys && new Set(rememberedPasskeys(vault.state?.userId)))
  // Auf diesem Gerät (gleicher Rechnername, im Browser gemerkt) schon eingerichtet?
  let hereMine = $derived(vault.passkeys.some((p) => p.rpId === host && mine.has(p.credentialId)))

  onMount(async () => {
    const pk = ownPublicKey()
    if (pk) ownFp = await fingerprint(pk).catch(() => '')
    support = await passkeySupport()
    loadPasskeys().catch((err) => (pkError = errorText(err)))
  })

  function pkMessage(err) {
    const c = err?.code || err?.message
    if (c === 'wrong_password' || c === 'invalid_password') return t('vault.wrongPassword')
    if (c === 'passkey_cancelled') return t('vault.passkeyCancelled')
    if (c === 'passkey_exists') return t('vault.passkeyExistsHere')
    if (c === 'passkey_no_prf' || c === 'passkey_unsupported') return t('vault.passkeyNoPrf')
    if (c === 'too_many_passkeys') return t('vault.passkeyTooMany', { n: 10 })
    return errorText(err)
  }

  async function addPasskey(e) {
    e.preventDefault()
    busy = true
    pkError = ''
    try {
      await registerPasskey(pkPw, pkLabel.trim() || deviceLabel())
      pkPw = ''
      done(t('vault.passkeyAdded'))
    } catch (err) {
      pkError = pkMessage(err)
    } finally {
      busy = false
    }
  }

  // Kontextmenü eines Passkeys (Rechtsklick, auf dem Handy langes Drücken) mit dem Knopf der Zeile.
  let ctx = $state(null)
  function passkeyMenu(e, p) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : p.label, items: [
      { icon: 'trash', label: t('vault.passkeyRemove'), danger: true, action: () => dropPasskey(p) },
    ] }
  }

  async function dropPasskey(p) {
    if (!(await askConfirm(t('vault.passkeyRemoveConfirm', { name: p.label }), { danger: true, okLabel: t('vault.passkeyRemove') }))) return
    try {
      await removePasskey(p)
    } catch (err) {
      pkError = errorText(err)
    }
  }

  function done(text) {
    msg = text
    error = ''
    setTimeout(() => (msg = ''), 3000)
  }

  async function setAutolock(e) {
    try {
      await saveVaultSettings({ autolockMinutes: Number(e.currentTarget.value) })
      done(t('vault.saved'))
    } catch (err) {
      error = errorText(err)
    }
  }

  async function setRequire(on) {
    if (!on && st.requireTotp && !askCode) {
      askCode = true
      return
    }
    try {
      await saveVaultSettings(on ? { requireTotp: true } : { requireTotp: false, code: code.replace(/\s/g, '') })
      askCode = false
      code = ''
      done(t('vault.saved'))
    } catch (err) {
      error = errorText(err)
    }
  }

  async function renew(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      newKey = await renewRecovery(recPw)
      recPw = ''
    } catch (err) {
      error = err?.code === 'wrong_password' ? t('vault.wrongPassword') : errorText(err)
    } finally {
      busy = false
    }
  }

</script>

<div class="page">
  {#if newKey}
    <section class="card pad">
      <h3><Icon name="key" size={18} /> {t('vault.recoveryTitle')}</h3>
      <RecoveryKeyBox text={newKey} username={me.username} ondone={() => (newKey = '')} />
    </section>
  {:else}
    <section class="card pad">
      <h3><Icon name="lock" size={18} /> {t('vault.locking')}</h3>
      <label>{t('vault.autolock')}
        <select value={String(st.autolockMinutes ?? 15)} onchange={setAutolock}>
          {#each AUTOLOCK_CHOICES as m (m)}<option value={String(m)}>{m ? t('vault.autolockMinutes', { n: m }) : t('vault.autolockNever')}</option>{/each}
        </select>
      </label>
      <p class="dim small">{t('vault.autolockHint')}</p>
      <label class="check">
        <input type="checkbox" checked={!!st.requireTotp} disabled={!st.totpEnabled} onchange={(e) => setRequire(e.currentTarget.checked)} />
        {t('vault.requireTotp')}
      </label>
      {#if !st.totpEnabled}<p class="dim small">{t('vault.requireTotpNeeds')}</p>{/if}
      {#if askCode}
        <div class="row">
          <input bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" placeholder={t('vault.code')} aria-label={t('vault.code')} />
          <button class="accent" onclick={() => setRequire(false)}>{t('vault.confirm')}</button>
          <button onclick={() => { askCode = false; code = '' }}>{t('vault.cancel')}</button>
        </div>
      {/if}
    </section>

    <section class="card pad" id="passkeys">
      <h3><Icon name="fingerprint" size={18} /> {t('vault.passkeyTitle')}</h3>
      <p class="dim">{t('vault.passkeyIntro')}</p>
      {#if vault.passkeys.length}
        <ul class="pk-list">
          {#each vault.passkeys as p (p.id)}
            <li oncontextmenu={(e) => passkeyMenu(e, p)} use:longpress={() => passkeyMenu(null, p)}>
              <Icon name="fingerprint" size={18} />
              <span class="pk-meta">
                <strong>{p.label}{#if mine.has(p.credentialId)} <span class="badge-here">{t('vault.passkeyThisDevice')}</span>{/if}</strong>
                <span class="dim small">{p.rpId !== host ? p.rpId + ' · ' : ''}{t('vault.passkeyCreated', { date: formatDateTime(p.createdAt * 1000) })} · {p.lastUsedAt ? t('vault.passkeyLastUsed', { date: formatDateTime(p.lastUsedAt * 1000) }) : t('vault.passkeyNeverUsed')}</span>
              </span>
              <button class="icon-btn" onclick={() => dropPasskey(p)} title={t('vault.passkeyRemove')} aria-label={t('vault.passkeyRemove')}><Icon name="trash" size={16} /></button>
            </li>
          {/each}
        </ul>
      {/if}
      {#if support === 'insecure' || support === 'no'}
        <p class="dim small">{t('vault.passkeyUnavailable')}</p>
      {:else if hereMine}
        <p class="dim small">{t('vault.passkeyReadyHere')}</p>
      {:else if support && vault.passkeys.length < 10}
        {#if support === 'maybe'}<p class="dim small">{t('vault.passkeyMaybe')}</p>{/if}
        <form onsubmit={addPasskey} class="pk-form">
          <label>{t('vault.passkeyLabel')}<input bind:value={pkLabel} maxlength="80" required /></label>
          <label>{t('vault.loginPassword')}<input type="password" bind:value={pkPw} autocomplete="current-password" required /></label>
          <div class="page-actions"><button class="accent" disabled={busy || !pkPw}><Icon name="fingerprint" size={16} /> {t('vault.passkeySetup')}</button></div>
        </form>
      {:else if support}
        <p class="dim small">{t('vault.passkeyTooMany', { n: 10 })}</p>
      {/if}
      {#if pkError}<p class="error">{pkError}</p>{/if}
    </section>

    <section class="card pad">
      <h3><Icon name="key" size={18} /> {t('vault.recoveryRenew')}</h3>
      <p class="dim">{t('vault.recoveryRenewHint')}</p>
      <form onsubmit={renew} class="row">
        <input type="password" bind:value={recPw} placeholder={t('vault.loginPassword')} aria-label={t('vault.loginPassword')} autocomplete="current-password" required />
        <button class="accent" disabled={busy}>{t('vault.recoveryRenewRun')}</button>
      </form>
    </section>

    {#if ownFp}
      <section class="card pad">
        <h3><Icon name="shield" size={18} /> {t('vault.ownFingerprint')}</h3>
        <p class="mono">{ownFp}</p>
        <p class="dim small">{t('vault.ownFingerprintHint')}</p>
      </section>
    {/if}

    <section class="card pad">
      <h3><Icon name="trash" size={18} /> {t('vault.resetTitle')}</h3>
      <p class="dim">{t('vault.resetAdminHint')}</p>
    </section>
  {/if}
  {#if msg}<p class="ok-msg">{msg}</p>{/if}
  {#if error}<p class="error">{error}</p>{/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 12px;
    max-width: 760px;
  }

  .pad {
    padding: 16px;
  }

  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 0 8px;
    font-size: 1rem;
  }

  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .row input {
    flex: 1;
    min-width: 0;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 10px;
  }

  .small {
    margin: 4px 0;
    font-size: 0.85rem;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .pk-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 0 0 10px;
    padding: 0;
    list-style: none;
  }

  .pk-list li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }

  .pk-meta {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }

  .badge-here {
    margin-left: 6px;
    padding: 1px 6px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.75rem;
    font-weight: 500;
  }

  .pk-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .icon-btn {
    display: inline-grid;
    place-items: center;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .icon-btn:hover {
    color: var(--danger);
  }

  .ok-msg {
    color: var(--ok);
  }
</style>
