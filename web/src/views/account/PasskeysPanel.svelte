<script>
  // Seite "Anmelden mit Passkey" im Bereich Konto: Passkeys je Gerät hinzufügen und entfernen.
  // Hinzufügen verlangt Kennwort und, wenn eingerichtet, den Code: ein Passkey ersetzt beides.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { codepaste } from '../../lib/codepaste.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { formatDateTime } from '../../lib/format.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { instance } from '../../lib/instance.svelte.js'
  import { loginPasskeySupport, deviceLabel } from '../../lib/passkey.js'
  import { listLoginPasskeys, addLoginPasskey, removeLoginPasskey } from '../../lib/loginpasskeys.js'

  let { me } = $props()

  const support = loginPasskeySupport()
  const host = location.hostname
  let list = $state([])
  let max = $state(10)
  let label = $state(deviceLabel())
  let password = $state('')
  let code = $state('')
  let busy = $state(false)
  let error = $state('')
  let done = $state(false)

  async function load() {
    try {
      const res = await listLoginPasskeys()
      list = res.passkeys
      max = res.max
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(load)

  async function add(e) {
    e.preventDefault()
    busy = true
    error = ''
    done = false
    try {
      await addLoginPasskey({ password, code: code.trim(), label: label.trim(), instanceName: instance.name })
      password = ''
      instance.passkeyLogin = true
      done = true
      await load()
    } catch (err) {
      error = errorText(err)
    } finally {
      // Der Code ist nach einem Versuch verbraucht.
      code = ''
      busy = false
    }
  }

  async function remove(p) {
    if (!(await askConfirm(t('passkeys.removeConfirm', { name: p.label }), { danger: true }))) return
    error = ''
    done = false
    try {
      await removeLoginPasskey(p)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  let ctx = $state(null)
  function menu(e, p) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : p.label, items: [
      { icon: 'trash', label: t('vault.passkeyRemove'), danger: true, action: () => remove(p) },
    ] }
  }
</script>

<div class="panel">
  <p class="dim">{t('passkeys.intro')}</p>

  {#if list.length}
    <ul>
      {#each list as p (p.id)}
        <li oncontextmenu={(e) => menu(e, p)} use:longpress={() => menu(null, p)}>
          <Icon name="fingerprint" size={20} />
          <span class="grow">
            <strong>{p.label}</strong>
            <span class="dim small">{p.rpId !== host ? p.rpId + ' · ' : ''}{t('vault.passkeyCreated', { date: formatDateTime(p.createdAt * 1000) })} · {p.lastUsedAt ? t('vault.passkeyLastUsed', { date: formatDateTime(p.lastUsedAt * 1000) }) : t('vault.passkeyNeverUsed')}</span>
          </span>
          <button class="plain" onclick={() => remove(p)} title={t('vault.passkeyRemove')} aria-label={t('vault.passkeyRemove')}><Icon name="trash" size={16} /></button>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="dim small">{t('passkeys.none')}</p>
  {/if}

  {#if done}<p class="ok">{t('passkeys.added')}</p>{/if}

  {#if support === 'insecure'}
    <p class="dim small">{t('passkeys.insecure')}</p>
  {:else if support === 'address'}
    <p class="dim small">{t('passkeys.address')}</p>
  {:else if support === 'no'}
    <p class="dim small">{t('passkeys.unsupported')}</p>
  {:else if list.length < max}
    <form onsubmit={add}>
      <!-- Für Passwort-Manager: zu welchem Konto das Kennwort gehört. -->
      <input class="pm-user" name="username" type="text" value={me.username} autocomplete="username" readonly tabindex="-1" aria-hidden="true" />
      <label>{t('passkeys.label')}<input name="label" type="text" bind:value={label} maxlength="80" autocomplete="off" required /></label>
      <label>{t('apppw.confirmPassword')}<input name="password" type="password" bind:value={password} autocomplete="current-password" required /></label>
      {#if me.totpEnabled}
        <label>{t('login.code')}<input name="code" type="text" bind:value={code} use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="16" required /></label>
      {/if}
      <div class="page-actions"><button class="accent" disabled={busy || !label.trim()}><Icon name="fingerprint" size={16} /> {t('passkeys.add')}</button></div>
    </form>
  {:else}
    <p class="dim small">{t('error.too_many_passkeys')}</p>
  {/if}

  {#if error}<p class="error">{error}</p>{/if}
  <p class="dim small">{t('passkeys.vaultHint', { host })}</p>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 12px 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    gap: 10px;
    align-items: center;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .grow {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  form {
    position: relative;
    margin: 16px 0;
  }

  .page-actions button {
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
